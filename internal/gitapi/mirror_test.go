package gitapi_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

// mirrorClone — клонирование remote в свежий каталог (типовой шаг тестов).
func mirrorClone(t *testing.T, remote string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "mirror.git")
	if err := gitapi.CloneMirror(context.Background(), remote, dir, 0, nil); err != nil {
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
	// вложенный каталог (как в workdir/цель)
	dir := filepath.Join(t.TempDir(), "wd", "group", "sub", "repo.git")
	if err := gitapi.CloneMirror(context.Background(), remote, dir, 0, nil); err != nil {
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
	err := gitapi.CloneMirror(context.Background(), remote, dir, 0, nil)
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
	if err := gitapi.MirrorFetch(context.Background(), dir, 0, nil); err != nil {
		t.Fatalf("MirrorFetch: %v", err)
	}
	got := strings.TrimSpace(gittest.Run(t, dir, nil, "rev-parse", "refs/heads/main"))
	if got != string(tip2) {
		t.Fatalf("после fetch refs/heads/main = %s, ожидался %s", got, tip2)
	}

	// ветка, удалённая на origin, исчезает из клона (--prune)
	gittest.DeleteBranch(t, remote, "feature")
	if err := gitapi.MirrorFetch(context.Background(), dir, 0, nil); err != nil {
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

	if err := gitapi.MirrorPushAll(context.Background(), dir, dest, 0, nil); err != nil {
		t.Fatalf("MirrorPushAll: %v", err)
	}
	if err := gitapi.MirrorPushTags(context.Background(), dir, dest, 0, nil); err != nil {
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

	err := gitapi.MirrorPushAll(context.Background(), dir, dest, 0, nil)
	if err == nil {
		t.Fatal("ожидался отказ push --all (pre-receive hook)")
	}
	if !strings.Contains(err.Error(), "hook declined") {
		t.Fatalf("ошибка должна содержать stderr хука:\n%v", err)
	}

	err = gitapi.MirrorPushTags(context.Background(), dir, dest, 0, nil)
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

	if err := gitapi.CloneMirror(ctx, "-зло", t.TempDir(), 0, nil); err == nil {
		t.Error("ожидалась ошибка валидации URL (опция)")
	}
	if err := gitapi.CloneMirror(ctx, "a b\t", t.TempDir(), 0, nil); err == nil {
		t.Error("ожидалась ошибка валидации URL (пробелы)")
	}
	if err := gitapi.CloneMirror(ctx, remote, "", 0, nil); err == nil {
		t.Error("ожидалась ошибка: пустой каталог")
	}
	if err := gitapi.CloneMirror(ctx, remote, "-каталог", 0, nil); err == nil {
		t.Error("ожидалась ошибка: каталог-опция")
	}
	if err := gitapi.MirrorPushAll(ctx, dir, "-зло", 0, nil); err == nil {
		t.Error("ожидалась ошибка валидации URL push")
	}
	if err := gitapi.MirrorPushTags(ctx, "", remote, 0, nil); err == nil {
		t.Error("ожидалась ошибка: пустой каталог push")
	}
	if err := gitapi.MirrorFetch(ctx, "  ", 0, nil); err == nil {
		t.Error("ожидалась ошибка: пустой каталог fetch")
	}
}

// TestMirrorTimeout — таймаут сетевой операции применяется: истёкший
// дедлайн → ошибка с пометкой «таймаут», а не зависание.
func TestMirrorTimeout(t *testing.T) {
	isolate(t)
	remote := gittest.NewRemote(t, "up")
	gittest.Seed(t, remote, "main", "c1")
	dir := mirrorClone(t, remote)

	err := gitapi.MirrorFetch(context.Background(), dir, time.Nanosecond, nil)
	if err == nil || !strings.Contains(err.Error(), "таймаут") {
		t.Fatalf("ожидалась ошибка таймаута, получено %v", err)
	}
	// собственный дедлайн контекста приоритетнее параметра
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := gitapi.MirrorFetch(ctx, dir, time.Nanosecond, nil); err != nil {
		t.Fatalf("fetch с дедлайном контекста: %v", err)
	}
}

// TestCloneOriginURL — клон знает адрес origin; репозиторий без remote
// origin — не клон; SetCloneOrigin переносит клон на новый адрес.
func TestCloneOriginURL(t *testing.T) {
	isolate(t)
	origin := gittest.NewRemote(t, "up")
	gittest.Seed(t, origin, "main", "c1")
	dir := mirrorClone(t, origin)
	ctx := context.Background()

	url, ok, err := gitapi.CloneOriginURL(ctx, dir, nil)
	if err != nil || !ok || url != origin {
		t.Fatalf("CloneOriginURL = (%q, %v, %v), ожидалось (%q, true, nil)", url, ok, err, origin)
	}

	// bare-репозиторий без remote origin — «репозиторий, но не клон»
	bare := gittest.NewRemote(t, "bare")
	if _, ok, err := gitapi.CloneOriginURL(ctx, bare, nil); err != nil || ok {
		t.Fatalf("ожидалось (false, nil) для репозитория без origin, получено (%v, %v)", ok, err)
	}

	// перенос клона на новый адрес
	other := gittest.NewRemote(t, "other")
	if err := gitapi.SetCloneOrigin(ctx, dir, other, nil); err != nil {
		t.Fatalf("SetCloneOrigin: %v", err)
	}
	if url, ok, _ := gitapi.CloneOriginURL(ctx, dir, nil); !ok || url != other {
		t.Fatalf("после SetCloneOrigin origin = (%q, %v), ожидалось %q", url, ok, other)
	}

	// невалидный адрес не применяется
	if err := gitapi.SetCloneOrigin(ctx, dir, "-зло", nil); err == nil {
		t.Error("ожидалась ошибка валидации URL (опция)")
	}
	if url, ok, _ := gitapi.CloneOriginURL(ctx, dir, nil); !ok || url != other {
		t.Fatalf("невалидный адрес изменил origin: (%q, %v)", url, ok)
	}
	if _, ok, err := gitapi.CloneOriginURL(ctx, "", nil); err == nil || ok {
		t.Error("ожидалась ошибка: пустой каталог")
	}
}

// TestLocalPath — форма адреса по правилам git: локальный путь (в том
// числе относительный и с «:» после «/») отличается от URL и scp-подобного
// адреса; для пути возвращается абсолютная форма.
func TestLocalPath(t *testing.T) {
	abs := func(p string) string {
		a, err := filepath.Abs(p)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Clean(a)
	}
	local := map[string]string{
		"/abs/x.git":                    "/abs/x.git",
		"./src":                         abs("./src"),
		"src.git":                       abs("src.git"),
		"../up:origin.git":              abs("../up:origin.git"), // «:» после «/» — часть имени
		"/tmp/x/up:origin.git":          "/tmp/x/up:origin.git",
		"/tmp/TestDirWith Spaces/x.git": "/tmp/TestDirWith Spaces/x.git",
	}
	for in, want := range local {
		if got, ok := gitapi.LocalPath(in); !ok || got != want {
			t.Errorf("LocalPath(%q) = (%q, %v), ожидалось (%q, true)", in, got, ok, want)
		}
	}
	for _, in := range []string{
		"", "https://host/x.git", "ssh://git@host:2222/x.git", "file:///tmp/x",
		"git@host:group/repo.git", "host:repo.git", "a:b/c",
	} {
		if got, ok := gitapi.LocalPath(in); ok {
			t.Errorf("LocalPath(%q) = (%q, true), ожидалось «не путь»", in, got)
		}
	}
}

// TestSameRemote — локальные пути равны, когда указывают на один каталог
// (логический путь через сим-ссылку и физический, относительный и
// абсолютный); нелокальные адреса сравниваются точно.
func TestSameRemote(t *testing.T) {
	t.Chdir(t.TempDir()) // относительные пути не должны задевать каталог пакета
	base := t.TempDir()
	for _, name := range []string{"x.git", "y.git"} {
		if err := os.MkdirAll(filepath.Join(base, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(base, link); err != nil {
		t.Skipf("сим-ссылки недоступны: %v", err)
	}

	a, b := filepath.Join(base, "x.git"), filepath.Join(link, "x.git")
	if !gitapi.SameRemote(a, b) || gitapi.SameRemote(a, filepath.Join(base, "y.git")) {
		t.Errorf("локальные пути через сим-ссылку должны совпадать: %q и %q", a, b)
	}
	// относительный путь — относительно каталога запуска
	nested := filepath.Join(mustWd(t), "nested", "x.git")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if !gitapi.SameRemote(nested, filepath.Join("nested", "x.git")) {
		t.Errorf("относительный и абсолютный путь должны совпадать")
	}

	if gitapi.SameRemote("https://h/a.git", "https://h/b.git") ||
		gitapi.SameRemote("https://h/a.git", a) ||
		gitapi.SameRemote("host:repo.git", "https://host/repo.git") {
		t.Errorf("разные адреса не должны считаться равными")
	}
	if !gitapi.SameRemote("git@host:repo.git", "git@host:repo.git") {
		t.Errorf("одинаковые нелокальные адреса должны совпадать")
	}
}

func mustWd(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return wd
}
