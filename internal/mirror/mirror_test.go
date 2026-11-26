package mirror

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/cli"
	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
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

// opts — типовые опции CLI для тестов.
func opts(cfgPath string) cli.MirrorOptions {
	return cli.MirrorOptions{ConfigPath: cfgPath, LogLevel: slog.LevelInfo}
}

// writeConfig пишет legacy-конфиг во временный файл и возвращает путь.
func writeConfig(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gitbulk.yml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("запись конфига: %v", err)
	}
	return path
}

// runBuf — прогон с перехватом логов в буфер.
func runBuf(t *testing.T, cfgPath string, o cli.MirrorOptions, sync SyncRunner) (int, error, string) {
	t.Helper()
	var buf bytes.Buffer
	code, err := run(context.Background(), cfgPath, o, sync, &buf)
	return code, err, buf.String()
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

// hasNoRefs проверяет, что ссылок (кроме HEAD) на remote нет.
func hasNoRefs(t *testing.T, remote string) {
	t.Helper()
	out := gittest.Run(t, "", nil, "ls-remote", remote)
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		if strings.Contains(line, "refs/") {
			t.Errorf("на %s неожиданно есть ссылки: %s", remote, line)
		}
	}
}

// remotePair — типовой сценарий: bare-источник с веткой main и тегом v1.
func remotePair(t *testing.T, name string) (origin, mirror string) {
	t.Helper()
	origin = gittest.NewRemote(t, name)
	gittest.Seed(t, origin, "main", "c1")
	gittest.Tag(t, origin, "v1", true)
	return origin, gittest.NewRemote(t, name+"-mirror")
}

// TestRunSimpleDeliversBranchesAndTags — базовый сценарий simple-режима:
// ветки и теги доставляются во все зеркала, повторный прогон идёт через fetch.
func TestRunSimpleDeliversBranchesAndTags(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	// «up:origin» — имя с «:», основной путь разбора (scp-подобный синтаксис);
	// абсолютный путь с «:» git трактует как локальный.
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")
	gittest.Tag(t, origin, "v1", true)
	m1 := gittest.NewRemote(t, "m1")
	m2 := gittest.NewRemote(t, "m2")
	workdir := filepath.Join(tmp, "wd")
	cfgPath := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
    mirrors:
      - %q
      - %q
`, workdir, origin, m1, m2))

	code, err, logOut := runBuf(t, cfgPath, opts(cfgPath), nil)
	if code != 0 || err != nil {
		t.Fatalf("Run: code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	hasRefs(t, m1, "refs/heads/main", "refs/tags/v1")
	hasRefs(t, m2, "refs/heads/main", "refs/tags/v1")

	// mirror-клон в workdir по имени после «:»
	cloneDir := filepath.Join(workdir, "origin.git")
	gittest.Run(t, cloneDir, nil, "rev-parse", "--git-dir")

	// ruby-совместимость: GITBULK_REPOS указывает на workdir
	if got := os.Getenv("GITBULK_REPOS"); got != workdir {
		t.Errorf("GITBULK_REPOS = %q, ожидался %q", got, workdir)
	}

	// Второй прогон: каталог существует → новые коммиты идут через fetch.
	tip2 := gittest.Seed(t, origin, "main", "c2")
	code, err, logOut = runBuf(t, cfgPath, opts(cfgPath), nil)
	if code != 0 || err != nil {
		t.Fatalf("повторный Run: code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if out := gittest.Run(t, "", nil, "ls-remote", m1); !strings.Contains(out, string(tip2)) {
		t.Errorf("новый коммит не доставлен в m1:\n%s", out)
	}
	if !strings.Contains(logOut, "phase=fetch") {
		t.Errorf("повторный прогон должен обновлять клоны через fetch:\n%s", logOut)
	}
}

func TestRunEntryIsolation(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	// первая запись — несуществующий источник; вторая — рабочая
	bad := filepath.Join(tmp, "missing", "bad.git")
	origin := gittest.NewRemote(t, "up:good")
	gittest.Seed(t, origin, "main", "c1")
	m := gittest.NewRemote(t, "m")
	workdir := filepath.Join(tmp, "wd")
	cfgPath := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
  - git: %q
    mirrors:
      - %q
`, workdir, bad, origin, m))

	code, err, logOut := runBuf(t, cfgPath, opts(cfgPath), nil)
	if code != 1 {
		t.Fatalf("ожидался код 1, получен %d (err=%v)\nлог:\n%s", code, err, logOut)
	}
	if err == nil {
		t.Error("ожидалась ошибка итога")
	}
	// вторая запись обработана полностью, несмотря на провал первой
	hasRefs(t, m, "refs/heads/main")
	if !strings.Contains(logOut, "Итог: записей 2, успешно 1, с ошибками 1") {
		t.Errorf("сводка не соответствует пройденному:\n%s", logOut)
	}
}

