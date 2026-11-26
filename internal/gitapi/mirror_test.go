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

// mirrorClone — клонирование remote в свежий каталог (типовой шаг тестов).
func mirrorClone(t *testing.T, remote string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "mirror.git")
	if err := gitapi.CloneMirror(context.Background(), remote, dir, nil); err != nil {
		t.Fatalf("CloneMirror(%s): %v", remote, err)
	}
	return dir
}

func TestCloneMirrorNonEmptyRemote(t *testing.T) {
	isolate(t)
	remote := gittest.NewRemote(t, "up")
	tip := gittest.Seed(t, remote, "main", "c1")

	dir := mirrorClone(t, remote)
	if !gitapi.IsGitRepository(context.Background(), dir, nil) {
		t.Fatal("mirror-клон не является git-репозиторием")
	}
	// ветка скопирована с тем же tip
	got := strings.TrimSpace(gittest.Run(t, dir, nil, "rev-parse", "refs/heads/main"))
	if got != string(tip) {
		t.Fatalf("refs/heads/main = %s, ожидался %s", got, tip)
	}
}

func TestCloneMirrorEmptyRemote(t *testing.T) {
	isolate(t)
	// пустой remote клонируется с предупреждением git, но без ошибки
	empty := gittest.NewRemote(t, "empty")
	dir := mirrorClone(t, empty)
	if !gitapi.IsGitRepository(context.Background(), dir, nil) {
		t.Fatal("клон пустого remote не является git-репозиторием")
	}
}

func TestCloneMirrorNestedDir(t *testing.T) {
	isolate(t)
	remote := gittest.NewRemote(t, "up")
	gittest.Seed(t, remote, "main", "c1")
	// вложенное имя (группы вида group/repo.git, как в ruby)
	dir := filepath.Join(t.TempDir(), "wd", "group", "sub", "repo.git")
	if err := gitapi.CloneMirror(context.Background(), remote, dir, nil); err != nil {
		t.Fatalf("CloneMirror во вложенный каталог: %v", err)
	}
	gittest.Run(t, dir, nil, "rev-parse", "--git-dir")
}

// TestCloneMirrorTargetNotEmpty — повторный clone в непустой каталог
// (мусор после сбоя) отклоняется с внятной причиной.
func TestCloneMirrorTargetNotEmpty(t *testing.T) {
	isolate(t)
	remote := gittest.NewRemote(t, "up")
	gittest.Seed(t, remote, "main", "c1")
	dir := filepath.Join(t.TempDir(), "m.git")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "junk"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := gitapi.CloneMirror(context.Background(), remote, dir, nil)
	if err == nil {
		t.Fatal("ожидалась ошибка clone в непустой каталог")
	}
	if !strings.Contains(err.Error(), "не пуст") {
		t.Fatalf("ошибка должна называть причину: %v", err)
	}
}

// TestMirrorFetchUpdatesAndPrunes — fetch подтягивает новые коммиты
// и (--prune) убирает ветки, удалённые на origin.
func TestMirrorFetchUpdatesAndPrunes(t *testing.T) {
	isolate(t)
	remote := gittest.NewRemote(t, "up")
	gittest.Seed(t, remote, "main", "c1")
	gittest.Seed(t, remote, "feature", "f1")
	dir := mirrorClone(t, remote)

	// новые коммиты на origin подтягиваются fetch'ем
	tip2 := gittest.Seed(t, remote, "main", "c2")
	if err := gitapi.MirrorFetch(context.Background(), dir, nil); err != nil {
		t.Fatalf("MirrorFetch: %v", err)
	}
	got := strings.TrimSpace(gittest.Run(t, dir, nil, "rev-parse", "refs/heads/main"))
	if got != string(tip2) {
		t.Fatalf("после fetch refs/heads/main = %s, ожидался %s", got, tip2)
	}

	// ветка, удалённая на origin, исчезает из клона (--prune)
	gittest.DeleteBranch(t, remote, "feature")
	if err := gitapi.MirrorFetch(context.Background(), dir, nil); err != nil {
		t.Fatalf("MirrorFetch после удаления ветки: %v", err)
	}
	gittest.RunFail(t, dir, nil, "rev-parse", "--verify", "refs/heads/feature")
}

