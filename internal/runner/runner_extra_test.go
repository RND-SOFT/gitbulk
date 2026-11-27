package runner

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
	"github.com/RnD-Soft/gitbulk/internal/syncengine"
)

// runner_extra_test.go — поведение ранера, добавленное по ревью:
// маскирование учётных данных, смена режима цели, предупреждения о
// неизвестных полях, GITBULK_REPOS, dry run и атрибут «цель» в простом режиме.

// secretURL — адрес с учётными данными (пароль не должен попадать в лог).
func secretURL() (url, secret string) {
	secret = "S" + "3cret-token"
	return "https://user:" + secret + "@example.com/o/r.git", secret
}

// TestLogsRedactSecrets — userinfo адресов не попадает в логи ни в заголовке
// цели, ни в строках зеркал (dry run печатает команды push).
func TestLogsRedactSecrets(t *testing.T) {
	isolate(t)
	url, secret := secretURL()
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")
	workdir := filepath.Join(t.TempDir(), "wd")

	// заголовок цели с адресом, содержащим учётные данные (движок-заглушка)
	path := writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: %q\n", workdir, url))
	var got []*syncengine.Config
	_, logOut, _ := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, stubEngine(&got))
	if strings.Contains(logOut, secret) {
		t.Errorf("пароль из адреса git попал в лог:\n%s", logOut)
	}
	if !strings.Contains(logOut, "https://***@example.com/o/r.git") {
		t.Errorf("ожидался замаскированный адрес в заголовке цели:\n%s", logOut)
	}

	// строки зеркал односторонней цели (dry run: push только печатается)
	path = writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: %q\n    twoway: false\n    mirrors:\n      - %q\n", workdir, origin, url))
	_, logOut, _ = runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo, DryRun: true}, nil)
	if strings.Contains(logOut, secret) || !strings.Contains(logOut, "DRYRUN: git push --all https://***@example.com/o/r.git") {
		t.Errorf("команды push должны печататься с замаскированным адресом:\n%s", logOut)
	}
	if strings.Contains(logOut, "mirror=https://user:") {
		t.Errorf("атрибут mirror раскрывает userinfo:\n%s", logOut)
	}
}

// failingEngine — движок, завершающий цикл со статусом FAILED без сети.
var failingEngine Engine = func(_ context.Context, _ *syncengine.Config, _ *slog.Logger) (*syncengine.Report, error) {
	return &syncengine.Report{Status: syncengine.StatusFailed}, nil
}

// TestSummaryUsesTargetNames — сводка идентифицирует цели каноническим
// именем (как остальной лог), а не сырым адресом.
func TestSummaryUsesTargetNames(t *testing.T) {
	isolate(t)
	url, secret := secretURL()
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: %q\n", workdir, url))
	_, logOut, _ := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, failingEngine)
	name := config.CanonicalName(url)
	if !strings.Contains(logOut, "Цель с ошибкой: "+name) {
		t.Errorf("сводка должна называть цель именем %q:\n%s", name, logOut)
	}
	if strings.Contains(logOut, secret) {
		t.Errorf("в сводке раскрыт пароль:\n%s", logOut)
	}
}

// TestMirrorErrorLoggedOnce — полный текст ошибки зеркала печатается один
// раз (с контекстом зеркала); в итог цели попадает только его адрес.
func TestMirrorErrorLoggedOnce(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")
	bad := gittest.NewRemote(t, "bad")
	gittest.RejectPushHook(t, bad)
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf(`
workdir: %q
repositories:
  - git: %q
    twoway: false
    mirrors:
      - %q
`, workdir, origin, bad))

	_, logOut, _ := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil)
	if n := strings.Count(logOut, "hook declined"); n != 1 {
		t.Errorf("текст ошибки хука должен встречаться в логе один раз, получено %d:\n%s", n, logOut)
	}
	if !strings.Contains(logOut, "Цель завершена с ошибкой") || !strings.Contains(logOut, "(ветки)") {
		t.Errorf("итог цели должен кратко называть зеркало и этап:\n%s", logOut)
	}
}

