package syncengine

import (
	"context"
	"fmt"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// pushBranch — шаг 7 (§11, ревью K1+K5): отправка интегрированной ветки
// в доступные remote. Вызывается только для неконфликтных живых веток.
//
//   - DELETED-remote НИКОГДА не получает push (K1: не воскрешаем ветку в
//     remote, где она удалена; baseline этого remote ещё существует);
//   - tracking == localTip → remote уже имеет это состояние по fetch — skip;
//   - СВЕЖИЙ pre-check (K5, §11.1): LsRemoteBranch перед каждой отправкой —
//     защита от изменений, появившихся после fetch;
//   - ошибка push блокирует только пару (remote, ветка) (§25.1), остальные
//     remote продолжают получать ветку.
//
// Push всегда без force (гарантия gitapi, §3.3, §11.2). В dry run отправка
// только логируется (dryRunSkip).
func (c *cycle) pushBranch(ctx context.Context, bv *branchView, localTip gitapi.Hash) {
	branch := bv.Name
	for _, r := range c.okRemotes() {
		if c.stop() {
			return
		}
		if bv.Remote[r] == StateDeleted {
			continue // ревью K1
		}
		if c.pushBlocked[r] {
			continue // §25.1: транспортная ошибка этого remote в шаге 7
		}
		if bv.Tips[r] == localTip {
			continue // remote уже имеет это состояние по данным fetch
		}

		// §11.1: свежая проверка состояния перед отправкой.
		fresh, exists, err := c.repo.LsRemoteBranch(ctx, r, branch)
		if err != nil {
			// §25.1, строка 1: недоступность remote (транспорт) блокирует
			// ВЕСЬ remote для шага 7 — не дёргаем его по каждой ветке.
			c.pushBlocked[r] = true
			c.addIssue(Issue{
				Remote:  r,
				Branch:  branch,
				Stage:   stagePush,
				Message: "не удалось проверить состояние ветки перед отправкой (§11.1), remote помечен недоступным для отправки до конца цикла: " + err.Error(),
			})
			continue
		}
		if exists && fresh == localTip {
			continue // удалённый tip уже совпадает с локальным
		}
		if exists {
			behind, err := c.repo.IsAncestor(ctx, fresh, localTip)
			if err != nil {
				c.critical(stagePush, fmt.Errorf("ancestry %s→%s (ветка %s, remote %s): %w", fresh, localTip, branch, r, err))
				return
			}
			if !behind {
				// §11.1: расхождение после fetch — отправка небезопасна.
				c.addIssue(Issue{
					Remote: r,
					Branch: branch,
					Stage:  stagePush,
					Message: "конкурентное изменение ветки после fetch (§11.1): отправка небезопасна, " +
						"потребуется повторная интеграция в следующем цикле",
				})
				continue
			}
		}

		if c.dryRunSkip(logAttrs(stagePush, r, branch, ""), "git push %s %s:refs/heads/%s", r, localTip, branch) {
			continue
		}
		if err := c.repo.Push(ctx, r, localTip, branch); err != nil {
			// §11.3, §25.1: блокируется пара (remote, ветка); успешные отправки
			// в остальные remote сохраняются.
			c.addIssue(Issue{
				Remote:  r,
				Branch:  branch,
				Stage:   stagePush,
				Message: "ошибка отправки ветки: " + err.Error(),
			})
			continue
		}
		c.rep.Counts.Pushes++
		c.log.Info("ветка отправлена в remote", logAttrs(stagePush, r, branch, "")...)
	}
}

// propagateDelete — распространение удаления ветки (§10.1, §10.3), шаг 5.
//
// PushDelete выполняется в OK-remote, где ветка ЕСТЬ и UNCHANGED; локальная
// ветка удаляется через UpdateRefs с CAS; baseline СОХРАНЯЕТСЯ (§10.4) —
// финальное удаление baseline только после верификации отсутствия ветки во
// всех remote (шаг 9).
//
// Свежая проверка LsRemoteBranch перед PushDelete — локальное расширение
// §11.1 (K5) на удаления: защищает от потери коммитов, появившихся в remote
// ПОСЛЕ fetch (Invariants 1). Отклонение от буквы задания зафиксировано
// в отчёте реализации.
func (c *cycle) propagateDelete(ctx context.Context, bv *branchView) {
	branch := bv.Name
	for _, r := range c.okRemotes() {
		if c.stop() {
			return
		}
		if bv.Remote[r] != StateUnchanged {
			continue // §10.1: удаляем только там, где ветка есть и не менялась
		}
		if c.pushBlocked[r] {
			continue // §25.1: транспортная ошибка этого remote уже зафиксирована
		}
		fresh, exists, err := c.repo.LsRemoteBranch(ctx, r, branch)
		if err != nil {
			// §25.1, строка 1: недоступность remote блокирует его целиком.
			c.pushBlocked[r] = true
			c.addIssue(Issue{
				Remote:  r,
				Branch:  branch,
				Stage:   stageDelete,
				Message: "не удалось проверить состояние ветки перед удалением, remote помечен недоступным до конца цикла: " + err.Error(),
			})
			continue
		}
		if !exists {
			continue // ветки на remote уже нет (удалена ранее)
		}
		if fresh != bv.Tips[r] {
			c.addIssue(Issue{
				Remote:  r,
				Branch:  branch,
				Stage:   stageDelete,
				Message: "конкурентное изменение ветки после fetch: удаление отложено до следующего цикла",
			})
			continue
		}
		if c.dryRunSkip(logAttrs(stageDelete, r, branch, ""), "git push %s --delete refs/heads/%s", r, branch) {
			continue
		}
		if err := c.repo.PushDelete(ctx, r, branch); err != nil {
			// §10.4: частичное удаление — успешные удаления не откатываются,
			// baseline сохраняется, следующий запуск завершит операцию.
			c.addIssue(Issue{
				Remote:  r,
				Branch:  branch,
				Stage:   stageDelete,
				Message: "не удалось удалить ветку на remote: " + err.Error(),
			})
			continue
		}
		c.rep.Counts.PushDeletes++
		c.log.Info("ветка удалена на remote (распространение удаления)", logAttrs(stageDelete, r, branch, "")...)
	}

	if bv.hasLocal() {
		if err := c.repo.UpdateRefs(ctx, []gitapi.RefUpdate{{
			Ref:    headRef(branch),
			Old:    bv.Local,
			Delete: true,
		}}); err != nil {
			c.critical(stageDelete, fmt.Errorf("удаление локальной ветки %s: %w", branch, err))
			return
		}
		c.rep.Counts.Deleted++
		c.log.Info("локальная ветка удалена (распространение удаления)", logAttrs(stageDelete, "", branch, "")...)
	}
}
