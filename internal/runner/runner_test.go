package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
	"github.com/RnD-Soft/gitbulk/internal/syncengine"
)

// isolate — чистое окружение git (как в тестах gitapi): runGit наследует
// os.Environ() процесса, глобальный gitconfig машины не должен влиять.
// t.Setenv запрещает t.Parallel — тесты пакета последовательны.
func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

// stubEngine — движок-заглушка: запоминает вход и пишет строку в лог цели.
func stubEngine(got *[]*syncengine.Config) Engine {
	return func(_ context.Context, cfg *syncengine.Config, log *slog.Logger) (*syncengine.Report, error) {
		*got = append(*got, cfg)
		log.Info("заглушка движка", slog.String("phase", "sync"))
		return &syncengine.Report{Status: syncengine.StatusSuccess}, nil
	}
}

// writeConfig пишет конфигурацию во временный файл и возвращает путь.
func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gitbulk.yml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("запись конфига: %v", err)
	}
	return path
}

// runBuf — прогон с перехватом логов в буфер.
func runBuf(t *testing.T, o Options, engine Engine) (code int, logOut string, err error) {
	t.Helper()
	var buf bytes.Buffer
	code, err = run(context.Background(), o, engine, &buf)
	return code, buf.String(), err
}

// hasRefs проверяет набор ссылок через ls-remote.
func hasRefs(t *testing.T, remote string, refs ...string) {
	t.Helper()
	out := gittest.Run(t, "", nil, "ls-remote", remote)
	for _, ref := range refs {
		if !strings.Contains(out, ref) {
			t.Errorf("на %s нет %s (ls-remote: %s)", remote, ref, out)
		}
	}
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
		return ""
	}
	return strings.TrimSpace(string(out))
}

func TestSimpleTarget(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")
	gittest.Tag(t, origin, "v1", true)
	m1 := gittest.NewRemote(t, "m1")
	m2 := gittest.NewRemote(t, "m2")
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
    twoway: false
    mirrors:
      - %q
      - %q
`, workdir, origin, m1, m2))

	code, logOut, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil)
	if code != 0 || err != nil {
		t.Fatalf("Run: code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	hasRefs(t, m1, "refs/heads/main", "refs/tags/v1")
	hasRefs(t, m2, "refs/heads/main", "refs/tags/v1")

	// Каталог цели в workdir — каноническое имя из адреса git.
	cloneDir := filepath.Join(workdir, config.CanonicalName(origin))
	if got := refOf(t, cloneDir, "refs/heads/main"); got == "" {
		t.Fatalf("клон не создан в %s", cloneDir)
	}

	// Второй прогон: каталог существует → новые коммиты идут через fetch.
	tip2 := gittest.Seed(t, origin, "main", "c2")
	_, logOut, _ = runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil)
	if out := gittest.Run(t, "", nil, "ls-remote", m1); !strings.Contains(out, string(tip2)) {
		t.Errorf("новый коммит не доставлен в m1:\n%s", out)
	}
	if !strings.Contains(logOut, "phase=fetch") {
		t.Errorf("повторный прогон должен обновлять клоны через fetch:\n%s", logOut)
	}
}

// TestTwoWayTargetRealEngine — twoway-цель настоящим движком: git и mirrors
// равноправны, интеграционный репозиторий — в workdir/<каноническое имя>,
// имена remote — канонические формы адресов.
func TestTwoWayTargetRealEngine(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up:origin")
	tip := gittest.Seed(t, origin, "main", "c1")
	mirror := gittest.NewRemote(t, "m")
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
    mirrors:
      - %q
`, workdir, origin, mirror))

	code, logOut, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil)
	if code != 0 || err != nil {
		t.Fatalf("Run: code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if got := refOf(t, mirror, "refs/heads/main"); got != string(tip) {
		t.Fatalf("m/main = %s, ожидался %s", got, tip)
	}
	// twoway по умолчанию (не задан) — движок, а не простой push
	if !strings.Contains(logOut, "итог цикла: SUCCESS") {
		t.Errorf("ожидался цикл движка:\n%s", logOut)
	}
	local := filepath.Join(workdir, config.CanonicalName(origin))
	for _, url := range []string{origin, mirror} {
		remote := config.CanonicalName(url)
		if got := refOf(t, local, "refs/sync/baseline/"+remote+"/heads/main"); got != string(tip) {
			t.Errorf("baseline %s = %q, ожидался %s", remote, got, tip)
		}
	}
}

