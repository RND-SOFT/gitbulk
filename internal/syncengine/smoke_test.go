package syncengine

// smoke_test.go — дымовые тесты движка с реальным gitapi + gittest
// (крошечные репозитории). Полный набор приёмочных сценариев §23 —
// задача следующего этапа; здесь покрыты базовые траектории.

import (
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

// smokeCfg — конфигурация цикла на реальных репозиториях.
func smokeCfg(t *testing.T, local string, remotes ...[2]string) *config.SyncConfig {
	t.Helper()
	cfg := &config.SyncConfig{
		Local:   config.LocalConfig{Path: local},
		Timeout: "2m",
	}
	for _, r := range remotes {
		cfg.Remotes = append(cfg.Remotes, config.Remote{Name: r[0], URL: r[1]})
	}
	return cfg
}

// refOf — OID ref в репозитории (пусто — ref отсутствует; exit 1 от
// rev-parse --verify --quiet не считается ошибкой теста).
func refOf(t *testing.T, repo, ref string) string {
	t.Helper()
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", ref)
	cmd.Dir = repo
	cmd.Env = gittest.Env(t)
	out, err := cmd.Output()
	if err != nil {
		return "" // ref отсутствует
	}
	return strings.TrimSpace(string(out))
}

// TestSmokeSyncSpreadAndIdempotent — §23.1: коммит появляется в одном remote,
// распространяется во все остальные; baseline обновляется; повторный цикл
// ничего не делает (§16, идемпотентность).
func TestSmokeSyncSpreadAndIdempotent(t *testing.T) {
	remoteA := gittest.NewRemote(t, "a")
	remoteB := gittest.NewRemote(t, "b")
	local := filepath.Join(t.TempDir(), "local.git")
	cfg := smokeCfg(t, local, [2]string{"alpha", remoteA}, [2]string{"beta", remoteB})
	log := testLogger()

	// Цикл 1: ветка main есть только в alpha (CREATED) → локальная ветка,
	// распространение в beta, создание baseline у обоих.
	base := gittest.Seed(t, remoteA, "main", "base")
	rep, err := RunCycle(context.Background(), cfg, log)
	if err != nil {
		t.Fatalf("цикл 1: %v", err)
	}
	if rep.Status != StatusSuccess {
		t.Fatalf("цикл 1: статус %s (issues: %v)", rep.Status, rep.Issues)
	}
	if got := refOf(t, remoteB, "refs/heads/main"); got != string(base) {
		t.Fatalf("beta/main = %s, ожидался %s", got, base)
	}
	if got := refOf(t, local, "refs/sync/baseline/alpha/heads/main"); got != string(base) {
		t.Fatalf("baseline alpha = %s, ожидался %s", got, base)
	}
	if got := refOf(t, local, "refs/sync/baseline/beta/heads/main"); got != string(base) {
		t.Fatalf("baseline beta = %s, ожидался %s", got, base)
	}
	if rep.Counts.CreatedLocal != 1 || rep.Counts.Pushes != 1 {
		t.Fatalf("счётчики цикла 1: %+v", rep.Counts)
	}

	// Цикл 2: новый коммит в alpha → ff-интеграция, push в beta, baseline.
	next := gittest.Seed(t, remoteA, "main", "second")
	rep, err = RunCycle(context.Background(), cfg, log)
	if err != nil {
		t.Fatalf("цикл 2: %v", err)
	}
	if rep.Status != StatusSuccess {
		t.Fatalf("цикл 2: статус %s (issues: %v)", rep.Status, rep.Issues)
	}
	if got := refOf(t, remoteB, "refs/heads/main"); got != string(next) {
		t.Fatalf("beta/main = %s, ожидался %s", got, next)
	}
	if rep.Counts.Merges != 1 || rep.Counts.Pushes != 1 {
		t.Fatalf("счётчики цикла 2: %+v", rep.Counts)
	}

	// Цикл 3: стабильное состояние — нулевые действия.
	rep, err = RunCycle(context.Background(), cfg, log)
	if err != nil {
		t.Fatalf("цикл 3: %v", err)
	}
	if rep.Status != StatusSuccess {
		t.Fatalf("цикл 3: статус %s (issues: %v)", rep.Status, rep.Issues)
	}
	if c := rep.Counts; c.Merges != 0 || c.Pushes != 0 || c.CreatedLocal != 0 || c.Modified != 0 {
		t.Fatalf("повторный цикл должен быть без действий: %+v", c)
	}
	if len(rep.Baselines) != 0 {
		t.Fatalf("baseline-заметки на стабильных данных: %v", rep.Baselines)
	}
}

// TestSmokeMergeConflictIsolation — §23.4/§23.5: конфликт одной ветки
// (независимые коммиты в двух remote) не блокирует остальные ветки:
// конфликтная ветка не пушится, неконфликтная синхронизируется.
func TestSmokeMergeConflictIsolation(t *testing.T) {
	remoteA := gittest.NewRemote(t, "a")
	remoteB := gittest.NewRemote(t, "b")
	local := filepath.Join(t.TempDir(), "local.git")
	cfg := smokeCfg(t, local, [2]string{"alpha", remoteA}, [2]string{"beta", remoteB})
	log := testLogger()

	// Цикл 1: общая база (main) расходится по обоим remote.
	base := gittest.Seed(t, remoteA, "main", "base")
	if _, err := RunCycle(context.Background(), cfg, log); err != nil {
		t.Fatalf("цикл 1: %v", err)
	}

	// Независимые коммиты ОДНОЙ ветки в двух remote (один файл → конфликт).
	ca := gittest.Seed(t, remoteA, "main", "a-change")
	cb := gittest.Seed(t, remoteB, "main", "b-change")
	// Неконфликтная ветка: коммит только в alpha.
	f1 := gittest.Seed(t, remoteA, "feature", "feature-work")

	rep, err := RunCycle(context.Background(), cfg, log)
	if err != nil {
		t.Fatalf("цикл 2: %v", err)
	}
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s, ожидался PARTIAL_SUCCESS (issues: %v)", rep.Status, rep.Issues)
	}
	if rep.Counts.BranchConflicts != 1 {
		t.Fatalf("BranchConflicts = %d, ожидался 1", rep.Counts.BranchConflicts)
	}
	if n := issueCount(rep, stageIntegrate); n != 1 {
		t.Fatalf("integrate-issues = %d: %v", n, rep.Issues)
	}
	if !strings.Contains(rep.Issues[0].Message, "alpha") || !strings.Contains(rep.Issues[0].Message, "beta") {
		t.Fatalf("issue без участников конфликта: %s", rep.Issues[0].Message)
	}
	if !strings.Contains(rep.Issues[0].Message, "КОНФЛИКТ") {
		t.Fatalf("issue без диагностики git: %s", rep.Issues[0].Message)
	}

	// Конфликтная ветка main: remote не перезаписаны, остались на своих коммитах.
	if got := refOf(t, remoteA, "refs/heads/main"); got != string(ca) {
		t.Fatalf("alpha/main = %s, ожидался %s (push конфликтной ветки)", got, ca)
	}
	if got := refOf(t, remoteB, "refs/heads/main"); got != string(cb) {
		t.Fatalf("beta/main = %s, ожидался %s (push конфликтной ветки)", got, cb)
	}
	// §9.3: успешно выполненная часть интеграции СОХРАНЯЕТСЯ: fast-forward до
	// коммита alpha прошёл до конфликта с beta; merge-коммит не создан.
	if got := refOf(t, local, "refs/heads/main"); got != string(ca) {
		t.Fatalf("local/main = %s, ожидался %s (ff до alpha сохранён)", got, ca)
	}
	// Baseline конфликтной ветки заморожен.
	if got := refOf(t, local, "refs/sync/baseline/alpha/heads/main"); got != string(base) {
		t.Fatalf("baseline alpha/main = %s, ожидался %s", got, base)
	}
	// Неконфликтная ветка feature синхронизирована (изоляция веток).
	if got := refOf(t, remoteB, "refs/heads/feature"); got != string(f1) {
		t.Fatalf("beta/feature = %s, ожидался %s", got, f1)
	}
	if got := refOf(t, local, "refs/sync/baseline/beta/heads/feature"); got != string(f1) {
		t.Fatalf("baseline beta/feature = %s, ожидался %s", got, f1)
	}
}