// TestModeSwitchOnExistingDir — каталог цели уже создан другим режимом:
// движок (twoway=true) поверх клона работает; twoway=false поверх
// интеграционного репозитория движка (не клон) даёт понятную ошибку.
func TestModeSwitchOnExistingDir(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up:origin")
	tip := gittest.Seed(t, origin, "main", "c1")
	mirror := gittest.NewRemote(t, "m")
	name := config.CanonicalName(origin)
	o := Options{LogLevel: slog.LevelInfo}
	configs := func(workdir string) (twoWay, oneWay string) {
		return writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: %q\n    mirrors: [%q]\n", workdir, origin, mirror)),
			writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: %q\n    twoway: false\n    mirrors: [%q]\n", workdir, origin, mirror))
	}

	t.Run("клон_→_движок", func(t *testing.T) {
		isolate(t)
		twoWay, oneWay := configs(filepath.Join(t.TempDir(), "wd"))
		o.Config = oneWay
		if code, logOut, err := runBuf(t, o, nil); code != 0 || err != nil {
			t.Fatalf("односторонний: code=%d err=%v\nлог:\n%s", code, err, logOut)
		}
		o.Config = twoWay
		if code, logOut, err := runBuf(t, o, nil); code != 0 || err != nil {
			t.Fatalf("движок поверх клона: code=%d err=%v\nлог:\n%s", code, err, logOut)
		}
	})

	t.Run("движок_→_клон", func(t *testing.T) {
		isolate(t)
		workdir := filepath.Join(t.TempDir(), "wd")
		twoWay, oneWay := configs(workdir)
		o.Config = twoWay
		if code, logOut, err := runBuf(t, o, nil); code != 0 || err != nil {
			t.Fatalf("движок: code=%d err=%v\nлог:\n%s", code, err, logOut)
		}
		if got := refOf(t, filepath.Join(workdir, name), "refs/sync/baseline/"+name+"/heads/main"); got != string(tip) {
			t.Fatalf("baseline = %q, ожидался %s", got, tip)
		}
		o.Config = oneWay
		code, logOut, err := runBuf(t, o, nil)
		if code != 1 || err == nil {
			t.Fatalf("ожидался код 1 с ошибкой, получены %d/%v\nлог:\n%s", code, err, logOut)
		}
		if !strings.Contains(logOut, "не клон базового репозитория") || !strings.Contains(logOut, "twoway=true") {
			t.Errorf("ошибка должна объяснять причину и подсказывать решение:\n%s", logOut)
		}
	})
}

// TestOriginFollowsConfig — адрес базового репозитория в конфигурации
// изменился (другой репозиторий с тем же каноническим именем): существующий
// клон переводится на новый адрес, а не продолжает обновляться со старого.
func TestOriginFollowsConfig(t *testing.T) {
	isolate(t)
	base := t.TempDir()
	oldURL := filepath.Join(base, "a.git")
	newURL := filepath.Join(base, "a") // другой репозиторий, то же каноническое имя
	if config.CanonicalName(oldURL) != config.CanonicalName(newURL) {
		t.Fatalf("фикстура: канонические имена должны совпадать")
	}
	gittest.Run(t, "", nil, "init", "-q", "--bare", "--initial-branch=main", oldURL)
	gittest.Run(t, "", nil, "init", "-q", "--bare", "--initial-branch=main", newURL)
	gittest.Seed(t, oldURL, "main", "old")
	// новый источник — продолжение старой истории (зеркало примет без force)
	gittest.Run(t, oldURL, nil, "push", newURL, "refs/heads/*:refs/heads/*")
	fresh := gittest.Seed(t, newURL, "main", "new")
	mirror := gittest.NewRemote(t, "m")
	workdir := filepath.Join(t.TempDir(), "wd")

	// первый запуск: клон со старого адреса
	path := writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: %q\n    twoway: false\n    mirrors: [%q]\n", workdir, oldURL, mirror))
	if code, logOut, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil); code != 0 || err != nil {
		t.Fatalf("старый адрес: code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	// второй запуск: адрес изменён — тот же каталог цели, другой origin
	path = writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: %q\n    twoway: false\n    mirrors: [%q]\n", workdir, newURL, mirror))
	_, logOut, _ := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil)
	if !strings.Contains(logOut, "origin клона обновлён") {
		t.Errorf("ожидалось обновление origin:\n%s", logOut)
	}
	if out := gittest.Run(t, "", nil, "ls-remote", mirror); !strings.Contains(out, string(fresh)) {
		t.Errorf("зеркало не получило данные нового источника:\n%s\nлог:\n%s", out, logOut)
	}
}

