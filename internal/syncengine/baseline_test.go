package syncengine

import (
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// syncFixture — типовое «синхронизируемое» состояние: у alpha появился новый
// коммит C2 (MODIFIED), beta стоит на baseline C0 (UNCHANGED), локальная
// ветка на C0; C0 — предок C2 → интеграция через fast-forward.
func syncFixture(f *fakeRepo) {
	f.heads["main"] = "C0"
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C2"})
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C0"})
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "C0"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C0"})
	f.chain("C0", "C2")
}

// TestBaselineAllConfirmed — §12.1: все N remote подтвердили → baseline
// ВСЕХ remote обновляется на общий интегрированный SHA (в одной транзакции).
func TestBaselineAllConfirmed(t *testing.T) {
	f := newFake()
	syncFixture(f)

	rep, err := runFakeCycle(t, f, testRemotes("beta", "alpha"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusSuccess {
		t.Fatalf("статус = %s (issues: %v)", rep.Status, rep.Issues)
	}
	// Интеграция: ff C0→C2; push в beta; alpha уже имел состояние по fetch.
	if f.heads["main"] != "C2" {
		t.Fatalf("локальная ветка = %s, ожидался C2", f.heads["main"])
	}
	if len(f.pushes) != 1 || f.pushes[0] != (pair{"beta", "main"}) {
		t.Fatalf("pushes = %v", f.pushes)
	}
	// Baseline обновлён обоим remote — CAS от C0 к C2.
	upds := f.baselineUpdates()
	if len(upds) != 2 {
		t.Fatalf("baseline-обновлений = %d (ожидалось 2: alpha+beta): %v", len(upds), upds)
	}
	for _, u := range upds {
		if u.New != "C2" || u.Old != "C0" {
			t.Fatalf("некорректное обновление baseline: %+v", u)
		}
	}
	if f.baselines["alpha"]["main"] != "C2" || f.baselines["beta"]["main"] != "C2" {
		t.Fatalf("baseline не применён: %v", f.baselines)
	}
	if len(rep.Baselines) != 1 || rep.Baselines[0] != "b main: обновлён" {
		t.Fatalf("Baselines = %v", rep.Baselines)
	}
}

// TestBaselineOneUnknownRemote — §12.3: один недоступный remote → ветка не
// считается синхронизированной, baseline НЕ обновляется НИ У КОГО.
func TestBaselineOneUnknownRemote(t *testing.T) {
	f := newFake()
	syncFixture(f)
	f.fetchErr["beta"] = errFetch

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s, ожидался PARTIAL_SUCCESS", rep.Status)
	}
	if n := issueCount(rep, stageFetch); n != 1 {
		t.Fatalf("fetch-issues = %d", n)
	}
	if len(f.baselineUpdates()) != 0 {
		t.Fatalf("baseline обновлён при недоступном remote: %v", f.baselineUpdates())
	}
	// Remote-статусы: beta не прошёл fetch и не подтверждён.
	if !remoteStatusOf(rep, "alpha").FetchOK || remoteStatusOf(rep, "beta").FetchOK {
		t.Fatalf("RemoteStatus: %+v", rep.Remotes)
	}
	// ls-remote выполняется для ВСЕХ remote (шаг 9): beta достижим — Verified=true,
	// но fetch не прошёл → ветки не подтверждаются (гейт fetchOK).
	if !remoteStatusOf(rep, "beta").Verified {
		t.Fatalf("beta достижим по ls-remote — Verified ожидался true")
	}
	// Успешные операции сохраняются (§12.2): интеграция выполнена.
	if f.heads["main"] != "C2" {
		t.Fatalf("интеграция не выполнена: %s", f.heads["main"])
	}
}

// TestBaselineFreshDiverged — fresh tip отличается от локального (после fetch
// remote ушёл вперёд/в сторону) → ветка не подтверждена, baseline заморожен.
func TestBaselineFreshDiverged(t *testing.T) {
	f := newFake()
	syncFixture(f)
	f.lsHeads["alpha"] = map[string]gitapi.Hash{"main": "X9"} // расхождение

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s", rep.Status)
	}
	if len(f.baselineUpdates()) != 0 {
		t.Fatalf("baseline обновлён без подтверждения: %v", f.baselineUpdates())
	}
	// Push: alpha пропущен (tracking == localTip по fetch — §11.1), beta — отправлен.
	// Расхождение alpha (fresh X9) ловит ВЕРИФИКАЦИЯ: fresh != localTip → baseline заморожен.
	if len(f.pushes) != 1 || f.pushes[0] != (pair{"beta", "main"}) {
		t.Fatalf("pushes = %v", f.pushes)
	}
	if len(rep.Baselines) != 1 || rep.Baselines[0] != "b main: не тронут (ветка в remote alpha не в синхронном состоянии)" {
		t.Fatalf("заметки baseline: %v", rep.Baselines)
	}
}

// TestBaselineIdempotent — §16: повторный цикл на синхронизированных данных —
// нулевые действия (нет транзакций, нет push, SUCCESS).
func TestBaselineIdempotent(t *testing.T) {
	f := newFake()
	f.heads["main"] = "C1"
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C1"})

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusSuccess {
		t.Fatalf("статус = %s (issues: %v)", rep.Status, rep.Issues)
	}
	if len(f.refTxs) != 0 || len(f.pushes) != 0 || len(f.commits) != 0 {
		t.Fatalf("повторный цикл должен быть без действий: tx=%d push=%d commits=%d",
			len(f.refTxs), len(f.pushes), len(f.commits))
	}
	if len(rep.Baselines) != 0 {
		t.Fatalf("baseline-заметки на стабильных данных: %v", rep.Baselines)
	}
	if rep.Counts.Branches != 1 || rep.Counts.Merges != 0 || rep.Counts.Pushes != 0 {
		t.Fatalf("счётчики: %+v", rep.Counts)
	}
}

// TestBaselineFinalizeDeletion — §10.4: удаление распространено, fresh-ветки
// нет нигде, UNKNOWN нет → baseline-refs всех remote удаляются одной
// транзакцией; итог — SUCCESS.
func TestBaselineFinalizeDeletion(t *testing.T) {
	f := newFake()
	f.heads["main"] = "C1"
	f.setTracking("alpha", map[string]gitapi.Hash{}) // ветка удалена на alpha
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C1"})

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusSuccess {
		t.Fatalf("статус = %s (issues: %v)", rep.Status, rep.Issues)
	}
	// Удаление распространено в beta, локальная ветка удалена.
	if len(f.pushDeletes) != 1 || f.pushDeletes[0] != (pair{"beta", "main"}) {
		t.Fatalf("pushDeletes = %v", f.pushDeletes)
	}
	if _, ok := f.heads["main"]; ok {
		t.Fatalf("локальная ветка не удалена")
	}
	// Baseline удалён ОДНОЙ транзакцией с CAS.
	delUpds := f.baselineUpdates()
	if len(delUpds) != 2 {
		t.Fatalf("baseline-удалений = %d: %v", len(delUpds), delUpds)
	}
	for _, u := range delUpds {
		if !u.Delete || u.Old != "C1" {
			t.Fatalf("некорректное удаление baseline: %+v", u)
		}
	}
	if f.baselines["alpha"]["main"] != "" || f.baselines["beta"]["main"] != "" {
		t.Fatalf("baseline не удалён: %v", f.baselines)
	}
	if len(rep.Baselines) != 1 || rep.Baselines[0] != "b main: удалён" {
		t.Fatalf("Baselines = %v", rep.Baselines)
	}
	if rep.Counts.PushDeletes != 1 || rep.Counts.Deleted != 1 {
		t.Fatalf("счётчики: %+v", rep.Counts)
	}
}

// TestDeferredDeleteKeepsBaseline — §25.2: при UNKNOWN-remote завершение
// удаления отложено, baseline сохраняется, никаких push-delete.
func TestDeferredDeleteKeepsBaseline(t *testing.T) {
	f := newFake()
	f.setTracking("beta", map[string]gitapi.Hash{}) // beta удалил ветку
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C1"})
	f.fetchErr["alpha"] = errFetch

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s", rep.Status)
	}
	if len(f.pushDeletes) != 0 {
		t.Fatalf("push-delete при UNKNOWN-remote: %v", f.pushDeletes)
	}
	// §25.2: пушить ветку тоже нечего (распространять нечего) — действий нет.
	if len(f.pushes) != 0 {
		t.Fatalf("push при отложенном удалении: %v", f.pushes)
	}
	if f.baselines["alpha"]["main"] != "C1" || f.baselines["beta"]["main"] != "C1" {
		t.Fatalf("baseline должен сохраниться: %v", f.baselines)
	}
	if len(f.baselineUpdates()) != 0 {
		t.Fatalf("baseline изменён при отложенном удалении: %v", f.baselineUpdates())
	}
}

