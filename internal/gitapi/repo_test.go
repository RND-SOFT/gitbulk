package gitapi_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

func TestOpenCreatesBare(t *testing.T) {
	isolate(t)
	dir := filepath.Join(t.TempDir(), "srv.git")
	r, err := gitapi.Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if r.Dir() != dir {
		t.Fatalf("Dir() = %q, ожидалось %q", r.Dir(), dir)
	}
	// это bare-репозиторий
	if out := strings.TrimSpace(gittest.Run(t, dir, nil, "rev-parse", "--is-bare-repository")); out != "true" {
		t.Fatalf("is-bare-repository = %q, ожидалось true", out)
	}
	// служебный HEAD: refs/gitbulk/service-head, никогда не синхронизируется
	head, err := os.ReadFile(filepath.Join(dir, "HEAD"))
	if err != nil {
		t.Fatalf("чтение HEAD: %v", err)
	}
	if got := strings.TrimSpace(string(head)); got != "ref: refs/gitbulk/service-head" {
		t.Fatalf("HEAD = %q, ожидался ref: refs/gitbulk/service-head", got)
	}
	// авто-gc отключён
	if out := strings.TrimSpace(gittest.Run(t, dir, nil, "config", "--get", "gc.auto")); out != "0" {
		t.Fatalf("gc.auto = %q, ожидалось 0", out)
	}
}

func TestOpenReopen(t *testing.T) {
	r := newTestRepo(t)
	dir := r.Dir()
	// повторное открытие существующего репозитория не должно его ломать
	r2, err := gitapi.Open(dir)
	if err != nil {
		t.Fatalf("повторное Open: %v", err)
	}
	if r2.Dir() != dir {
		t.Fatalf("Dir() изменился: %q", r2.Dir())
	}
	if out := strings.TrimSpace(gittest.Run(t, dir, nil, "config", "--get", "gc.auto")); out != "0" {
		t.Fatalf("gc.auto после переоткрытия = %q, ожидалось 0", out)
	}
	head, err := os.ReadFile(filepath.Join(dir, "HEAD"))
	if err != nil {
		t.Fatalf("чтение HEAD: %v", err)
	}
	if got := strings.TrimSpace(string(head)); got != "ref: refs/gitbulk/service-head" {
		t.Fatalf("HEAD после переоткрытия = %q", got)
	}
	if err := r2.Health(context.Background()); err != nil {
		t.Fatalf("Health после переоткрытия: %v", err)
	}
}

func TestOpenExistingNotRepo(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "stray.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := gitapi.Open(dir)
	if err == nil {
		t.Fatal("ожидалась ошибка: каталог не является git-репозиторием")
	}
	if !strings.Contains(err.Error(), "не является git-репозиторием") {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
}

func TestOpenNonBareRepo(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	gittest.Run(t, dir, nil, "init", ".")
	_, err := gitapi.Open(dir)
	if err == nil {
		t.Fatal("ожидалась ошибка: репозиторий не bare")
	}
	if !strings.Contains(err.Error(), "bare") {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
}

func TestOpenOnFile(t *testing.T) {
	isolate(t)
	path := filepath.Join(t.TempDir(), "notadir")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := gitapi.Open(path)
	if err == nil || !strings.Contains(err.Error(), "не является каталогом") {
		t.Fatalf("ожидалась ошибка «не является каталогом»: %v", err)
	}
}

func TestOpenEmptyPath(t *testing.T) {
	if _, err := gitapi.Open(""); err == nil {
		t.Fatal("ожидалась ошибка для пустого пути")
	}
}
