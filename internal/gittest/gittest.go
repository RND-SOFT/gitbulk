// Package gittest — фикстуры для тестов gitbulk: чистое окружение git,
// bare-«удалённики», детерминированные коммиты/теги и управляемые отказы push.
// Пакет обычный (не _test): его импортируют тесты gitapi и будущие
// e2e-тесты движка.
package gittest

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// baseDate — база детерминированных дат (зона MSK: правило проекта —
// использовать время MSK).
var baseDate = time.Date(2026, 1, 2, 3, 4, 5, 0, time.FixedZone("MSK", 3*60*60))

// dateCounter — глобальный инкремент дат/контента: коммиты фикстур
// получают строго возрастающие даты (детерминизм историй и merge).
var dateCounter atomic.Int64

// FixedDate возвращает детерминированную дату: базовая + i секунд.
func FixedDate(i int) time.Time {
	return baseDate.Add(time.Duration(i) * time.Second)
}

// identityEnv — идентичность коммитов фикстур (окружение разработчика изолировано,
// поэтому задаём явно).
var identityEnv = []string{
	"GIT_AUTHOR_NAME=gittest",
	"GIT_AUTHOR_EMAIL=gittest@localhost",
	"GIT_COMMITTER_NAME=gittest",
	"GIT_COMMITTER_EMAIL=gittest@localhost",
}

// dateEnv — фиксированные даты коммита/тега (формат ISO 8601 принимается git).
func dateEnv(when time.Time) []string {
	return []string{
		"GIT_AUTHOR_DATE=" + when.Format(time.RFC3339),
		"GIT_COMMITTER_DATE=" + when.Format(time.RFC3339),
	}
}

// Env возвращает окружение git, изолированное от конфигов машины
// разработчика (ревью B7 — иначе глобальный gitconfig ломает тесты):
// HOME во временный каталог, глобальный/системный конфиги отключены,
// интерактивные промпты запрещены.
//
// Переменные даты/идентичности НАСЛЕДУЮТСЯ от процесса (SetEnvDate),
// но при запуске команд их можно переопределить через extraEnv
// (mergeEnv заменяет одноимённые переменные, дублей не возникает).
func Env(t *testing.T) []string {
	t.Helper()
	return append(dropEnvKeys(os.Environ(),
		"HOME",
		"GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_CONFIG_NOSYSTEM", "GIT_TERMINAL_PROMPT",
	),
		"HOME="+t.TempDir(),
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
	)
}

// dropEnvKeys удаляет из env переменные с указанными именами.
func dropEnvKeys(env []string, keys ...string) []string {
	drop := make(map[string]bool, len(keys))
	for _, k := range keys {
		drop[k] = true
	}
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			k = kv[:i]
		}
		if !drop[k] {
			out = append(out, kv)
		}
	}
	return out
}

// mergeEnv добавляет overrides к base, ЗАМЕНЯЯ одноимённые переменные:
// у дубликатов в environ побеждает первый (getenv), поэтому дубли недопустимы.
func mergeEnv(base, overrides []string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	out = append(out, base...)
	for _, kv := range overrides {
		k := envKey(kv)
		filtered := out[:0]
		for _, existing := range out {
			if envKey(existing) != k {
				filtered = append(filtered, existing)
			}
		}
		out = append(filtered, kv)
	}
	return out
}

// envKey извлекает имя переменной из строки «K=V».
func envKey(kv string) string {
	if i := strings.IndexByte(kv, '='); i >= 0 {
		return kv[:i]
	}
	return kv
}

// Run выполняет git в каталоге dir с изолированным окружением (Env + extraEnv)
// и возвращает stdout; при ошибке — t.Fatalf (stderr попадает в сообщение).
func Run(t *testing.T, dir string, extraEnv []string, args ...string) string {
	t.Helper()
	return run(t, dir, "", extraEnv, args...)
}

// RunStdin — как Run, но подаёт stdin (для update-ref --stdin,
// hash-object --stdin, mktree).
func RunStdin(t *testing.T, dir, stdin string, extraEnv []string, args ...string) string {
	t.Helper()
	return run(t, dir, stdin, extraEnv, args...)
}

// RunFail выполняет git, ОЖИДАЯ ошибку (проверки отказов: хуки, non-ff,
// конфликты). Возвращает объединённый stderr+stdout для проверок текста.
func RunFail(t *testing.T, dir string, extraEnv []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = mergeEnv(Env(t), extraEnv)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err == nil {
		t.Fatalf("gittest: git %s: ожидалась ошибка, получен успех (stdout: %s)",
			strings.Join(args, " "), stdout.String())
	}
	return stderr.String() + "\n" + stdout.String()
}

func run(t *testing.T, dir, stdin string, extraEnv []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = mergeEnv(Env(t), extraEnv)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		tail := stderr.String()
		if len(tail) > 2000 {
			tail = tail[len(tail)-2000:]
		}
		t.Fatalf("gittest: git %s (dir=%s): %v\nstderr: %s",
			strings.Join(args, " "), dir, err, strings.TrimSpace(tail))
	}
	return stdout.String()
}

// NewRemote создаёт пустой bare-репозиторий (играет роль удалённого) и
// возвращает путь к нему.
func NewRemote(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name+".git")
	Run(t, "", nil, "init", "--bare", "--initial-branch=main", path)
	return path
}

