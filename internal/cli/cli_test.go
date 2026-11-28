package cli

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/runner"
	"github.com/RnD-Soft/gitbulk/internal/version"
)

// captureOutput подменяет точки вывода CLI на буферы.
func captureOutput(t *testing.T) (stdout, stderr *bytes.Buffer) {
	t.Helper()
	var out, errBuf bytes.Buffer
	Stdout, Stderr = &out, &errBuf
	t.Cleanup(func() {
		Stdout, Stderr = os.Stdout, os.Stderr
	})
	return &out, &errBuf
}

// captureRun — Deps с перехватом Options; возвращает указатель на них
// и признак вызова.
type captured struct {
	got    runner.Options
	called bool
	code   int
	err    error
}

func (c *captured) deps() Deps {
	return Deps{Run: func(_ context.Context, o runner.Options) (int, error) {
		c.got, c.called = o, true
		return c.code, c.err
	}}
}

func TestDefaults(t *testing.T) {
	captureOutput(t)
	var c captured
	if code := Execute(nil, c.deps()); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
	}
	if !c.called {
		t.Fatal("Run не вызван")
	}
	if c.got.Config != "./gitbulk.yml" {
		t.Errorf("Config = %q, ожидался дефолт %q", c.got.Config, "./gitbulk.yml")
	}
	if c.got.DryRun {
		t.Errorf("DryRun должен быть false по умолчанию: %+v", c.got)
	}
	if c.got.LogLevel != slog.LevelInfo || c.got.LogLevelExplicit {
		t.Errorf("LogLevel должен быть info и не явным (берётся из конфигурации): %+v", c.got)
	}
	if c.got.NoColor {
		t.Errorf("NoColor должен быть false по умолчанию: %+v", c.got)
	}
}

// TestEnvAndFlagPrecedence — явный флаг сильнее ENV; незаданный флаг
// берёт ENV.
func TestEnvAndFlagPrecedence(t *testing.T) {
	captureOutput(t)
	t.Setenv("GITBULK_CONFIG", "/from-env.yml")
	t.Setenv("GITBULK_DRYRUN", "yes")

	var c captured
	if code := Execute([]string{"--config", "/from-flag.yml"}, c.deps()); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
	}
	if c.got.Config != "/from-flag.yml" {
		t.Errorf("Config = %q, ожидался /from-flag.yml (флаг > ENV)", c.got.Config)
	}
	if !c.got.DryRun {
		t.Errorf("DryRun = false, ожидался true из ENV GITBULK_DRYRUN=yes")
	}

	c = captured{}
	if code := Execute(nil, c.deps()); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	if c.got.Config != "/from-env.yml" {
		t.Errorf("Config = %q, ожидался /from-env.yml из ENV", c.got.Config)
	}
}

// TestNoColorFlag — флаг --no-color пробрасывается в runner.Options.
func TestNoColorFlag(t *testing.T) {
	captureOutput(t)
	var c captured
	if code := Execute([]string{"--no-color"}, c.deps()); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
	}
	if !c.got.NoColor {
		t.Errorf("NoColor = false, ожидался true для --no-color")
	}
}

// TestEnvInlineJSON — GITBULK_CONFIG может содержать саму конфигурацию
// (JSON), а не путь: CLI передаёт её как есть.
func TestEnvInlineJSON(t *testing.T) {
	captureOutput(t)
	json := "\n  {\"repositories\": [{\"git\": \"git@br.rnds.pro:ruby/lusnoc.git\",\n   \"mirrors\": [\"git@gitflic.ru:rndsoft/lusnoc.git\"]}]}\n"
	t.Setenv("GITBULK_CONFIG", json)

	var c captured
	if code := Execute(nil, c.deps()); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
	}
	if c.got.Config != strings.TrimSpace(json) {
		t.Errorf("Config = %q, ожидался JSON из ENV (без крайних пробелов)", c.got.Config)
	}
}

func TestFlags(t *testing.T) {
	captureOutput(t)
	var c captured
	if code := Execute([]string{"--dryrun", "--debug", "--config", "/m.yml"}, c.deps()); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
	}
	if !c.got.DryRun || c.got.LogLevel != slog.LevelDebug || !c.got.LogLevelExplicit || c.got.Config != "/m.yml" {
		t.Errorf("Options = %+v", c.got)
	}
}