// TestTwoWayRouting — что именно получает движок: путь, remote, таймаут, dry run.
func TestTwoWayRouting(t *testing.T) {
	isolate(t)
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf(`
workdir: %q
timeout: 3m
repositories:
  - git: "git@br.rnds.pro:ruby/lusnoc.git"
    mirrors:
      - "https://gitverse.ru/rndsoft/lusnoc"
      - "git@gitflic.ru:RND-SOFT/lusnoc.git"
    twoway: true
`, workdir))

	var got []*syncengine.Config
	o := Options{Config: path, LogLevel: slog.LevelInfo, DryRun: true}
	code, logOut, err := runBuf(t, o, stubEngine(&got))
	if code != 0 || err != nil {
		t.Fatalf("Run: code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if len(got) != 1 {
		t.Fatalf("движок вызван %d раз, ожидался 1", len(got))
	}
	// Каталог интеграционного репозитория — пример из требований.
	wantPath := filepath.Join(workdir, "br_rnds_pro_ruby_lusnoc")
	if got[0].Path != wantPath {
		t.Errorf("Path = %q, ожидался %q", got[0].Path, wantPath)
	}
	want := []syncengine.Remote{
		{Name: "br_rnds_pro_ruby_lusnoc", URL: "git@br.rnds.pro:ruby/lusnoc.git"},
		{Name: "gitverse_ru_rndsoft_lusnoc", URL: "https://gitverse.ru/rndsoft/lusnoc"},
		{Name: "gitflic_ru_rnd_soft_lusnoc", URL: "git@gitflic.ru:RND-SOFT/lusnoc.git"},
	}
	if fmt.Sprint(got[0].Remotes) != fmt.Sprint(want) {
		t.Errorf("Remotes = %+v, ожидались %+v", got[0].Remotes, want)
	}
	if got[0].Timeout != 3*time.Minute {
		t.Errorf("Timeout = %v, ожидался 3m", got[0].Timeout)
	}
	if !got[0].DryRun {
		t.Errorf("DryRun не передан движку")
	}
}

// TestTwoWayInheritance — twoway цели: собственный сильнее конфигурации,
// по умолчанию (нигде не задан) — true. Источник — локальный bare-репозиторий:
// он годится и для простого режима (клонирование), и для движка.
func TestTwoWayInheritance(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")

	cases := []struct {
		name     string
		top      string
		own      string
		wantTwo  bool
		wantMode string
	}{
		{name: "везде не задан → true", top: "", own: "", wantTwo: true, wantMode: "двусторонний"},
		{name: "конфигурация false, цель не задан", top: "twoway: false\n", own: "", wantTwo: false, wantMode: "односторонний"},
		{name: "конфигурация false, цель true", top: "twoway: false\n", own: "    twoway: true\n", wantTwo: true, wantMode: "двусторонний"},
		{name: "конфигурация true, цель false", top: "twoway: true\n", own: "    twoway: false\n", wantTwo: false, wantMode: "односторонний"},
		{name: "конфигурация true, цель не задан", top: "twoway: true\n", own: "", wantTwo: true, wantMode: "двусторонний"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			workdir := filepath.Join(t.TempDir(), "wd")
			path := writeConfig(t, fmt.Sprintf("workdir: %q\n%srepositories:\n  - git: %q\n%s", workdir, tc.top, origin, tc.own))
			code, logOut, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil)
			if code != 0 || err != nil {
				t.Fatalf("Run: code=%d err=%v\nлог:\n%s", code, err, logOut)
			}
			if !strings.Contains(logOut, "режим="+tc.wantMode) {
				t.Errorf("в логе нет режима %s:\n%s", tc.wantMode, logOut)
			}
			// Интеграционный репозиторий создан в обоих режимах; baseline-refs
			// ведёт только движок (двусторонний режим).
			dir := filepath.Join(workdir, config.CanonicalName(origin))
			if got := refOf(t, dir, "refs/heads/main"); got == "" {
				t.Errorf("репозиторий цели не создан (режим %s)", tc.wantMode)
			}
			baseline := refOf(t, dir, "refs/sync/baseline/"+config.CanonicalName(origin)+"/heads/main")
			if twoWay := baseline != ""; twoWay != tc.wantTwo {
				t.Errorf("baseline есть: %v, twoway ожидался %v\nлог:\n%s", twoWay, tc.wantTwo, logOut)
			}
		})
	}
}