// Seed делает один коммит в ветке branch удалённого репозитория remotePath:
// клонирует во временный workdir, дописывает строку в data.txt (один файл
// с растущим контентом), коммитит с детерминированной инкрементной датой
// и пушит в bare. Возвращает OID tip.
//
// Если ветки на remote нет — она создаётся от текущего HEAD клона (общая
// база с основной веткой); в пустом репозитории коммит становится корневым.
func Seed(t *testing.T, remotePath, branch, msg string) gitapi.Hash {
	t.Helper()
	work := filepath.Join(t.TempDir(), "wd")
	Run(t, "", nil, "clone", remotePath, work)

	// Ветка уже есть — встаём на неё; нет — создаём от HEAD клона.
	if out := Run(t, work, nil, "ls-remote", "--heads", "origin", "refs/heads/"+branch); strings.TrimSpace(out) != "" {
		Run(t, work, nil, "checkout", "-B", branch, "refs/remotes/origin/"+branch)
	} else {
		Run(t, work, nil, "checkout", "-B", branch)
	}

	i := dateCounter.Add(1)
	env := append(append([]string{}, identityEnv...), dateEnv(FixedDate(int(i)))...)
	// Растущий контент: расходящиеся от общей базы ветки меняют один и тот же
	// файл в одном и том же месте — это даёт настоящие merge-конфликты в тестах.
	line := fmt.Sprintf("line-%d\n", i)
	f := filepath.Join(work, "data.txt")
	prev, err := os.ReadFile(f)
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("gittest: чтение data.txt: %v", err)
	}
	if err := os.WriteFile(f, append(append([]byte{}, prev...), []byte(line)...), 0o644); err != nil {
		t.Fatalf("gittest: запись data.txt: %v", err)
	}
	Run(t, work, nil, "add", "data.txt")
	Run(t, work, env, "commit", "-m", msg)
	Run(t, work, nil, "push", "origin", "HEAD:refs/heads/"+branch)
	return gitapi.Hash(strings.TrimSpace(Run(t, work, nil, "rev-parse", "HEAD")))
}

// Tag создаёт тег name на tip основной ветки remotePath (клонирует во
// временный workdir, делает тег, пушит). annotated=true — аннотированный тег
// (отдельный объект-тег, OID ≠ OID коммита), false — лёгкий (OID = OID коммита).
func Tag(t *testing.T, remotePath, name string, annotated bool) {
	t.Helper()
	work := filepath.Join(t.TempDir(), "wd")
	Run(t, "", nil, "clone", remotePath, work)
	i := dateCounter.Add(1)
	env := append(append([]string{}, identityEnv...), dateEnv(FixedDate(int(i)))...)
	if annotated {
		Run(t, work, env, "tag", "-a", name, "-m", "tag "+name)
	} else {
		Run(t, work, env, "tag", name)
	}
	Run(t, work, nil, "push", "origin", "refs/tags/"+name)
}

// MoveTag переносит тег name на ревизию targetRev в remotePath (клон +
// форс-пуш тега). Имитирует «тег перезаписали на удалённике» — для теста
// конфликта FetchTag (локальный OID ≠ новый удалённый).
func MoveTag(t *testing.T, remotePath, name, targetRev string) {
	t.Helper()
	work := filepath.Join(t.TempDir(), "wd")
	Run(t, "", nil, "clone", remotePath, work)
	Run(t, work, nil, "tag", "-f", name, targetRev)
	Run(t, work, nil, "push", "-f", "origin", "refs/tags/"+name)
}

// DeleteBranch удаляет ветку branch прямо в bare-репозитории remotePath —
// эквивалент удаления ветки «на удалённике» для тестов prune.
func DeleteBranch(t *testing.T, remotePath, branch string) {
	t.Helper()
	Run(t, remotePath, nil, "update-ref", "-d", "refs/heads/"+branch)
}

// RejectPushHook устанавливает в remotePath pre-receive хук, отклоняющий
// любой push (exit 1) — удалённый «отказывает» в приёме.
func RejectPushHook(t *testing.T, remotePath string) {
	t.Helper()
	hook := filepath.Join(remotePath, "hooks", "pre-receive")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatalf("gittest: каталог hooks: %v", err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("gittest: запись pre-receive: %v", err)
	}
}

// DenyNonFastForwards запрещает non-fast-forward обновления в remotePath
// (receive.denyNonFastForwards) — «сервер» отклоняет перезапись истории.
func DenyNonFastForwards(t *testing.T, remotePath string) {
	t.Helper()
	Run(t, remotePath, nil, "config", "receive.denyNonFastForwards", "true")
}

// SetEnvDate задаёт даты коммитов, создаваемых самим gitapi (CommitTree
// читает GIT_*_DATE из унаследованного окружения процесса). Через t.Setenv,
// поэтому НЕ годится для параллельных тестов; датирование фикстур
// выполняется явно через env в exec (Seed/Tag).
func SetEnvDate(t *testing.T, when time.Time) {
	t.Helper()
	t.Setenv("GIT_AUTHOR_DATE", when.Format(time.RFC3339))
	t.Setenv("GIT_COMMITTER_DATE", when.Format(time.RFC3339))
}
