package syncengine

import (
	"context"
	"fmt"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// integrateBranch — шаг 6 (§9): интеграция изменений ветки в локальную.
//
// Возвращает итоговый локальный tip ("" — ветка не создана) и признак
// блокировки ветки (MERGE_CONFLICT §9.3 или UNRELATED_HISTORIES §25.4 —
// синхронизация ветки прекращается до следующего запуска).
//
// Порядок remote — по имени (§9.2). Идемпотентность (§16): tip, уже
// включённый в локальную историю, пропускается; fast-forward не создаёт
// коммитов; merge-коммит — только при реальном расхождении (§9.1).
// Ошибки локальных операций (refs/merge/commit) — критические (§15.4).
func (c *cycle) integrateBranch(ctx context.Context, bv *branchView) (gitapi.Hash, bool) {
	branch := bv.Name
	localTip := bv.Local
	created, tipChanged := false, false

	for _, r := range c.okRemotes() {
		if c.stop() {
			break
		}
		tip, ok := bv.Tips[r]
		if !ok {
			continue // ABSENT/DELETED — источника изменений нет
		}
		if localTip == "" {
			// Локальной ветки нет (§25.3-B: пересоздание / новая ветка):
			// создаём из первого по имени remote, где ветка есть. UpdateRefs
			// без Old — создание (single-instance, §3.1).
			if err := c.repo.UpdateRefs(ctx, []gitapi.RefUpdate{{Ref: headRef(branch), New: tip}}); err != nil {
				c.critical(stageIntegrate, fmt.Errorf("создание локальной ветки %s из remote %s: %w", branch, r, err))
				return localTip, false
			}
			localTip = tip
			created, tipChanged = true, true
			c.log.Info("локальная ветка создана из remote", logAttrs(stageIntegrate, r, branch, "")...)
			continue
		}
		if tip == localTip {
			continue // remote уже в локальном состоянии
		}

		// §9.1: отношение историй.
		included, err := c.repo.IsAncestor(ctx, tip, localTip)
		if err != nil {
			c.critical(stageIntegrate, fmt.Errorf("ancestry %s→%s (ветка %s, remote %s): %w", tip, localTip, branch, r, err))
			return localTip, false
		}
		if included {
			continue // удалённая ветка уже предок локальной — уже включена (§9.2)
		}
		ff, err := c.repo.IsAncestor(ctx, localTip, tip)
		if err != nil {
			c.critical(stageIntegrate, fmt.Errorf("ancestry %s→%s (ветка %s, remote %s): %w", localTip, tip, branch, r, err))
			return localTip, false
		}
		if ff {
			// Fast-forward (§9.1.2): merge-коммит не нужен.
			if err := c.repo.UpdateRefs(ctx, []gitapi.RefUpdate{{Ref: headRef(branch), New: tip, Old: localTip}}); err != nil {
				c.critical(stageIntegrate, fmt.Errorf("fast-forward ветки %s: %w", branch, err))
				return localTip, false
			}
			localTip = tip
			tipChanged = true
			c.rep.Counts.Merges++
			c.log.Info("ветка обновлена fast-forward", logAttrs(stageIntegrate, r, branch, "")...)
			continue
		}

		_, okBase, err := c.repo.MergeBase(ctx, localTip, tip)
		if err != nil {
			c.critical(stageIntegrate, fmt.Errorf("merge-base %s %s (ветка %s, remote %s): %w", localTip, tip, branch, r, err))
			return localTip, false
		}
		if !okBase {
			// §25.4: несвязанные истории — автоматическое объединение запрещено.
			c.addIssue(Issue{
				Branch: branch,
				Stage:  stageIntegrate,
				Message: fmt.Sprintf("несвязанные истории ветки %s и remote %s: общей базы нет, "+
					"автоматическое объединение запрещено (§25.4), требуется ручное вмешательство", branch, r),
			})
			return localTip, true
		}

		mr, err := c.repo.MergeTree(ctx, localTip, tip)
		if err != nil {
			c.critical(stageIntegrate, fmt.Errorf("merge-tree %s %s (ветка %s, remote %s): %w", localTip, tip, branch, r, err))
			return localTip, false
		}
		if !mr.Clean {
			// §9.3, §25.1: настоящий merge-конфликт. «Виновного» remote нет —
			// в issue перечисляются участники: remote r и все remote, чьи
			// изменения уже включены в локальное состояние.
			participants := c.conflictParticipants(ctx, bv, r, localTip)
			msg := fmt.Sprintf("конфликт слияния ветки %s: изменения remote %s несовместимы с локальным состоянием (участники: %s)",
				branch, r, stringsJoin(participants))
			if mr.ConflictInfo != "" {
				msg += "; конфликтующие пути: " + truncateRunes(mr.ConflictInfo, 400)
			}
			c.addIssue(Issue{Branch: branch, Stage: stageIntegrate, Message: msg})
			return localTip, true
		}

		// §9.1.3: обычный merge — commit-tree с двумя родителями.
		commit, err := c.repo.CommitTree(ctx, mr.Tree, []gitapi.Hash{localTip, tip},
			fmt.Sprintf("gitbulk: merge branch %s from remote %s", branch, r))
		if err != nil {
			c.critical(stageIntegrate, fmt.Errorf("merge-коммит ветки %s (remote %s): %w", branch, r, err))
			return localTip, false
		}
		if err := c.repo.UpdateRefs(ctx, []gitapi.RefUpdate{{Ref: headRef(branch), New: commit, Old: localTip}}); err != nil {
			c.critical(stageIntegrate, fmt.Errorf("обновление ветки %s после merge: %w", branch, err))
			return localTip, false
		}
		localTip = commit
		tipChanged = true
		c.rep.Counts.Merges++
		c.log.Info("ветка объединена с remote (merge)", logAttrs(stageIntegrate, r, branch, "")...)
	}

	if created {
		c.rep.Counts.CreatedLocal++
	} else if tipChanged {
		c.rep.Counts.Modified++
	}
	return localTip, false
}

// conflictParticipants — участники merge-конфликта (§25.1): remote r и все
// remote, чьи изменения уже включены в локальное состояние (tip является
// предком localTip или совпадает с ним).
func (c *cycle) conflictParticipants(ctx context.Context, bv *branchView, r string, localTip gitapi.Hash) []string {
	participants := []string{r}
	for _, r2 := range c.okRemotes() {
		if r2 == r {
			continue
		}
		tip2, ok := bv.Tips[r2]
		if !ok {
			continue
		}
		included, err := c.repo.IsAncestor(ctx, tip2, localTip)
		if err == nil && included {
			participants = append(participants, r2)
		}
	}
	return participants
}