// TestTargetIsolation — ошибка одной цели не останавливает остальные.
func TestTargetIsolation(t *testing.T) {
	isolate(t)
	missing := filepath.Join(t.TempDir(), "missing", "bad.git")
	origin := gittest.NewRemote(t, "up:good")
	gittest.Seed(t, origin, "main", "c1")
	m := gittest.NewRemote(t, "m")
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
  - git: %q
    twoway: false
    mirrors:
      - %q
`, workdir, missing, origin, m))

	code, logOut, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil)
	if code != 1 || err == nil {
		t.Fatalf("ожидался код 1 с ошибкой, получены %d/%v\nлог:\n%s", code, err, logOut)
	}
	hasRefs(t, m, "refs/heads/main")
	if !strings.Contains(logOut, "Итог: целей 2, успешно 1, с ошибками 1") {
		t.Errorf("сводка не соответствует пройденному:\n%s", logOut)
	}
	if !strings.Contains(logOut, "Цель завершена с ошибкой") {
		t.Errorf("ожидалась строка ошибки цели:\n%s", logOut)
	}
}

// TestMirrorIsolation — отказ одного зеркала не рушит цель и остальные зеркала.
func TestMirrorIsolation(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")
	gittest.Tag(t, origin, "v1", true)
	bad := gittest.NewRemote(t, "bad")
	gittest.RejectPushHook(t, bad)
	g1 := gittest.NewRemote(t, "g1")
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
    twoway: false
    mirrors:
      - %q
      - %q
`, workdir, origin, bad, g1))

	code, logOut, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil)
	if code != 1 || err == nil {
		t.Fatalf("ожидался код 1 с ошибкой, получены %d/%v\nлог:\n%s", code, err, logOut)
	}
	hasRefs(t, g1, "refs/heads/main", "refs/tags/v1")
	if !strings.Contains(logOut, "hook declined") {
		t.Errorf("лог должен содержать причину отказа:\n%s", logOut)
	}
}