// TestSmokeRunSingleCycle — публичная точка входа Run: конфиг из файла,
// одиночный цикл, код возврата 0.
func TestSmokeRunSingleCycle(t *testing.T) {
	remoteA := gittest.NewRemote(t, "a")
	remoteB := gittest.NewRemote(t, "b")
	local := filepath.Join(t.TempDir(), "local.git")

	path := filepath.Join(t.TempDir(), "gitbulk.sync.yml")
	body := "local:\n  path: " + local + "\nremotes:\n  - name: alpha\n    url: " + remoteA +
		"\n  - name: beta\n    url: " + remoteB + "\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	tip := gittest.Seed(t, remoteA, "main", "run-base")
	code, err := Run(context.Background(), path, Options{LogLevel: slog.LevelError})
	if err != nil {
		t.Fatalf("Run: %v (код %d)", err, code)
	}
	if code != exitSuccess {
		t.Fatalf("код = %d, ожидался 0", code)
	}
	if got := refOf(t, remoteB, "refs/heads/main"); got != string(tip) {
		t.Fatalf("beta/main = %s, ожидался %s", got, tip)
	}
	if got := refOf(t, local, "refs/sync/baseline/alpha/heads/main"); got != string(tip) {
		t.Fatalf("baseline alpha = %s", got)
	}
}

