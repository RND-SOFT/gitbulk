package syncengine

import "fmt"

// decisionKind — тип решения по ветке, вырабатываемого на шаге 5.
type decisionKind string

const (
	// decisionIntegrate — живая ветка: интеграция (шаг 6) + push (шаг 7).
	// Также: пересоздание локальной ветки из remote (localMissing, §25.3-B)
	// и «удаление запрещено из-за неопубликованных коммитов» (§10.1).
	decisionIntegrate decisionKind = "integrate"
	// decisionDeleteConflict — конфликт удаления (§10.2, §25.3-A): ветка
	// интегрируется локально, но НИКУДА не пушится.
	decisionDeleteConflict decisionKind = "delete-conflict"
	// decisionDeferredDelete — удаление отложено целиком (§25.2): неизвестно
	// состояние хотя бы одного remote — никаких операций с веткой в этом цикле.
	decisionDeferredDelete decisionKind = "deferred-delete"
	// decisionPropagateDelete — распространение удаления (§10.1, §10.3):
	// PushDelete в remote, где ветка ещё есть, удаление локальной ветки;
	// baseline сохраняется (§10.4), финализация — на шаге 9.
	decisionPropagateDelete decisionKind = "propagate-delete"
	// decisionFinalizeDelete — ветки нет нигде, baseline остался: завершение
	// удаления после верификации отсутствия во всех remote (шаг 9, §10.4).
	decisionFinalizeDelete decisionKind = "finalize-delete"
)

// branchDecision — результат таблицы решений шага 5 для одной ветки.
type branchDecision struct {
	Branch string
	Kind   decisionKind
	// DeletingRemotes — известные remote в состоянии DELETED.
	DeletingRemotes []string
	// ChangedRemotes — известные remote в состоянии MODIFIED/CREATED.
	ChangedRemotes []string
	// LocalUnpublished — локальная ветка содержит неопубликованные коммиты (§10.1).
	LocalUnpublished bool
	// AnyUnknown — есть remote в состоянии UNKNOWN.
	AnyUnknown bool
}

// decideBranch — ЧИСТАЯ функция шага 5: решение по ветке на основании
// снапшота состояний (без каких-либо git-операций).
//
// Порядок анализа (§10, §25.2, §25.3):
//
//  1. deleting && changed                      → конфликт удаления (§10.2);
//  2. deleting && !changed && anyUnknown       → удаление отложено (§25.2);
//  3. deleting && !changed && localUnpublished → удаление запрещено (§10.1),
//     ветка живёт обычной жизнью;
//  4. deleting && !changed                     → распространение удаления;
//  5. localMissing && нет ветки ни в одном OK-remote → финализация удаления
//     по baselines (после верификации на шаге 9);
//  6. иначе                                     → обычная интеграция
//     (localMissing с веткой у remote — пересоздание в шаге 6, §25.3-B).
//
// Ревью K1.2: UNKNOWN не подавляет детекцию конфликта среди известных remote
// (проверка deleting && changed стоит раньше anyUnknown).
func decideBranch(bv *branchView) branchDecision {
	d := branchDecision{Branch: bv.Name}
	for _, r := range sortedNames(bv.Remote) {
		switch bv.Remote[r] {
		case StateDeleted:
			d.DeletingRemotes = append(d.DeletingRemotes, r)
		case StateModified, StateCreated:
			d.ChangedRemotes = append(d.ChangedRemotes, r)
		}
	}
	deleting := len(d.DeletingRemotes) > 0
	changed := len(d.ChangedRemotes) > 0
	d.AnyUnknown = bv.anyState(StateUnknown)
	d.LocalUnpublished = bv.unpublishedLocal()

	switch {
	case deleting && changed:
		d.Kind = decisionDeleteConflict
	case deleting && d.AnyUnknown:
		d.Kind = decisionDeferredDelete
	case deleting && d.LocalUnpublished:
		d.Kind = decisionIntegrate
	case deleting:
		d.Kind = decisionPropagateDelete
	case !bv.hasLocal() && !bv.hasRemoteBranch():
		// Ветка отсутствует локально и во всех OK-remote. Baseline есть по
		// построению множества веток (§7) — остаётся дождаться подтверждения
		// отсутствия и удалить baseline (шаг 9).
		d.Kind = decisionFinalizeDelete
	default:
		d.Kind = decisionIntegrate
	}
	return d
}

// deleteConflictMessage — текст issue для конфликта удаления (§10.2, §25.3-A).
func deleteConflictMessage(d branchDecision) string {
	return fmt.Sprintf(
		"конфликт удаления ветки %s (§10.2): ветка удалена в remote %s, но изменена в remote %s; "+
			"изменения не отбрасываются, удаление не распространяется, ветка не публикуется до разрешения конфликта",
		d.Branch, stringsJoin(d.DeletingRemotes), stringsJoin(d.ChangedRemotes))
}