func TestDryRunSimple(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")
	m := gittest.NewRemote(t, "m")
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
    twoway: false
    mirrors:
      - %q
`, workdir, origin, m))

	code, logOut, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo, DryRun: true}, nil)
	if code != 0 || err != nil {
		t.Fatalf("Run (dryrun): code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	// push не выполнялся: зеркало пустое; клон создан
	if out := gittest.Run(t, "", nil, "ls-remote", m); strings.Contains(out, "refs/") {
		t.Errorf("dry run отправил ссылки в зеркало:\n%s", out)
	}
	cloneDir := filepath.Join(workdir, config.CanonicalName(origin))
	if got := refOf(t, cloneDir, "refs/heads/main"); got == "" {
		t.Fatalf("dry run должен клонировать (чтение): %s", cloneDir)
	}
	if !strings.Contains(logOut, "DRYRUN: git push --all") || !strings.Contains(logOut, "DRYRUN: git push --tags") {
		t.Errorf("в логе нет DRYRUN-строк push:\n%s", logOut)
	}
}

// TestDryRunTwoWayRealEngine — dry run twoway-цели настоящим движком:
// ничего не уходит в remote, следующий обычный запуск завершает работу.
func TestDryRunTwoWayRealEngine(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up:origin")
	tip := gittest.Seed(t, origin, "main", "c1")
	mirror := gittest.NewRemote(t, "m")
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
    mirrors:
      - %q
`, workdir, origin, mirror))

	o := Options{Config: path, LogLevel: slog.LevelInfo, DryRun: true}
	code, logOut, err := runBuf(t, o, nil)
	if code != 0 || err != nil {
		t.Fatalf("dry run: code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if !strings.Contains(logOut, "DRYRUN: git push") || !strings.Contains(logOut, "dry run: отправка") {
		t.Errorf("в логе нет признаков dry run:\n%s", logOut)
	}
	if got := refOf(t, mirror, "refs/heads/main"); got != "" {
		t.Fatalf("dry run отправил ветку в зеркало: %s", got)
	}
	local := filepath.Join(workdir, config.CanonicalName(origin))
	if got := refOf(t, local, "refs/sync/baseline/"+config.CanonicalName(origin)+"/heads/main"); got != "" {
		t.Fatalf("dry run обновил baseline: %s", got)
	}

	o.DryRun = false
	code, logOut, err = runBuf(t, o, nil)
	if code != 0 || err != nil {
		t.Fatalf("запуск после dry run: code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if got := refOf(t, mirror, "refs/heads/main"); got != string(tip) {
		t.Fatalf("m/main = %s, ожидался %s", got, tip)
	}
}

// TestLogsHighlightTarget — текущая цель выделена в каждой строке лога.
func TestLogsHighlightTarget(t *testing.T) {
	isolate(t)
	path := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: "git@br.rnds.pro:ruby/lusnoc.git"
  - git: "https://gitverse.ru/rndsoft/other"
`, filepath.Join(t.TempDir(), "wd")))

	var got []*syncengine.Config
	_, logOut, _ := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, stubEngine(&got))
	lines := strings.Split(strings.TrimSpace(logOut), "\n")
	var targetLines int
	for _, line := range lines {
		if strings.Contains(line, "Цель ") || strings.Contains(line, "заглушка движка") {
			targetLines++
			if !strings.Contains(line, "[цель=") {
				t.Errorf("строка цели без выделения: %q", line)
			}
		}
	}
	if targetLines != 4 { // 2 заголовка + 2 строки движка
		t.Errorf("строк целей %d, ожидалось 4:\n%s", targetLines, logOut)
	}
	for _, want := range []string{
		"Цель 1/2: git@br.rnds.pro:ruby/lusnoc.git",
		"[цель=br_rnds_pro_ruby_lusnoc",
		"Цель 2/2: https://gitverse.ru/rndsoft/other",
		"[цель=gitverse_ru_rndsoft_other",
	} {
		if !strings.Contains(logOut, want) {
			t.Errorf("в логе нет %q:\n%s", want, logOut)
		}
	}
}

func TestNoRepositories(t *testing.T) {
	isolate(t)
	path := writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories: []\n", filepath.Join(t.TempDir(), "wd")))
	code, logOut, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil)
	if code != 0 || err != nil {
		t.Fatalf("Run (пустой список): code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if !strings.Contains(logOut, "Итог: целей 0, успешно 0, с ошибками 0") {
		t.Errorf("сводка не соответствует пройденному:\n%s", logOut)
	}
}

// TestDefaultWorkdir — workdir не задан → «repos» относительно каталога запуска.
func TestDefaultWorkdir(t *testing.T) {
	isolate(t)
	t.Chdir(t.TempDir())
	path := writeConfig(t, "repositories:\n  - git: \"git@br.rnds.pro:o/r.git\"\n")
	var got []*syncengine.Config
	_, _, _ = runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, stubEngine(&got))
	want := filepath.Join(mustWd(t), "repos", "br_rnds_pro_o_r")
	if len(got) != 1 || got[0].Path != want {
		t.Fatalf("Path = %v, ожидался %s", paths(got), want)
	}
}

// paths — пути из захваченных конфигов (для сообщений об ошибке).
func paths(cfgs []*syncengine.Config) []string {
	out := make([]string, len(cfgs))
	for i, c := range cfgs {
		out[i] = c.Path
	}
	return out
}

func mustWd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}

// TestInlineJSONConfig — конфигурация прямо в Options.Config
// (ENV GITBULK_CONFIG), а не в файле.
func TestInlineJSONConfig(t *testing.T) {
	isolate(t)
	workdir := filepath.Join(t.TempDir(), "wd")
	var got []*syncengine.Config
	o := Options{
		Config:   fmt.Sprintf(`{"workdir": %q, "twoway": false, "repositories": [{"git": "git@br.rnds.pro:o/r.git", "twoway": true}]}`, workdir),
		LogLevel: slog.LevelInfo,
	}
	code, logOut, err := runBuf(t, o, stubEngine(&got))
	if code != 0 || err != nil {
		t.Fatalf("Run (JSON): code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if len(got) != 1 {
		t.Fatalf("движок вызван %d раз, ожидался 1 (twoway цели сильнее конфигурации)", len(got))
	}
	if got[0].Path != filepath.Join(workdir, "br_rnds_pro_o_r") {
		t.Errorf("Path = %q", got[0].Path)
	}
}

// TestLogLevelFromConfig — log_level конфигурации применяется, если уровень
// не задан явно (--debug / ENV LOG_LEVEL); явный уровень сильнее.
func TestLogLevelFromConfig(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf("workdir: %q\nlog_level: debug\nrepositories:\n  - git: %q\n    twoway: false\n", workdir, origin))

	// неявный уровень → debug из конфигурации: видны отладочные строки git
	_, logOut, _ := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil)
	if !strings.Contains(logOut, "DEBUG") {
		t.Errorf("log_level: debug из конфигурации не применён:\n%s", logOut)
	}

	// явный уровень → конфигурация игнорируется
	_, logOut, _ = runBuf(t, Options{Config: path, LogLevel: slog.LevelWarn, LogLevelExplicit: true}, nil)
	if strings.Contains(logOut, " INFO ") || strings.Contains(logOut, "DEBUG") {
		t.Errorf("явный уровень должен перекрывать log_level конфигурации:\n%s", logOut)
	}
}

func TestConfigErrors(t *testing.T) {
	isolate(t)
	o := Options{LogLevel: slog.LevelInfo}

	// несуществующий файл
	o.Config = filepath.Join(t.TempDir(), "no.yml")
	if code, _, err := runBuf(t, o, nil); code != 2 || err == nil {
		t.Fatalf("ожидался код 2 с ошибкой, получены %d/%v", code, err)
	}

	// пустой источник
	o.Config = "  "
	if code, _, err := runBuf(t, o, nil); code != 2 || err == nil {
		t.Fatalf("ожидался код 2 без источника, получены %d/%v", code, err)
	}

	// невалидная конфигурация (пустой git)
	o.Config = writeConfig(t, "repositories:\n  - git: ''\n")
	code, logOut, err := runBuf(t, o, nil)
	if code != 2 || err == nil {
		t.Fatalf("ожидался код 2 с ошибкой, получены %d/%v", code, err)
	}
	if !strings.Contains(logOut, "Ошибка конфигурации") || !strings.Contains(logOut, "repositories[0].git") {
		t.Errorf("лог должен фиксировать ошибку конфигурации с местом:\n%s", logOut)
	}

	// битый YAML-тип в поле git
	o.Config = writeConfig(t, "repositories:\n  - git: [1, 2]\n")
	if code, _, err := runBuf(t, o, nil); code != 2 || err == nil {
		t.Fatalf("ожидался код 2 с ошибкой разбора, получены %d/%v", code, err)
	}

	// одна цель не создаётся в чужом каталоге: workdir — файл
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	o.Config = writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: g\n", file))
	if code, _, err := runBuf(t, o, nil); code != 2 || err == nil {
		t.Fatalf("ожидался код 2 (workdir не создаётся), получены %d/%v", code, err)
	}
}

func TestEngineFailures(t *testing.T) {
	isolate(t)
	path := writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: \"git@br.rnds.pro:o/r.git\"\n", filepath.Join(t.TempDir(), "wd")))
	o := Options{Config: path, LogLevel: slog.LevelInfo}

	// критическая ошибка движка → ошибка цели → код 1
	critical := func(context.Context, *syncengine.Config, *slog.Logger) (*syncengine.Report, error) {
		return nil, errors.New("повреждён репозиторий")
	}
	code, logOut, err := runBuf(t, o, critical)
	if code != 1 || err == nil {
		t.Fatalf("ожидался код 1 с ошибкой, получены %d/%v", code, err)
	}
	if !strings.Contains(logOut, "повреждён репозиторий") {
		t.Errorf("лог должен содержать ошибку движка:\n%s", logOut)
	}

	// PARTIAL_SUCCESS цикла — не ошибка утилиты, но цель не завершена → код 1
	partial := func(context.Context, *syncengine.Config, *slog.Logger) (*syncengine.Report, error) {
		return &syncengine.Report{Status: syncengine.StatusPartial}, nil
	}
	code, logOut, err = runBuf(t, o, partial)
	if code != 1 || err == nil {
		t.Fatalf("ожидался код 1, получены %d/%v", code, err)
	}
	if !strings.Contains(logOut, "статус PARTIAL_SUCCESS") {
		t.Errorf("лог должен называть статус цикла:\n%s", logOut)
	}
}

// TestCancelledContext — отмена до начала работы: цели не обрабатываются,
// каждая честно попадает в ошибки итога.
func TestCancelledContext(t *testing.T) {
	isolate(t)
	path := writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: \"git@br.rnds.pro:a.git\"\n  - git: \"git@br.rnds.pro:b.git\"\n",
		filepath.Join(t.TempDir(), "wd")))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	var buf bytes.Buffer
	called := false
	engine := func(context.Context, *syncengine.Config, *slog.Logger) (*syncengine.Report, error) {
		called = true
		return &syncengine.Report{Status: syncengine.StatusSuccess}, nil
	}
	code, err := run(ctx, Options{Config: path, LogLevel: slog.LevelInfo}, engine, &buf)
	if code != 1 || err == nil {
		t.Fatalf("код/ошибка = %d/%v, ожидался 1 с ошибкой итога", code, err)
	}
	if called {
		t.Error("движок не должен вызываться после отмены контекста")
	}
	if !strings.Contains(buf.String(), "цель не обработана: context canceled") {
		t.Errorf("причина отказа цели должна быть видна в логе:\n%s", buf.String())
	}
	if !strings.Contains(buf.String(), "Итог: целей 2, успешно 0, с ошибками 2") {
		t.Errorf("сводка:\n%s", buf.String())
	}
}

// TestGitUnavailable — негодный git (нет в PATH) — ошибка окружения,
// код 2, цели не обрабатываются.
func TestGitUnavailable(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	path := writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: \"git@br.rnds.pro:o/r.git\"\n", filepath.Join(t.TempDir(), "wd")))
	called := false
	engine := func(context.Context, *syncengine.Config, *slog.Logger) (*syncengine.Report, error) {
		called = true
		return &syncengine.Report{Status: syncengine.StatusSuccess}, nil
	}
	code, logOut, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, engine)
	if code != 2 || err == nil {
		t.Fatalf("ожидался код 2, получены %d/%v", code, err)
	}
	if called {
		t.Error("цели не должны обрабатываться без git")
	}
	if !strings.Contains(logOut, "Ошибка окружения") {
		t.Errorf("лог должен фиксировать ошибку окружения:\n%s", logOut)
	}
}