// TestBaselineVerifyLsError — ошибка верификации remote: ветка не
// подтверждена, baseline заморожен, issue этапа verify.
func TestBaselineVerifyLsError(t *testing.T) {
	f := newFake()
	syncFixture(f)
	f.lsHeadsErr["beta"] = errFetch

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s", rep.Status)
	}
	if n := issueCount(rep, stageVerify); n != 1 {
		t.Fatalf("verify-issues = %d", n)
	}
	if remoteStatusOf(rep, "beta").Verified {
		t.Fatalf("beta не должен быть подтверждён (ls-remote падает)")
	}
	if len(f.baselineUpdates()) != 0 {
		t.Fatalf("baseline обновлён при непроверенном remote: %v", f.baselineUpdates())
	}
}

// TestBaselinePerBranch — B2: подтверждение per-branch: подтверждённая ветка
// получает baseline, ветка с ошибкой push в один из remote — нет.
func TestBaselinePerBranch(t *testing.T) {
	f := newFake()
	f.heads["main"] = "C0"
	f.heads["feature"] = "F0"
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C2", "feature": "F2"})
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C0", "feature": "F0"})
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "C0", "feature": "F0"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C0", "feature": "F0"})
	f.chain("C0", "C2")
	f.chain("F0", "F2")
	f.pushErr[pair{"beta", "feature"}] = errPush

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s", rep.Status)
	}
	// main: подтверждён обеими сторонами → baseline обновлён.
	if f.baselines["alpha"]["main"] != "C2" || f.baselines["beta"]["main"] != "C2" {
		t.Fatalf("baseline main не обновлён: %v", f.baselines)
	}
	// feature: push в beta не прошёл → fresh ≠ local → baseline заморожен.
	if f.baselines["alpha"]["feature"] != "F0" || f.baselines["beta"]["feature"] != "F0" {
		t.Fatalf("baseline feature не должен обновляться: %v", f.baselines)
	}
	if f.heads["feature"] != "F2" {
		t.Fatalf("интеграция feature должна выполниться: %s", f.heads["feature"])
	}
	// Заметки: main обновлён, feature не тронут.
	notes := rep.Baselines
	if len(notes) != 2 {
		t.Fatalf("заметки baseline: %v", notes)
	}
	if notes[0] != "b feature: не тронут (ветка в remote beta не в синхронном состоянии)" {
		t.Fatalf("заметка feature: %q", notes[0])
	}
	if notes[1] != "b main: обновлён" {
		t.Fatalf("заметка main: %q", notes[1])
	}
}

// TestBaselineSingleTransaction — §25.6: обновления baseline нескольких веток
// применяются ОДНОЙ транзакцией «все или ничего».
func TestBaselineSingleTransaction(t *testing.T) {
	f := newFake()
	f.heads["main"] = "C0"
	f.heads["feature"] = "F0"
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C2", "feature": "F2"})
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C0", "feature": "F0"})
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "C0", "feature": "F0"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C0", "feature": "F0"})
	f.chain("C0", "C2")
	f.chain("F0", "F2")

	_, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	// Последняя транзакция — baseline: 2 ветки × 2 remote = 4 обновления.
	last := f.refTxs[len(f.refTxs)-1]
	baseInLast := 0
	for _, u := range last {
		if strings.HasPrefix(u.Ref, "refs/sync/baseline/") {
			baseInLast++
		}
	}
	if baseInLast != 4 {
		t.Fatalf("в итоговой транзакции %d baseline-обновлений (ожидалось 4): %v", baseInLast, last)
	}
}

func remoteStatusOf(rep *Report, name string) RemoteStatus {
	for _, rs := range rep.Remotes {
		if rs.Name == name {
			return rs
		}
	}
	return RemoteStatus{}
}

var _ = gitapi.Hash("")