func TestLogLevelPrecedence(t *testing.T) {
	cases := []struct {
		name       string
		args       []string
		env        string
		want       slog.Level
		wantExplic bool
	}{
		{name: "не задан — из конфигурации", env: "", want: slog.LevelInfo, wantExplic: false},
		{name: "ENV debug", env: "debug", want: slog.LevelDebug, wantExplic: true},
		{name: "ENV WARN", env: "WARN", want: slog.LevelWarn, wantExplic: true},
		{name: "ENV error", env: "error", want: slog.LevelError, wantExplic: true},
		{name: "флаг --debug", args: []string{"--debug"}, env: "warn", want: slog.LevelDebug, wantExplic: true},
		{name: "--debug=false уступает ENV", args: []string{"--debug=false"}, env: "warn", want: slog.LevelWarn, wantExplic: true},
		{name: "пустой ENV — не задан", env: "   ", want: slog.LevelInfo, wantExplic: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captureOutput(t)
			t.Setenv("LOG_LEVEL", tc.env)
			var c captured
			if code := Execute(tc.args, c.deps()); code != 0 {
				t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
			}
			if c.got.LogLevel != tc.want || c.got.LogLevelExplicit != tc.wantExplic {
				t.Errorf("LogLevel = %v/%v, ожидался %v/%v", c.got.LogLevel, c.got.LogLevelExplicit, tc.want, tc.wantExplic)
			}
		})
	}

	t.Run("мусорный LOG_LEVEL — код 2", func(t *testing.T) {
		captureOutput(t)
		t.Setenv("LOG_LEVEL", "verbose")
		var c captured
		if code := Execute(nil, c.deps()); code != 2 {
			t.Fatalf("код возврата = %d, ожидался 2", code)
		}
		if c.called {
			t.Error("Run не должен вызываться")
		}
	})
}

// TestRemovedCommandsAndFlags — команды mirror/sync, флаг --twoway и ENV
// GITBULK_TWOWAY удалены: режим задаётся только конфигурацией.
func TestRemovedCommandsAndFlags(t *testing.T) {
	captureOutput(t)
	var c captured
	for _, args := range [][]string{{"mirror"}, {"sync"}, {"--twoway"}, {"sync", "--config", "x"}} {
		c = captured{}
		if code := Execute(args, c.deps()); code != 2 {
			t.Errorf("%v: код = %d, ожидался 2", args, code)
		}
		if c.called {
			t.Errorf("%v: Run не должен вызываться", args)
		}
	}

	// ENV GITBULK_TWOWAY больше ни на что не влияет
	t.Setenv("GITBULK_TWOWAY", "true")
	c = captured{}
	if code := Execute(nil, c.deps()); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
	}
	if !c.called {
		t.Fatal("Run должен вызываться: GITBULK_TWOWAY — просто посторонняя переменная")
	}
}

func TestUnknownCommandAndFlag(t *testing.T) {
	_, stderr := captureOutput(t)
	var c captured
	if code := Execute([]string{"несуществующая"}, c.deps()); code != 2 {
		t.Errorf("неизвестная команда: код = %d, ожидался 2", code)
	}
	if code := Execute([]string{"--bogus"}, c.deps()); code != 2 {
		t.Errorf("неизвестный флаг: код = %d, ожидался 2", code)
	}
	if c.called {
		t.Error("Run не должен вызываться при ошибке разбора")
	}
	out := stderr.String()
	if !strings.Contains(out, "gitbulk help") {
		t.Errorf("stderr должен содержать подсказку «gitbulk help»: %q", out)
	}
}

func TestHelpOutput(t *testing.T) {
	stdout, _ := captureOutput(t)
	if code := Execute([]string{"help"}, Deps{}); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	help := stdout.String()
	for _, want := range []string{"version", "GITBULK_CONFIG", "GITBULK_DRYRUN", "LOG_LEVEL", "GITBULK_REPOS",
		"--config", "--dryrun", "--version", "ПРИМЕРЫ", "ПЕРЕМЕННЫЕ ОКРУЖЕНИЯ", "gitbulk.yml", "ошибка использования"} {
		if !strings.Contains(help, want) {
			t.Errorf("справка не содержит %q:\n%s", want, help)
		}
	}
	lower := strings.ToLower(help)
	for _, unwanted := range []string{"gitbulk_twoway", "gitbulk_sync_config", "--twoway", "gitbulk.sync.yml",
		"legacy", "зеркалирован"} {
		if strings.Contains(lower, unwanted) {
			t.Errorf("справка не должна содержать %q:\n%s", unwanted, help)
		}
	}
	// подкоманды mirror/sync больше не перечисляются
	if strings.Contains(help, "\n  mirror ") || strings.Contains(help, "\n  sync ") {
		t.Errorf("справка перечисляет удалённые команды:\n%s", help)
	}

	stdout, _ = captureOutput(t)
	if code := Execute([]string{"--help"}, Deps{}); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	if !strings.Contains(stdout.String(), "GITBULK_CONFIG") {
		t.Errorf("--help должен печатать ту же справку:\n%s", stdout.String())
	}
}

// TestVersionOutput — команда version печатает ровно одну строку версии
// по формату гайда VERSIONING §7; в тестовой сборке метаданные — дефолтные
// (unknown: ldflags внедряются только в Makefile/Taskfile/CI).
func TestVersionOutput(t *testing.T) {
	stdout, _ := captureOutput(t)
	code := Execute([]string{"version"}, Deps{})
	if code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	out := stdout.String()
	want := fmt.Sprintf("gitbulk version %s (commit %s, built %s)\n",
		version.GetVersion(), version.GetGitCommit(), version.GetBuildTime())
	if out != want {
		t.Errorf("version напечатала %q, ожидалось %q", out, want)
	}
}