func TestMirrorPushAllAndTagsDeliver(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "origin")
	gittest.Seed(t, origin, "main", "c1")
	gittest.Seed(t, origin, "feature", "f1")
	gittest.Tag(t, origin, "v1", true)
	dest := gittest.NewRemote(t, "dest")
	dir := mirrorClone(t, origin)

	if err := gitapi.MirrorPushAll(context.Background(), dir, dest, nil); err != nil {
		t.Fatalf("MirrorPushAll: %v", err)
	}
	if err := gitapi.MirrorPushTags(context.Background(), dir, dest, nil); err != nil {
		t.Fatalf("MirrorPushTags: %v", err)
	}
	out := gittest.Run(t, "", nil, "ls-remote", dest)
	for _, ref := range []string{"refs/heads/main", "refs/heads/feature", "refs/tags/v1"} {
		if !strings.Contains(out, ref) {
			t.Errorf("зеркало не получило %s (ls-remote: %s)", ref, out)
		}
	}
}

func TestMirrorPushRejectedByHook(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "origin")
	gittest.Seed(t, origin, "main", "c1")
	gittest.Tag(t, origin, "v1", true)
	dest := gittest.NewRemote(t, "dest")
	gittest.RejectPushHook(t, dest)
	dir := mirrorClone(t, origin)

	err := gitapi.MirrorPushAll(context.Background(), dir, dest, nil)
	if err == nil {
		t.Fatal("ожидался отказ push --all (pre-receive hook)")
	}
	if !strings.Contains(err.Error(), "hook declined") {
		t.Fatalf("ошибка должна содержать stderr хука:\n%v", err)
	}

	err = gitapi.MirrorPushTags(context.Background(), dir, dest, nil)
	if err == nil {
		t.Fatal("ожидался отказ push --tags (pre-receive hook)")
	}
	if !strings.Contains(err.Error(), "hook declined") {
		t.Fatalf("ошибка должна содержать stderr хука:\n%v", err)
	}
	// несмотря на отказ, ничего не доставлено
	if out := gittest.Run(t, "", nil, "ls-remote", dest); strings.Contains(out, "refs/") {
		t.Fatalf("зеркало получило ссылки несмотря на отказ: %s", out)
	}
}

func TestIsGitRepository(t *testing.T) {
	isolate(t)
	remote := gittest.NewRemote(t, "up")
	gittest.Seed(t, remote, "main", "c1")
	dir := mirrorClone(t, remote)
	ctx := context.Background()

	if !gitapi.IsGitRepository(ctx, dir, nil) {
		t.Error("mirror-клон должен распознаваться как git-репозиторий")
	}
	if gitapi.IsGitRepository(ctx, t.TempDir(), nil) {
		t.Error("пустой каталог — не git-репозиторий")
	}
	if gitapi.IsGitRepository(ctx, filepath.Join(t.TempDir(), "no-such"), nil) {
		t.Error("несуществующий путь — не git-репозиторий")
	}
	if gitapi.IsGitRepository(ctx, "", nil) {
		t.Error("пустое имя — не git-репозиторий")
	}
}

func TestMirrorInvalidArgs(t *testing.T) {
	isolate(t)
	remote := gittest.NewRemote(t, "up")
	gittest.Seed(t, remote, "main", "c1")
	dir := mirrorClone(t, remote)
	ctx := context.Background()

	if err := gitapi.CloneMirror(ctx, "-зло", t.TempDir(), nil); err == nil {
		t.Error("ожидалась ошибка валидации URL (опция)")
	}
	if err := gitapi.CloneMirror(ctx, "a b\t", t.TempDir(), nil); err == nil {
		t.Error("ожидалась ошибка валидации URL (пробелы)")
	}
	if err := gitapi.CloneMirror(ctx, remote, "", nil); err == nil {
		t.Error("ожидалась ошибка: пустой каталог")
	}
	if err := gitapi.CloneMirror(ctx, remote, "-каталог", nil); err == nil {
		t.Error("ожидалась ошибка: каталог-опция")
	}
	if err := gitapi.MirrorPushAll(ctx, dir, "-зло", nil); err == nil {
		t.Error("ожидалась ошибка валидации URL push")
	}
	if err := gitapi.MirrorPushTags(ctx, "", remote, nil); err == nil {
		t.Error("ожидалась ошибка: пустой каталог push")
	}
	if err := gitapi.MirrorFetch(ctx, "  ", nil); err == nil {
		t.Error("ожидалась ошибка: пустой каталог fetch")
	}
}
