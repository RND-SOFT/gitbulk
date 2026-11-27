package syncengine

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// runFakeCycleCtx — цикл на моке с собственным контекстом.
func runFakeCycleCtx(t *testing.T, ctx context.Context, repo *fakeRepo, remotes []Remote) (*Report, error) {
	t.Helper()
	cfg := &Config{Path: "/tmp/fake-local.git", Remotes: remotes}
	c := newCycle(cfg, testLogger())
	c.repo = repo
	defer c.finish()
	return c.run(ctx)
}

// TestCycleHappyPathReport — полный успешный цикл: отчёт заполнен
// (времена, remote-статусы, счётчики, код возврата 0).
func TestCycleHappyPathReport(t *testing.T) {
	f := newFake()
	syncFixture(f)

	rep, err := runFakeCycle(t, f, testRemotes("beta", "alpha"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.ExitCode() != exitSuccess {
		t.Fatalf("код = %d (статус %s)", rep.ExitCode(), rep.Status)
	}
	if rep.StartedAt.IsZero() || rep.FinishedAt.Before(rep.StartedAt) {
		t.Fatalf("времена отчёта: start=%v finish=%v", rep.StartedAt, rep.FinishedAt)
	}
	if len(rep.Remotes) != 2 || rep.Remotes[0].Name != "alpha" {
		t.Fatalf("RemoteStatus: %+v", rep.Remotes)
	}
	cnt := rep.Counts
	if cnt.Branches != 1 || cnt.Modified != 1 || cnt.Merges != 1 || cnt.Pushes != 1 || cnt.Errors != 0 {
		t.Fatalf("счётчики: %+v", cnt)
	}
	if len(rep.Issues) != 0 {
		t.Fatalf("issues: %v", rep.Issues)
	}
}

// TestCycleHealthCritical — §15.4: критическая ошибка локального репозитория
// → статус FAILED, ошибка возвращается, цикл останавливается ДО fetch.
func TestCycleHealthCritical(t *testing.T) {
	f := newFake()
	f.healthErr = errors.New("свежие lock-файлы")

	rep, err := runFakeCycle(t, f, testRemotes("alpha"))
	if err == nil || !errors.Is(err, f.healthErr) {
		t.Fatalf("ожидалась критическая ошибка, получено %v", err)
	}
	if rep.Status != StatusFailed || rep.ExitCode() != exitFailed {
		t.Fatalf("статус = %s, код = %d", rep.Status, rep.ExitCode())
	}
	if len(f.fetches) != 0 {
		t.Fatalf("fetch не должен выполняться после провала Health")
	}
	if n := issueCount(rep, stagePrepare); n != 1 {
		t.Fatalf("prepare-issues = %d", n)
	}
}

// TestCycleLocalRefsCritical — §15.4: невозможность сохранить refs — критично.
func TestCycleLocalRefsCritical(t *testing.T) {
	f := newFake()
	syncFixture(f)
	f.updateErr = errors.New("нет места на диске")

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err == nil {
		t.Fatalf("ожидалась критическая ошибка")
	}
	if rep.Status != StatusFailed || rep.ExitCode() != exitFailed {
		t.Fatalf("статус = %s", rep.Status)
	}
}

// TestCycleEnsureRemoteFailure — ошибка настройки remote приравнивается к
// недоступности (§6.1, §15.1): state UNKNOWN, остальные продолжают.
func TestCycleEnsureRemoteFailure(t *testing.T) {
	f := newFake()
	syncFixture(f)
	f.ensureErr["beta"] = errors.New("git remote add: отказ")

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s", rep.Status)
	}
	if n := issueCount(rep, stagePrepare); n != 1 {
		t.Fatalf("prepare-issues = %d", n)
	}
	// Fetch по beta не выполнялся.
	if hasRemote2(f.fetches, "beta") {
		t.Fatalf("fetch по ненастроенному remote выполнен")
	}
	// alpha продолжает работать: интеграция и push выполнены.
	if f.heads["main"] != "C2" || len(f.pushes) != 0 {
		t.Fatalf("alpha не отработал: heads=%v pushes=%v", f.heads, f.pushes)
	}
}

// hasRemote2 — проверка вхождения remote в список имён.
func hasRemote2(list []string, remote string) bool {
	for _, v := range list {
		if v == remote {
			return true
		}
	}
	return false
}

// TestCycleInterrupted — прерывание до начала работы: PARTIAL_SUCCESS,
// issue «цикл прерван», ошибка контекста.
func TestCycleInterrupted(t *testing.T) {
	f := newFake()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	rep, err := runFakeCycleCtx(t, ctx, f, testRemotes("alpha"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("ошибка = %v, ожидалась отмена контекста", err)
	}
	if rep.Status != StatusPartial || rep.ExitCode() != exitPartial {
		t.Fatalf("статус = %s, код = %d", rep.Status, rep.ExitCode())
	}
	if n := issueCount(rep, stageInterrupt); n != 1 {
		t.Fatalf("interrupt-issues = %d", n)
	}
}

// TestCycleDeleteConflict — §10.2, §25.3-A: удаление + изменение — конфликт:
// изменения интегрируются локально, ветка НИКУДА не пушится, baseline заморожен.
func TestCycleDeleteConflict(t *testing.T) {
	f := newFake()
	f.heads["main"] = "C0"
	f.setTracking("alpha", map[string]gitapi.Hash{}) // alpha удалил ветку
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C2"})
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "C0"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C0"})
	f.chain("C0", "C2")

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s", rep.Status)
	}
	if n := issueCount(rep, stageDelete); n != 1 {
		t.Fatalf("delete-issues = %d: %v", n, rep.Issues)
	}
	// Изменения beta интегрированы (не теряем), но push не выполнялся.
	if f.heads["main"] != "C2" {
		t.Fatalf("изменения конфликтной ветки не интегрированы: %s", f.heads["main"])
	}
	if len(f.pushes) != 0 {
		t.Fatalf("конфликтная ветка не должна пушиться: %v", f.pushes)
	}
	if len(f.baselineUpdates()) != 0 {
		t.Fatalf("baseline конфликтной ветки должен быть заморожен")
	}
	if rep.Counts.BranchConflicts != 1 {
		t.Fatalf("BranchConflicts = %d", rep.Counts.BranchConflicts)
	}
}

// TestCycleUnpublishedBlocksDeletion — §10.1: неопубликованные коммиты
// запрещают удаление: ветка живёт обычной жизнью, удаливший remote не получает
// push (K1), остальные получают.
func TestCycleUnpublishedBlocksDeletion(t *testing.T) {
	f := newFake()
	f.heads["main"] = "C2"                           // неопубликованные коммиты (baseline C1)
	f.setTracking("alpha", map[string]gitapi.Hash{}) // alpha удалил ветку
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C1"})
	f.chain("C1", "C2")

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	// Ветка жива: локальная не удалена, push только в beta.
	if _, ok := f.heads["main"]; !ok {
		t.Fatalf("локальная ветка с неопубликованными коммитами удалена (§10.1)")
	}
	if len(f.pushes) != 1 || f.pushes[0] != (pair{"beta", "main"}) {
		t.Fatalf("pushes = %v, ожидался только beta", f.pushes)
	}
	if len(f.pushDeletes) != 0 {
		t.Fatalf("удаление не должно распространяться: %v", f.pushDeletes)
	}
	// fresh alpha пуст → подтверждения нет, baseline заморожен.
	if len(f.baselineUpdates()) != 0 {
		t.Fatalf("baseline не должен обновляться (alpha не подтверждён)")
	}
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s", rep.Status)
	}
}

