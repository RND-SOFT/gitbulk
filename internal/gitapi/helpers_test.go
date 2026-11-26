package gitapi_test

import (
	"path/filepath"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

// isolate обеспечивает чистое окружение git для команд, которые запускает
// сам gitapi (runGit наследует os.Environ() процесса теста) — иначе глобальный
// gitconfig машины разработчика ломает тесты (ревью B7).
// t.Setenv запрещает t.Parallel — тесты пакета выполняются последовательно.
func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

// newTestRepo открывает репозиторий в свежем временном каталоге.
func newTestRepo(t *testing.T) *gitapi.Repo {
	t.Helper()
	isolate(t)
	dir := filepath.Join(t.TempDir(), "srv.git")
	r, err := gitapi.Open(dir)
	if err != nil {
		t.Fatalf("Open(%s): %v", dir, err)
	}
	return r
}

// setupRepoWithRemote — типовой сценарий: bare-remote с ветками main и
// feature, настроенный и загруженный в репозиторий r. Возвращает r, путь к
// remote и map tip-ов.
func setupRepoWithRemote(t *testing.T) (*gitapi.Repo, string, map[string]gitapi.Hash) {
	t.Helper()
	r := newTestRepo(t)
	remote := gittest.NewRemote(t, "up")
	tips := map[string]gitapi.Hash{
		"main":    gittest.Seed(t, remote, "main", "c1"),
		"feature": gittest.Seed(t, remote, "feature", "f1"),
	}
	if err := r.EnsureRemote("up", remote); err != nil {
		t.Fatalf("EnsureRemote: %v", err)
	}
	if err := r.Fetch(t.Context(), "up"); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	return r, remote, tips
}