func TestRunMirrorIsolation(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")
	gittest.Tag(t, origin, "v1", true)
	// первое зеркало отказывает в приёме (pre-receive), остальные живы
	bad := gittest.NewRemote(t, "bad")
	gittest.RejectPushHook(t, bad)
	g1 := gittest.NewRemote(t, "g1")
	g2 := gittest.NewRemote(t, "g2")
	workdir := filepath.Join(tmp, "wd")
	cfgPath := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
    mirrors:
      - %q
      - %q
      - %q
`, workdir, origin, bad, g1, g2))

	code, err, logOut := runBuf(t, cfgPath, opts(cfgPath), nil)
	if code != 1 || err == nil {
		t.Fatalf("ожидался код 1 с ошибкой, получены %d/%v\nлог:\n%s", code, err, logOut)
	}
	hasRefs(t, g1, "refs/heads/main", "refs/tags/v1")
	hasRefs(t, g2, "refs/heads/main", "refs/tags/v1")
	// причина отказа хука видна в логе (хвост stderr)
	if !strings.Contains(logOut, "hook declined") {
		t.Errorf("лог должен содержать причину отказа:\n%s", logOut)
	}
	if !strings.Contains(logOut, "Итог: записей 1, успешно 0, с ошибками 1") {
		t.Errorf("сводка не соответствует пройденному:\n%s", logOut)
	}
}

func TestRunDryRun(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	origin, m := remotePair(t, "up:origin")
	workdir := filepath.Join(tmp, "wd")
	cfgPath := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
    mirrors:
      - %q
`, workdir, origin, m))

	o := opts(cfgPath)
	o.DryRun = true
	code, err, logOut := runBuf(t, cfgPath, o, nil)
	if code != 0 || err != nil {
		t.Fatalf("Run (dryrun): code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	// push не выполнялся: зеркало пустое
	hasNoRefs(t, m)
	// fetch/clone выполнены реально: mirror-клон с веткой
	cloneDir := filepath.Join(workdir, "origin.git")
	gittest.Run(t, cloneDir, nil, "rev-parse", "--verify", "refs/heads/main")
	// push только печатается
	if !strings.Contains(logOut, "DRYRUN: git push --all") {
		t.Errorf("в логе нет DRYRUN-строки push --all:\n%s", logOut)
	}
	if !strings.Contains(logOut, "DRYRUN: git push --tags") {
		t.Errorf("в логе нет DRYRUN-строки push --tags:\n%s", logOut)
	}
}

func TestRepoName(t *testing.T) {
	cases := []struct {
		git      string
		want     string
		fallback bool
	}{
		{"git@host:group/repo.git", "group/repo.git", false},
		{"host:repo.git", "repo.git", false},
		// всё после первого «:» (ruby обрезала по второму — случайно)
		{"host:group/repo.git:extra", "group/repo.git:extra", false},
		// без «:» — фолбэк-путь (ruby падала)
		{"/local/path/repo.git", "/local/path/repo.git", true},
		{"user@host/repo.git", "user@host/repo.git", true},
	}
	for _, c := range cases {
		got, fb := repoName(c.git)
		if got != c.want || fb != c.fallback {
			t.Errorf("repoName(%q) = (%q, %v), ожидалось (%q, %v)", c.git, got, fb, c.want, c.fallback)
		}
	}
}

func TestNameSlug(t *testing.T) {
	if got := nameSlug("git@Host:Group/Repo.git"); got != "git_host_group_repo_git" {
		t.Errorf("nameSlug = %q, ожидался git_host_group_repo_git", got)
	}
}

func TestRunFallbackNameWarning(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	// локальный путь без «:»: ruby падала, мы берём путь как имя каталога
	origin := gittest.NewRemote(t, "origin")
	gittest.Seed(t, origin, "main", "c1")
	workdir := filepath.Join(tmp, "wd")
	cfgPath := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
`, workdir, origin))

	code, err, logOut := runBuf(t, cfgPath, opts(cfgPath), nil)
	if code != 0 || err != nil {
		t.Fatalf("Run: code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if !strings.Contains(logOut, "ruby-версия здесь падала") {
		t.Errorf("ожидалось предупреждение о фолбэк-имени:\n%s", logOut)
	}
	// клон создан внутри workdir по самому пути
	cloneDir := filepath.Join(workdir, origin)
	gittest.Run(t, cloneDir, nil, "rev-parse", "--git-dir")
}

func TestRunTwoWayRouting(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	workdir := filepath.Join(tmp, "wd")
	cfgPath := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: "git@host:group/repo.git"
    mirrors:
      - "git@mirror1:group/repo.git"
      - "git@mirror2:group/repo.git"
    twoway: true
`, workdir))

	var got []config.SyncConfig
	sync := func(_ context.Context, cfg *config.SyncConfig, _ *slog.Logger) (int, error) {
		got = append(got, *cfg)
		return 0, nil
	}
	code, err, logOut := runBuf(t, cfgPath, opts(cfgPath), sync)
	if code != 0 || err != nil {
		t.Fatalf("Run (twoway): code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if len(got) != 1 {
		t.Fatalf("движок вызван %d раз, ожидался 1", len(got))
	}

	// локальный путь — slug от URL, в workdir
	wantPath := filepath.Join(workdir, "git_host_group_repo_git.git")
	if got[0].Local.Path != wantPath {
		t.Errorf("Local.Path = %q, ожидался %q", got[0].Local.Path, wantPath)
	}
	// remotes: источник первым, зеркала по порядку конфигурации
	want := []config.Remote{
		{Name: "remote-1", URL: "git@host:group/repo.git"},
		{Name: "remote-2", URL: "git@mirror1:group/repo.git"},
		{Name: "remote-3", URL: "git@mirror2:group/repo.git"},
	}
	if !reflect.DeepEqual(got[0].Remotes, want) {
		t.Errorf("Remotes = %+v, ожидались %+v", got[0].Remotes, want)
	}
	if !strings.Contains(logOut, "phase=sync") {
		t.Errorf("в логе нет фазы запуска движка:\n%s", logOut)
	}
}