// TestCycleSteadyWithFailedFetch — стабильное состояние при недоступном remote:
// изменений нет, но подтверждения тоже нет → PARTIAL_SUCCESS (§12.3).
func TestCycleSteadyWithFailedFetch(t *testing.T) {
	f := newFake()
	f.heads["main"] = "C1"
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C1"})
	f.fetchErr["beta"] = errFetch

	rep, err := runFakeCycle(t, f, testRemotes("alpha", "beta"))
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s", rep.Status)
	}
	if rep.Counts.Pushes != 0 || rep.Counts.Merges != 0 {
		t.Fatalf("работать нечего: %+v", rep.Counts)
	}
}

// TestReportExitCode — коды возврата статусов (§19).
func TestReportExitCode(t *testing.T) {
	cases := []struct {
		status Status
		want   int
	}{{StatusSuccess, 0}, {StatusPartial, 1}, {StatusFailed, 2}, {Status(""), 2}}
	for _, c := range cases {
		r := &Report{Status: c.status}
		if got := r.ExitCode(); got != c.want {
			t.Fatalf("ExitCode(%s) = %d, ожидался %d", c.status, got, c.want)
		}
	}
}

// TestRunCycleInvalidConfig — неверный вход (нет remote) — ошибка до
// каких-либо операций с репозиторием.
func TestRunCycleInvalidConfig(t *testing.T) {
	dir := t.TempDir()
	rep, err := RunCycle(context.Background(), &Config{Path: filepath.Join(dir, "local.git")}, nil)
	if err == nil || rep != nil {
		t.Fatalf("ожидалась ошибка без отчёта, получены rep=%v err=%v", rep, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "local.git")); !os.IsNotExist(err) {
		t.Fatalf("репозиторий не должен создаваться при неверном входе: %v", err)
	}
}

// TestRunCycleNilLogger — RunCycle устойчив к nil-логгеру (используется
// slog.Default()).
func TestRunCycleNilLogger(t *testing.T) {
	prev := slog.Default()
	slog.SetDefault(testLogger())
	defer slog.SetDefault(prev)

	dir := t.TempDir()
	cfg := &Config{Path: filepath.Join(dir, "local.git"), Remotes: testRemotes("alpha")}
	rep, err := RunCycle(context.Background(), cfg, nil)
	if err != nil {
		t.Fatalf("RunCycle: %v", err)
	}
	// remote не настроен (URL фиктивный) → UNKNOWN, но цикл не критичен.
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s, ожидался PARTIAL_SUCCESS (недоступный remote)", rep.Status)
	}
}

