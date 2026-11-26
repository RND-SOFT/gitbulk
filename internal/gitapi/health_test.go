package gitapi_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// lockPath — путь lock-файла внутри репозитория (создаёт родительские каталоги).
func lockPath(t *testing.T, r *gitapi.Repo, rel string) string {
	t.Helper()
	p := filepath.Join(r.Dir(), filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte{}, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestHealthOK(t *testing.T) {
	r := newTestRepo(t)
	if err := r.Health(context.Background()); err != nil {
		t.Fatalf("Health свежего репозитория: %v", err)
	}
}

func TestHealthFreshLocksError(t *testing.T) {
	r := newTestRepo(t)
	// свежие lock-файлы во всех сканируемых пространствах
	p1 := lockPath(t, r, "refs/heads/main.lock")
	p2 := lockPath(t, r, "refs/remotes/up/heads/feature.lock")
	p3 := lockPath(t, r, "refs/sync/baseline/up/heads/dev.lock")

	err := r.Health(context.Background())
	if err == nil {
		t.Fatal("свежие lock-файлы — ошибка (возможно, работает другой процесс)")
	}
	// все пути перечислены в ошибке
	for _, p := range []string{p1, p2, p3} {
		if !strings.Contains(err.Error(), p) {
			t.Fatalf("ошибка не упоминает %s:\n%v", p, err)
		}
	}
	// файлы НЕ удалены
	for _, p := range []string{p1, p2, p3} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("свежий lock-файл удалён: %s", p)
		}
	}
}

func TestHealthStaleLockRemoved(t *testing.T) {
	r := newTestRepo(t)
	p := lockPath(t, r, "refs/heads/old.lock")
	// «убитая транзакция» часового возраста (аналог touch -d)
	stale := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(p, stale, stale); err != nil {
		t.Fatal(err)
	}
	if err := r.Health(context.Background()); err != nil {
		t.Fatalf("устаревший lock должен молча удаляться: %v", err)
	}
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("устаревший lock-файл не удалён: %v", err)
	}
}

func TestHealthStaleAndFreshTogether(t *testing.T) {
	r := newTestRepo(t)
	staleP := lockPath(t, r, "refs/heads/old.lock")
	freshP := lockPath(t, r, "refs/remotes/up/heads/fresh.lock")
	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(staleP, old, old); err != nil {
		t.Fatal(err)
	}
	err := r.Health(context.Background())
	if err == nil {
		t.Fatal("свежий lock должен приводить к ошибке")
	}
	if !strings.Contains(err.Error(), freshP) {
		t.Fatalf("ошибка не упоминает свежий lock %s:\n%v", freshP, err)
	}
	// старый удалён, свежий остался
	if _, err := os.Stat(staleP); !os.IsNotExist(err) {
		t.Fatal("устаревший lock-файл не удалён")
	}
	if _, err := os.Stat(freshP); err != nil {
		t.Fatal("свежий lock-файл удалён — это опасно")
	}
}

func TestHealthTagsNotScanned(t *testing.T) {
	r := newTestRepo(t)
	// refs/tags не сканируется (§13.6: теги не удаляются, их lock — не наш кейс)
	p := lockPath(t, r, "refs/tags/v1.lock")
	if err := r.Health(context.Background()); err != nil {
		t.Fatalf("lock в refs/tags не должен влиять на Health: %v", err)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("lock в refs/tags не должен удаляться")
	}
}

func TestHealthInvalidRepo(t *testing.T) {
	r := newTestRepo(t)
	dir := r.Dir()
	// «повреждение»: репозиторий стёрт, остался пустой каталог
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	err := r.Health(context.Background())
	if err == nil {
		t.Fatal("ожидалась ошибка: репозиторий невалиден")
	}
	if !strings.Contains(err.Error(), "невалиден") {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
}