func TestRunTwoWayFlagEnablesEngine(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	workdir := filepath.Join(tmp, "wd")
	// twoway в записи НЕ проставлен — включает глобальный флаг CLI (ruby: --twoway)
	cfgPath := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: "git@host:repo.git"
    mirrors:
      - "git@mirror:repo.git"
`, workdir))
	calls := 0
	sync := func(_ context.Context, _ *config.SyncConfig, _ *slog.Logger) (int, error) {
		calls++
		return 0, nil
	}
	o := opts(cfgPath)
	o.TwoWay = true
	code, err, logOut := runBuf(t, cfgPath, o, sync)
	if code != 0 || err != nil {
		t.Fatalf("Run (twoway по флагу): code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if calls != 1 {
		t.Errorf("движок вызван %d раз, ожидался 1", calls)
	}
}

func TestRunTwoWayEngineFailure(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	workdir := filepath.Join(tmp, "wd")
	cfgPath := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: "git@host:repo.git"
    twoway: true
`, workdir))

	// ненулевой код движка → ошибка записи → итог 1
	sync := func(_ context.Context, _ *config.SyncConfig, _ *slog.Logger) (int, error) {
		return 1, nil
	}
	code, err, logOut := runBuf(t, cfgPath, opts(cfgPath), sync)
	if code != 1 || err == nil {
		t.Fatalf("ожидался код 1 с ошибкой, получены %d/%v\nлог:\n%s", code, err, logOut)
	}
	if !strings.Contains(logOut, "вернул код 1") {
		t.Errorf("лог должен фиксировать код движка:\n%s", logOut)
	}

	// ошибка движка → то же самое
	syncErr := func(_ context.Context, _ *config.SyncConfig, _ *slog.Logger) (int, error) {
		return 0, errors.New("движок сломался")
	}
	code, err, logOut = runBuf(t, cfgPath, opts(cfgPath), syncErr)
	if code != 1 || err == nil {
		t.Fatalf("ожидался код 1 с ошибкой, получены %d/%v\nлог:\n%s", code, err, logOut)
	}
	if !strings.Contains(logOut, "движок сломался") {
		t.Errorf("лог должен содержать ошибку движка:\n%s", logOut)
	}
}