// TestGitbulkReposEnv — абсолютный путь workdir доступен внешним скриптам.
func TestGitbulkReposEnv(t *testing.T) {
	isolate(t)
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories: []\n", workdir))
	if code, logOut, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil); code != 0 || err != nil {
		t.Fatalf("code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if got := os.Getenv("GITBULK_REPOS"); got != workdir {
		t.Errorf("GITBULK_REPOS = %q, ожидался %q", got, workdir)
	}
}

// TestUnknownFieldsWarn — опечатка в имени поля не остаётся незамеченной:
// предупреждение в логе с путём поля, разбор при этом продолжается.
func TestUnknownFieldsWarn(t *testing.T) {
	isolate(t)
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf("workdir: %q\nloglevel: debug\nrepositories:\n  - git: \"git@br.rnds.pro:o/r.git\"\n    two_way: true\n", workdir))
	var got []*syncengine.Config
	_, logOut, _ := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, stubEngine(&got))
	for _, want := range []string{"WARN", "поле=loglevel", "repositories[0].two_way"} {
		if !strings.Contains(logOut, want) {
			t.Errorf("в логе нет %q:\n%s", want, logOut)
		}
	}
	if len(got) != 1 {
		t.Errorf("неизвестные поля не должны мешать обработке целей: движок вызван %d раз", len(got))
	}
}

// TestSimpleModeDryRunAndTargetAttr — простой режим: dry run на существующем
// клоне обновляет его (fetch) и не отправляет; строки несут атрибут «цель».
func TestSimpleModeDryRunAndTargetAttr(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")
	mirror := gittest.NewRemote(t, "m")
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf("workdir: %q\nrepositories:\n  - git: %q\n    twoway: false\n    mirrors: [%q]\n", workdir, origin, mirror))
	name := config.CanonicalName(origin)

	// клон создаётся, реальная отправка
	if code, _, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil); code != 0 || err != nil {
		t.Fatalf("code=%d err=%v", code, err)
	}
	// новый коммит + dry run на существующем клоне: fetch выполнен, push — нет
	tip2 := gittest.Seed(t, origin, "main", "c2")
	_, logOut, _ := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo, DryRun: true}, nil)
	if !strings.Contains(logOut, "phase=fetch") {
		t.Errorf("dry run на существующем клоне должен обновлять его через fetch:\n%s", logOut)
	}
	if got := refOf(t, filepath.Join(workdir, name), "refs/heads/main"); got != string(tip2) {
		t.Errorf("клон не обновлён: main=%s, ожидался %s", got, tip2)
	}
	if out := gittest.Run(t, "", nil, "ls-remote", mirror); strings.Contains(out, string(tip2)) {
		t.Errorf("dry run отправил коммит в зеркало:\n%s", out)
	}
	// каждая строка простого режима относится к цели и несёт её атрибут
	for _, line := range strings.Split(strings.TrimSpace(logOut), "\n") {
		if strings.Contains(line, "Итог: целей") {
			continue // сводка запуска — вне цели
		}
		if !strings.Contains(line, "[цель="+name) {
			t.Errorf("строка простого режима без атрибута цели: %q", line)
		}
	}
}

// TestSimpleModeTimeout — timeout конфигурации применяется к операциям
// простого режима: истёкший дедлайн — ошибка «таймаут», а не зависание.
func TestSimpleModeTimeout(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up:origin")
	gittest.Seed(t, origin, "main", "c1")
	workdir := filepath.Join(t.TempDir(), "wd")
	path := writeConfig(t, fmt.Sprintf("workdir: %q\ntimeout: 1ns\nrepositories:\n  - git: %q\n    twoway: false\n", workdir, origin))
	code, logOut, err := runBuf(t, Options{Config: path, LogLevel: slog.LevelInfo}, nil)
	if code != 1 || err == nil {
		t.Fatalf("ожидался код 1 с ошибкой, получены %d/%v", code, err)
	}
	if !strings.Contains(logOut, "таймаут") {
		t.Errorf("ожидалась ошибка таймаута:\n%s", logOut)
	}
}