// TestSmokeUnrelatedHistories — §25.4: несвязанные истории не объединяются
// автоматически, ветка блокируется, ошибки фиксируются.
func TestSmokeUnrelatedHistories(t *testing.T) {
	remoteA := gittest.NewRemote(t, "a")
	remoteB := gittest.NewRemote(t, "b")
	local := filepath.Join(t.TempDir(), "local.git")
	cfg := smokeCfg(t, local, [2]string{"alpha", remoteA}, [2]string{"beta", remoteB})
	log := testLogger()

	// Независимые корневые коммиты одной ветки в двух remote — общей базы нет.
	aTip := gittest.Seed(t, remoteA, "main", "root-a")
	bTip := gittest.Seed(t, remoteB, "main", "root-b")

	rep, err := RunCycle(context.Background(), cfg, log)
	if err != nil {
		t.Fatalf("цикл: %v", err)
	}
	if rep.Status != StatusPartial {
		t.Fatalf("статус = %s, ожидался PARTIAL_SUCCESS", rep.Status)
	}
	if rep.Counts.BranchConflicts != 1 {
		t.Fatalf("BranchConflicts = %d", rep.Counts.BranchConflicts)
	}
	if !strings.Contains(rep.Issues[0].Message, "несвязанные истории") {
		t.Fatalf("issue: %s", rep.Issues[0].Message)
	}
	// Обе стороны нетронуты, локальная ветка — от первого remote (alpha).
	if got := refOf(t, remoteA, "refs/heads/main"); got != string(aTip) {
		t.Fatalf("alpha/main = %s", got)
	}
	if got := refOf(t, remoteB, "refs/heads/main"); got != string(bTip) {
		t.Fatalf("beta/main = %s", got)
	}
	if got := refOf(t, local, "refs/heads/main"); got != string(aTip) {
		t.Fatalf("local/main = %s, ожидался корень alpha", got)
	}
	// Baseline не создаётся: подтверждения нет.
	if got := refOf(t, local, "refs/sync/baseline/alpha/heads/main"); got != "" {
		t.Fatalf("baseline alpha создан без подтверждения: %s", got)
	}
}

var _ = gitapi.Hash("")

// TestSmokeRunCyclicGraceful — циклический Run: интервал, отмена контекста
// (SIGINT/SIGTERM) между циклами останавливает утилиту без зависания,
// выполненные циклы сохраняют результат (§3.1, §3.4).
func TestSmokeRunCyclicGraceful(t *testing.T) {
	remoteA := gittest.NewRemote(t, "a")
	remoteB := gittest.NewRemote(t, "b")
	local := filepath.Join(t.TempDir(), "local.git")

	path := filepath.Join(t.TempDir(), "gitbulk.sync.yml")
	body := "local:\n  path: " + local + "\nremotes:\n  - name: alpha\n    url: " + remoteA +
		"\n  - name: beta\n    url: " + remoteB + "\nschedule: 20ms\n"
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}

	tip := gittest.Seed(t, remoteA, "main", "cyclic-base")

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-time.After(150 * time.Millisecond)
		cancel()
	}()

	done := make(chan struct{})
	code := exitSuccess
	go func() {
		defer close(done)
		code, _ = Run(ctx, path, Options{LogLevel: slog.LevelError})
	}()

	select {
	case <-done:
		// graceful: Run вернулся после отмены, без зависания.
	case <-time.After(10 * time.Second):
		t.Fatal("Run не остановился после отмены контекста (завис)")
	}
	// Код зависит от того, где застала отмена: между циклами — 0,
	// посреди цикла — 1 (цикл прерван → PARTIAL_SUCCESS, §3.4). Оба
	// результата — корректный graceful-stop.
	if code != exitSuccess && code != exitPartial {
		t.Fatalf("код = %d, ожидался 0 или 1", code)
	}
	// Синхронизация реально выполнялась: коммит добрался до beta.
	if got := refOf(t, remoteB, "refs/heads/main"); got != string(tip) {
		t.Fatalf("beta/main = %s, ожидался %s", got, tip)
	}
}