// TestVersionFlag — флаг --version печатает ту же строку версии, что и
// подкоманда version (формат гайда VERSIONING §7), завершает запуск с кодом 0
// и не запускает обход целей: работает даже с не настроенной зависимостью Run.
func TestVersionFlag(t *testing.T) {
	stdout, _ := captureOutput(t)
	if code := Execute([]string{"--version"}, Deps{}); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0 (stderr: %s)", code, Stderr)
	}
	if got, want := stdout.String(), VersionLine()+"\n"; got != want {
		t.Errorf("--version напечатал %q, ожидалось %q", got, want)
	}

	captureOutput(t)
	var c captured
	if code := Execute([]string{"--version"}, c.deps()); code != 0 {
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	if c.called {
		t.Error("Run не должен вызываться: --version завершает запуск до обхода целей")
	}
}

// TestShortCommit — коммит длиннее 7 символов усекается; короткие значения
// (включая unknown и пустую строку) возвращаются как есть.
func TestShortCommit(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"abc1234", "abc1234"},
		{"unknown", "unknown"},
		{"abcdef1234567890", "abcdef1"},
	}
	for _, tc := range cases {
		if got := shortCommit(tc.in); got != tc.want {
			t.Errorf("shortCommit(%q) = %q, ожидалось %q", tc.in, got, tc.want)
		}
	}
}

// TestBuildTimeMSK — время сборки конвертируется в MSK (fixed UTC+3,
// независимо от локали); неинтерпретируемое значение — как есть, без зоны.
func TestBuildTimeMSK(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "UTC", in: "2026-10-06T14:58:00Z", want: "2026-10-06T17:58 MSK"},
		{name: "смещение +02:00", in: "2026-10-06T15:58:00+02:00", want: "2026-10-06T16:58 MSK"},
		{name: "unknown", in: "unknown", want: "unknown"},
		{name: "пустое", in: "", want: ""},
		{name: "мусор", in: "вчера", want: "вчера"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildTimeMSK(tc.in); got != tc.want {
				t.Errorf("buildTimeMSK(%q) = %q, ожидалось %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestVersionLineWithMetadata — VersionLine подставляет укороченный коммит
// и время сборки, конвертированное в MSK (переменные пакета version
// восстанавливаются после теста).
func TestVersionLineWithMetadata(t *testing.T) {
	origCommit, origTime := version.GitCommit, version.BuildTime
	t.Cleanup(func() { version.GitCommit, version.BuildTime = origCommit, origTime })
	version.GitCommit = "abcdef1234567890"
	version.BuildTime = "2026-10-06T14:58:00Z"

	want := fmt.Sprintf("gitbulk version %s (commit abcdef1, built 2026-10-06T17:58 MSK)", version.GetVersion())
	if got := VersionLine(); got != want {
		t.Errorf("VersionLine() = %q, ожидалось %q", got, want)
	}
}

func TestDepsExitCodes(t *testing.T) {
	cases := []struct {
		name string
		code int
		err  error
		want int
	}{
		{"успех", 0, nil, 0},
		{"ошибка с кодом", 2, errFake("конфигурация не читается"), 2},
		{"ошибка без кода — 1", 0, errFake("сбой"), 1},
		{"код без ошибки", 1, nil, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captureOutput(t)
			c := captured{code: tc.code, err: tc.err}
			if got := Execute(nil, c.deps()); got != tc.want {
				t.Errorf("код возврата = %d, ожидался %d", got, tc.want)
			}
		})
	}
}

func TestBadEnvBool(t *testing.T) {
	captureOutput(t)
	t.Setenv("GITBULK_DRYRUN", "наверное")
	var c captured
	if code := Execute(nil, c.deps()); code != 2 {
		t.Fatalf("код возврата = %d, ожидался 2", code)
	}
	if c.called {
		t.Error("Run не должен вызываться при мусорном ENV")
	}
}

func TestRunNotWired(t *testing.T) {
	captureOutput(t)
	if code := Execute(nil, Deps{}); code != 2 {
		t.Fatalf("код возврата = %d, ожидался 2", code)
	}
}

func TestHelpUnknownTopic(t *testing.T) {
	stdout, _ := captureOutput(t)
	code := Execute([]string{"help", "нет-такой-команды"}, Deps{})
	if code != 0 {
		// поведение cobra: вывод подсказки, код 0
		t.Fatalf("код возврата = %d, ожидался 0", code)
	}
	if !strings.Contains(stdout.String(), "Неизвестная тема справки") {
		t.Errorf("ожидалось сообщение о неизвестной теме: %q", stdout.String())
	}
}

type errFake string

func (e errFake) Error() string { return string(e) }