// TestConfigErrorHidesInlineDocument — ошибка встроенной конфигурации не
// раскрывает её содержимое (в адресах могут быть учётные данные).
func TestConfigErrorHidesInlineDocument(t *testing.T) {
	isolate(t)
	url, secret := secretURL()
	o := Options{
		Config:   fmt.Sprintf(`{"repositories": [{"git": %q, "twoway": "maybe"}]}`, url),
		LogLevel: slog.LevelInfo,
	}
	code, logOut, err := runBuf(t, o, nil)
	if code != 2 || err == nil {
		t.Fatalf("ожидался код 2, получены %d/%v", code, err)
	}
	if strings.Contains(logOut, secret) || strings.Contains(logOut, url) {
		t.Errorf("лог раскрывает встроенную конфигурацию:\n%s", logOut)
	}
	if !strings.Contains(logOut, "repositories[0]") {
		t.Errorf("ошибка должна указывать путь поля:\n%s", logOut)
	}
}

// TestRelativeLocalPath — относительный локальный путь в git стабилен между
// запусками: git хранит origin абсолютным, поэтому путь из конфигурации не
// должен каждый раз считаться «изменённым» (и записываться относительным,
// что ломало бы обновление клона).
func TestRelativeLocalPath(t *testing.T) {
	isolate(t)
	t.Chdir(t.TempDir())
	gittest.Run(t, "", nil, "init", "-q", "--bare", "--initial-branch=main", "src.git")
	gittest.Seed(t, "src.git", "main", "c1")
	mirror := gittest.NewRemote(t, "m")
	path := writeConfig(t, fmt.Sprintf("repositories:\n  - git: src.git\n    twoway: false\n    mirrors: [%q]\n", mirror))
	o := Options{Config: path, LogLevel: slog.LevelInfo}

	for run := 1; run <= 2; run++ {
		if code, logOut, err := runBuf(t, o, nil); code != 0 || err != nil {
			t.Fatalf("запуск %d: code=%d err=%v\nлог:\n%s", run, code, err, logOut)
		} else if strings.Contains(logOut, "origin клона обновлён") {
			t.Errorf("запуск %d: относительный путь ошибочно посчитан изменённым:\n%s", run, logOut)
		}
	}
	hasRefs(t, mirror, "refs/heads/main")

	// источник остаётся доступен: новые коммиты доставляются
	tip2 := gittest.Seed(t, "src.git", "main", "c2")
	if code, logOut, err := runBuf(t, o, nil); code != 0 || err != nil {
		t.Fatalf("запуск 3: code=%d err=%v\nлог:\n%s", code, err, logOut)
	}
	if out := gittest.Run(t, "", nil, "ls-remote", mirror); !strings.Contains(out, string(tip2)) {
		t.Errorf("новый коммит не доставлен в зеркало:\n%s", out)
	}
}

// TestSourceWithYAMLErrorNoLeak — в источник конфигурации ошибочно положили
// YAML (не JSON): понятная ошибка без содержимого источника.
func TestSourceWithYAMLErrorNoLeak(t *testing.T) {
	isolate(t)
	url, secret := secretURL()
	o := Options{Config: "repositories:\n  - git: \"" + url + "\"\n", LogLevel: slog.LevelInfo}
	code, logOut, err := runBuf(t, o, nil)
	if code != 2 || err == nil {
		t.Fatalf("ожидался код 2, получены %d/%v", code, err)
	}
	if strings.Contains(logOut, secret) {
		t.Errorf("лог раскрывает содержимое источника конфигурации:\n%s", logOut)
	}
	if !strings.Contains(logOut, "не является путём") {
		t.Errorf("ожидалась понятная ошибка источника:\n%s", logOut)
	}
}
