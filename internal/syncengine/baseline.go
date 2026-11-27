package syncengine

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// verifyAndUpdateBaselines — шаг 9 (§12, ревью B2, B9): проверка фактического
// состояния remote и обновление baseline.
//
// Фаза A — верификация: LsRemoteHeads для каждого remote из конфигурации
// (единственный сетевой вызов верификации — один ls-remote на remote, B9).
// Ошибка → remote «не подтверждён» + issue. Для remote с неуспешным fetch
// отдельная issue не добавляется: причина уже зафиксирована на этапе fetch (§6.1),
// но свежие данные всё равно запрашиваются (состояние remote могло измениться).
//
// Фаза B — per-branch решения по baseline (B2):
//   - конфликтная ветка → baseline не трогаем;
//   - локальной ветки нет → финализация удаления: fresh-ветка отсутствует ВО
//     ВСЕХ remote, НЕТ UNKNOWN, все remote подтверждены → DELETE baseline-refs
//     всех remote (§10.4, §25.3);
//   - живая ветка: подтверждена ⟺ ВСЕ N remote: fetch OK И верификация OK И
//     fresh tip == localTip (§12.1–§12.3). Подтверждена → baseline всех remote
//     = localTip; нет → baseline не обновляется (§12.2, §12.3).
//
// Фаза C — ВСЕ обновления/удаления baseline за цикл применяются ОДНОЙ
// атомарной транзакцией UpdateRefs с CAS (§25.6: «все baseline или ничего»).
// Пропуск no-op обновлений (новое == текущему) обеспечивает идемпотентность
// повторных циклов (§16).
//
// Dry run: отправка не выполнялась, поэтому неподтверждённые изменения —
// ожидаемый результат прогона, а не проблема цикла (baseline, разумеется,
// не обновляется).
func (c *cycle) verifyAndUpdateBaselines(ctx context.Context) {
	fresh := make(map[string]map[string]gitapi.Hash, len(c.remotes))
	for _, r := range c.allRemotes() {
		if c.stop() {
			return
		}
		heads, err := c.repo.LsRemoteHeads(ctx, r)
		if err != nil {
			c.verified[r] = false
			if c.fetchOK[r] {
				c.addIssue(Issue{
					Remote:  r,
					Stage:   stageVerify,
					Message: "не удалось проверить фактическое состояние remote: " + err.Error(),
				})
			}
			continue
		}
		c.verified[r] = true
		fresh[r] = heads
	}
	if c.stop() {
		return
	}

	var updates []gitapi.RefUpdate
	for _, name := range c.snap.branchNames() {
		if c.stop() {
			return
		}
		bv := c.snap.Branches[name]
		res := c.results[name]
		if res == nil {
			continue
		}
		switch {
		case res.conflict:
			// §9.4, §10.2: конфликтная ветка не публикуется — baseline заморожен.
			c.baselineNote(name, "не тронут (конфликт ветки)")
		case res.localTip == "":
			if c.deletionConfirmed(bv, fresh, name) {
				for _, r := range c.allRemotes() {
					if base, ok := bv.Baselines[r]; ok {
						updates = append(updates, gitapi.RefUpdate{
							Ref:    baselineRef(r, name),
							Old:    base,
							Delete: true,
						})
					}
				}
				c.baselineNote(name, "удалён")
			} else {
				// §10.4, §25.2: удаление не завершено — baseline сохраняется.
				c.baselineNote(name, "не тронут ("+c.finalizeBlockReason(bv, fresh, name)+")")
				if res.propagated && !c.dryRun {
					c.unconfirmedChanges = true // удаление распространено частично/не подтверждено
				}
			}
		default:
			if c.branchConfirmed(bv, fresh, res.localTip, name) {
				var branchUpdates []gitapi.RefUpdate
				for _, r := range c.allRemotes() {
					cur, has := bv.Baselines[r]
					if has && cur == res.localTip {
						continue // уже актуален — идемпотентность (§16)
					}
					upd := gitapi.RefUpdate{Ref: baselineRef(r, name), New: res.localTip}
					if has {
						upd.Old = cur // CAS
					}
					branchUpdates = append(branchUpdates, upd)
				}
				updates = append(updates, branchUpdates...)
				if len(branchUpdates) > 0 {
					c.baselineNote(name, "обновлён")
				}
			} else {
				c.baselineNote(name, "не тронут ("+c.confirmBlockReason(bv, fresh, res.localTip, name)+")")
				if !c.dryRun && !c.allBaselinesAt(bv, res.localTip) {
					c.unconfirmedChanges = true // §19: неподтверждённые изменения
				}
			}
		}
	}

	if len(updates) == 0 {
		return
	}
	if err := c.repo.UpdateRefs(ctx, updates); err != nil {
		// §15.4: невозможность сохранить refs — критическая ошибка.
		c.critical(stageBaseline, fmt.Errorf("транзакция baseline (%d обновлений): %w", len(updates), err))
		return
	}
	c.log.Info("baseline-refs обновлены (единая транзакция, §25.6)",
		phaseAttr(stageBaseline), slog.Int("обновлений", len(updates)))
}