func TestRunTwoWayNilSync(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	// первая запись twoway без движка, вторая — обычная: должна отработать
	origin, m := remotePair(t, "up:origin")
	workdir := filepath.Join(tmp, "wd")
	cfgPath := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: "git@host:tw.git"
    twoway: true
  - git: %q
    mirrors:
      - %q
`, workdir, origin, m))

	code, err, logOut := runBuf(t, cfgPath, opts(cfgPath), nil)
	if code != 1 || err == nil {
		t.Fatalf("ожидался код 1 с ошибкой, получены %d/%v\nлог:\n%s", code, err, logOut)
	}
	if !strings.Contains(logOut, "движок синхронизации не подключён") {
		t.Errorf("лог должен объяснять отказ twoway:\n%s", logOut)
	}
	// вторая запись обработана, паники нет
	hasRefs(t, m, "refs/heads/main", "refs/tags/v1")
}

func TestRunNoMirrorsOnlyFetch(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")
	workdir := filepath.Join(tmp, "wd")
	cfgPath := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
`, workdir, origin))

	code, err, logOut := runBuf(t, cfgPath, opts(cfgPath), nil)
	if code != 0 || err != nil {
		t.Fatalf("Run: code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if !strings.Contains(logOut, "только fetch") {
		t.Errorf("ожидалась пометка «только fetch»:\n%s", logOut)
	}
	// клон создан
	gittest.Run(t, filepath.Join(workdir, "origin.git"), nil, "rev-parse", "--verify", "refs/heads/main")
}

func TestRunNoRepositories(t *testing.T) {
	isolate(t)
	tmp := t.TempDir()
	cfgPath := writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories: []\n", filepath.Join(tmp, "wd")))

	code, err, logOut := runBuf(t, cfgPath, opts(cfgPath), nil)
	if code != 0 || err != nil {
		t.Fatalf("Run (пустой список): code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if !strings.Contains(logOut, "Итог: записей 0, успешно 0, с ошибками 0") {
		t.Errorf("сводка не соответствует пройденному:\n%s", logOut)
	}
}

func TestRunConfigErrors(t *testing.T) {
	isolate(t)
	// несуществующий файл
	code, err, logOut := runBuf(t, filepath.Join(t.TempDir(), "no.yml"), opts("x"), nil)
	if code != 2 || err == nil {
		t.Fatalf("ожидался код 2 с ошибкой, получены %d/%v\nлог:\n%s", code, err, logOut)
	}

	// пустой workdir — ошибка валидации
	cfgPath := writeConfig(t, "repositories:\n  - git: 'host:repo.git'\n")
	code, err, logOut = runBuf(t, cfgPath, opts(cfgPath), nil)
	if code != 2 || err == nil {
		t.Fatalf("ожидался код 2 с ошибкой, получены %d/%v\nлог:\n%s", code, err, logOut)
	}
	if !strings.Contains(logOut, "Ошибка конфигурации") {
		t.Errorf("лог должен фиксировать ошибку конфигурации:\n%s", logOut)
	}

	// битый YAML-тип в поле git
	cfgPath = writeConfig(t, "workdir: /tmp\nrepositories:\n  - git: [1, 2]\n")
	code, err, _ = runBuf(t, cfgPath, opts(cfgPath), nil)
	if code != 2 || err == nil {
		t.Fatalf("ожидался код 2 с ошибкой разбора, получены %d/%v", code, err)
	}
}

// TestSafeMirrorName — защита от path traversal (ревью В4): имя каталога
// клона не должно выводить клон за пределы workdir.
func TestSafeMirrorName(t *testing.T) {
	bad := []string{
		"../../elsewhere/repo.git", // прямой обход
		"group/../../up/repo.git",  // обход после префикса
		"..",
		"a\\b", // «\» — разделитель на Windows
		"a\x00b", "a\x1bb",
	}
	for _, name := range bad {
		if err := safeMirrorName(name); err == nil {
			t.Errorf("safeMirrorName(%q) должен отклонять", name)
		}
	}
	good := []string{
		"org/repo.git",          // scp-подобное имя
		"/tmp/local/origin.git", // абсолютный локальный путь (фолбэк без «:»)
		"repo.git",
		"a/b/c/repo.git",
	}
	for _, name := range good {
		if err := safeMirrorName(name); err != nil {
			t.Errorf("safeMirrorName(%q) не должен отклонять: %v", name, err)
		}
	}
	// Абсолютный фолбэк остаётся внутри workdir: Join поглощает ведущий «/».
	if got := filepath.Join("/work", "/tmp/local/origin.git"); got != "/work/tmp/local/origin.git" {
		t.Fatalf("Join = %q", got)
	}
}