// TestCycleDryRun — dry run: локальная интеграция выполняется, отправка
// (push, удаление, теги) — нет; статус SUCCESS, baseline не обновляется.
func TestCycleDryRun(t *testing.T) {
	f := newFake()
	syncFixture(f)
	// тег v1 есть только в alpha: в dry run он получается (чтение), но не
	// отправляется в beta.
	f.lsTags = map[string]map[string]gitapi.Hash{
		"alpha": {"v1": "TAG1"},
		"beta":  {},
	}

	c := newCycle(&Config{Path: "/tmp/fake-local.git", Remotes: testRemotes("beta", "alpha"), DryRun: true}, testLogger())
	c.repo = f
	defer c.finish()
	rep, err := c.run(context.Background())
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	c.finish() // статус отчёта формируется при завершении цикла
	if !rep.DryRun || rep.Status != StatusSuccess {
		t.Fatalf("статус = %s, DryRun=%v (issues: %v)", rep.Status, rep.DryRun, rep.Issues)
	}
	// интеграция выполнена локально
	if f.heads["main"] != "C2" {
		t.Fatalf("локальная интеграция не выполнена: main=%s", f.heads["main"])
	}
	// ничего не отправлено
	if len(f.pushes) != 0 || len(f.pushDeletes) != 0 || len(f.pushTags) != 0 {
		t.Fatalf("dry run отправлял в remote: pushes=%v deletes=%v tags=%v", f.pushes, f.pushDeletes, f.pushTags)
	}
	if f.tags["v1"] != "TAG1" {
		t.Fatalf("получение тега (чтение) должно выполняться: tags=%v", f.tags)
	}
	if len(f.baselineUpdates()) != 0 {
		t.Fatalf("baseline обновлён без подтверждения: %v", f.baselineUpdates())
	}
	if c.rep.Counts.Pushes != 0 || c.rep.Counts.TagsPushed != 0 {
		t.Fatalf("счётчики отправки в dry run: %+v", c.rep.Counts)
	}
}

var _ = gitapi.Hash("")

// deleteFixture — alpha удалил ветку main, beta не менял её относительно
// baseline: решение — распространение удаления (§10.1).
func deleteFixture() *fakeRepo {
	f := newFake()
	f.heads["main"] = "C0"
	f.setTracking("alpha", map[string]gitapi.Hash{})            // alpha удалил ветку
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C0"}) // beta не менял
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "C0"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C0"})
	return f
}

// TestCycleDryRunPropagateDelete — dry run при распространении удаления:
// удаление на remote не выполняется, локальная ветка удаляется (локальная
// операция, как и интеграция), baseline сохраняется до подтверждения;
// следующий обычный цикл завершает удаление.
func TestCycleDryRunPropagateDelete(t *testing.T) {
	f := deleteFixture()
	cfg := &Config{Path: "/tmp/fake-local.git", Remotes: testRemotes("alpha", "beta"), DryRun: true}

	c := newCycle(cfg, testLogger())
	c.repo = f
	rep, err := c.run(context.Background())
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	c.finish()
	if rep.Status != StatusSuccess {
		t.Fatalf("dry run: статус %s (issues: %v)", rep.Status, rep.Issues)
	}
	if len(f.pushDeletes) != 0 {
		t.Fatalf("dry run не должен удалять ветку на remote: %v", f.pushDeletes)
	}
	if _, exists := f.heads["main"]; exists {
		t.Fatalf("локальная ветка должна быть удалена и в dry run (локальная операция): %s", f.heads["main"])
	}
	if len(f.baselineUpdates()) != 0 {
		t.Fatalf("baseline должен сохраняться до подтверждения: %v", f.baselineUpdates())
	}

	// Обычный цикл после dry run завершает удаление: push-delete в beta,
	// baseline удалён после подтверждения отсутствия ветки во всех remote.
	cfg.DryRun = false
	c = newCycle(cfg, testLogger())
	c.repo = f
	rep, err = c.run(context.Background())
	if err != nil {
		t.Fatalf("цикл после dry run: %v", err)
	}
	c.finish()
	if rep.Status != StatusSuccess {
		t.Fatalf("статус = %s (issues: %v)", rep.Status, rep.Issues)
	}
	if len(f.pushDeletes) != 1 || f.pushDeletes[0] != (pair{"beta", "main"}) {
		t.Fatalf("pushDeletes = %v, ожидался только beta/main", f.pushDeletes)
	}
	if n := len(f.baselineUpdates()); n != 2 {
		t.Fatalf("baseline-refs удалённых: %d, ожидалось 2 (alpha, beta)", n)
	}
}