// branchConfirmed — подтверждение живой ветки (§12): ВСЕ N remote — fetch OK,
// верификация ls-remote OK, fresh tip == localTip.
func (c *cycle) branchConfirmed(bv *branchView, fresh map[string]map[string]gitapi.Hash, tip gitapi.Hash, branch string) bool {
	for _, r := range c.allRemotes() {
		if !c.fetchOK[r] {
			return false // §12.3: недоступный remote исключает подтверждение
		}
		if !c.verified[r] {
			return false
		}
		if fresh[r][branch] != tip {
			return false // remote не в синхронном состоянии (или ветки нет)
		}
	}
	return true
}

// deletionConfirmed — подтверждение полного отсутствия ветки (§10.4, §25.3):
// local отсутствует, fresh-ветки нет ВО ВСЕХ remote, UNKNOWN-remote нет,
// все remote подтверждены верификацией.
func (c *cycle) deletionConfirmed(bv *branchView, fresh map[string]map[string]gitapi.Hash, branch string) bool {
	for _, r := range c.allRemotes() {
		if !c.fetchOK[r] {
			return false // §10.5, §25.2: UNKNOWN блокирует завершение удаления
		}
		if !c.verified[r] {
			return false
		}
		if _, ok := fresh[r][branch]; ok {
			return false // ветка ещё существует
		}
	}
	return true
}

// confirmBlockReason — человекочитаемая причина, почему ветка не подтверждена.
func (c *cycle) confirmBlockReason(bv *branchView, fresh map[string]map[string]gitapi.Hash, tip gitapi.Hash, branch string) string {
	for _, r := range c.allRemotes() {
		if !c.fetchOK[r] {
			return "remote " + r + " недоступен, состояние UNKNOWN (§12.3)"
		}
		if !c.verified[r] {
			return "remote " + r + " не подтверждён (ls-remote)"
		}
		if fresh[r][branch] != tip {
			return "ветка в remote " + r + " не в синхронном состоянии"
		}
	}
	return "нет подтверждения"
}

// finalizeBlockReason — причина, почему завершение удаления отложено.
func (c *cycle) finalizeBlockReason(bv *branchView, fresh map[string]map[string]gitapi.Hash, branch string) string {
	for _, r := range c.allRemotes() {
		if !c.fetchOK[r] {
			return "remote " + r + " недоступен, состояние UNKNOWN (§25.2)"
		}
		if !c.verified[r] {
			return "remote " + r + " не подтверждён (ls-remote)"
		}
		if _, ok := fresh[r][branch]; ok {
			return "ветка ещё существует в remote " + r
		}
	}
	return "нет подтверждения"
}

// allBaselinesAt — все baseline ветки уже указывают на tip (для различия
// «нечего подтверждать» и «есть неподтверждённые изменения»).
func (c *cycle) allBaselinesAt(bv *branchView, tip gitapi.Hash) bool {
	for _, r := range c.allRemotes() {
		if bv.Baselines[r] != tip {
			return false
		}
	}
	return true
}

// baselineNote — человекочитаемая строка о действии по baseline (§19).
func (c *cycle) baselineNote(branch, action string) {
	c.rep.Baselines = append(c.rep.Baselines, "b "+branch+": "+action)
}
