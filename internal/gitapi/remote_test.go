package gitapi_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

// remoteConfig читает значение ключа из конфига репозитория.
func remoteConfig(t *testing.T, dir, key string) string {
	t.Helper()
	return strings.TrimSpace(gittest.Run(t, dir, nil, "config", "--get", key))
}

func TestEnsureRemoteConfig(t *testing.T) {
	r := newTestRepo(t)
	remote := gittest.NewRemote(t, "upstream")
	if err := r.EnsureRemote("r1", remote); err != nil {
		t.Fatalf("EnsureRemote: %v", err)
	}
	if got := remoteConfig(t, r.Dir(), "remote.r1.url"); got != remote {
		t.Fatalf("url = %q, ожидался %q", got, remote)
	}
	// refspec с «+» и явным /heads (иначе движок не получит refs/remotes/r1/heads/*)
	if got := remoteConfig(t, r.Dir(), "remote.r1.fetch"); got != "+refs/heads/*:refs/remotes/r1/heads/*" {
		t.Fatalf("fetch = %q, ожидался +refs/heads/*:refs/remotes/r1/heads/*", got)
	}
	// авто-follow тегов запрещён
	if got := remoteConfig(t, r.Dir(), "remote.r1.tagopt"); got != "--no-tags" {
		t.Fatalf("tagopt = %q, ожидалось --no-tags", got)
	}
}

func TestEnsureRemoteReplacesDefaultRefspec(t *testing.T) {
	r := newTestRepo(t)
	remote := gittest.NewRemote(t, "upstream")
	// «плохой» сценарий (ревью B4): remote уже создан штатным git remote add
	// с дефолтным refspec без /heads.
	gittest.Run(t, r.Dir(), nil, "remote", "add", "r1", remote)
	if got := remoteConfig(t, r.Dir(), "remote.r1.fetch"); got != "+refs/heads/*:refs/remotes/r1/*" {
		t.Fatalf("дефолтный fetch = %q (нарушено предусловие теста)", got)
	}
	if err := r.EnsureRemote("r1", remote); err != nil {
		t.Fatalf("EnsureRemote: %v", err)
	}
	if got := remoteConfig(t, r.Dir(), "remote.r1.fetch"); got != "+refs/heads/*:refs/remotes/r1/heads/*" {
		t.Fatalf("fetch после EnsureRemote = %q: refspec должен быть перезаписан", got)
	}
}

func TestEnsureRemoteUpdatesURL(t *testing.T) {
	r := newTestRepo(t)
	remoteA := gittest.NewRemote(t, "a")
	remoteB := gittest.NewRemote(t, "b")
	if err := r.EnsureRemote("r1", remoteA); err != nil {
		t.Fatal(err)
	}
	if err := r.EnsureRemote("r1", remoteB); err != nil {
		t.Fatal(err)
	}
	if got := remoteConfig(t, r.Dir(), "remote.r1.url"); got != remoteB {
		t.Fatalf("url = %q, ожидался %q (URL должен перезаписываться)", got, remoteB)
	}
}

func TestEnsureRemoteBadName(t *testing.T) {
	r := newTestRepo(t)
	remote := gittest.NewRemote(t, "upstream")
	// имена, ломающие пути refs/remotes/<name>/… или разбор аргументов
	for _, name := range []string{"", "плохо", "a b", "../evil", "a..b", "x.lock", "heads", "-x", "a/b", "r\t1"} {
		if err := r.EnsureRemote(name, remote); err == nil {
			t.Errorf("EnsureRemote(%q): ожидалась ошибка валидации", name)
		}
	}
	if err := r.EnsureRemote("r1", ""); err == nil {
		t.Error("EnsureRemote с пустым URL: ожидалась ошибка")
	}
	if err := r.EnsureRemote("r1", "-force"); err == nil {
		t.Error("EnsureRemote с URL в виде опции: ожидалась ошибка")
	}
}

func TestFetchPopulatesTrackingRefs(t *testing.T) {
	r := newTestRepo(t)
	remote := gittest.NewRemote(t, "up")
	tip1 := gittest.Seed(t, remote, "main", "c1")
	tip2 := gittest.Seed(t, remote, "feature", "f1")
	if err := r.EnsureRemote("up", remote); err != nil {
		t.Fatal(err)
	}
	if err := r.Fetch(context.Background(), "up"); err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	heads, err := r.TrackingHeads(context.Background(), "up")
	if err != nil {
		t.Fatal(err)
	}
	if len(heads) != 2 {
		t.Fatalf("TrackingHeads = %v, ожидалось 2 ветки", heads)
	}
	if heads["main"] != tip1 {
		t.Fatalf("TrackingHeads[main] = %s, ожидался %s", heads["main"], tip1)
	}
	if heads["feature"] != tip2 {
		t.Fatalf("TrackingHeads[feature] = %s, ожидался %s", heads["feature"], tip2)
	}
}

func TestFetchPruneKeepsBaseline(t *testing.T) {
	r, remote, tips := setupRepoWithRemote(t)
	// baseline для main (должна пережить prune: refs/sync вне refspec remote)
	if err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{
		{Ref: "refs/sync/baseline/up/heads/main", New: tips["main"]},
	}); err != nil {
		t.Fatal(err)
	}

	// ветка исчезает на удалённике
	gittest.DeleteBranch(t, remote, "feature")
	if err := r.Fetch(context.Background(), "up"); err != nil {
		t.Fatalf("Fetch с prune: %v", err)
	}
	heads, err := r.TrackingHeads(context.Background(), "up")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := heads["feature"]; ok {
		t.Fatalf("--prune не удалил tracking-ref ветки feature: %v", heads)
	}
	if _, ok := heads["main"]; !ok {
		t.Fatalf("main исчезла из tracking: %v", heads)
	}
	// baseline refs/sync/... не затрагивается prune (§4.3)
	base, err := r.Baselines(context.Background(), "up")
	if err != nil {
		t.Fatal(err)
	}
	if base["main"] != tips["main"] {
		t.Fatalf("baseline main = %v, ожидался %s (prune не должен трогать refs/sync)", base, tips["main"])
	}
}

func TestFetchNoTags(t *testing.T) {
	r := newTestRepo(t)
	remote := gittest.NewRemote(t, "up")
	gittest.Seed(t, remote, "main", "c1")
	gittest.Tag(t, remote, "v1", true)
	gittest.Tag(t, remote, "lw", false)
	if err := r.EnsureRemote("up", remote); err != nil {
		t.Fatal(err)
	}
	if err := r.Fetch(context.Background(), "up"); err != nil {
		t.Fatal(err)
	}
	tags, err := r.Tags(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 0 {
		t.Fatalf("авто-follow тегов отключён, но в refs/tags что-то есть: %v", tags)
	}
}

func TestFetchError(t *testing.T) {
	r := newTestRepo(t)
	remote := gittest.NewRemote(t, "up")
	if err := r.EnsureRemote("up", remote); err != nil {
		t.Fatal(err)
	}
	// «удалённик» исчез
	if err := os.RemoveAll(remote); err != nil {
		t.Fatal(err)
	}
	err := r.Fetch(context.Background(), "up")
	if err == nil {
		t.Fatal("ожидалась ошибка fetch")
	}
	if !strings.Contains(err.Error(), "git fetch up") {
		t.Fatalf("ошибка без контекста команды: %v", err)
	}
}

func TestFetchTimeout(t *testing.T) {
	r, _, _ := setupRepoWithRemote(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Nanosecond)
	defer cancel()
	err := r.Fetch(ctx, "up")
	if err == nil {
		t.Fatal("ожидалась ошибка таймаута")
	}
	if !strings.Contains(err.Error(), "таймаут") {
		t.Fatalf("ошибка без пометки «таймаут»: %v", err)
	}
}

func TestFetchContextCanceled(t *testing.T) {
	r, _, _ := setupRepoWithRemote(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := r.Fetch(ctx, "up")
	if err == nil {
		t.Fatal("ожидалась ошибка отмены контекста")
	}
	if !strings.Contains(err.Error(), "отмена") {
		t.Fatalf("ошибка без пометки «отмена контекста»: %v", err)
	}
}

func TestFetchBadRemoteName(t *testing.T) {
	r := newTestRepo(t)
	if err := r.Fetch(context.Background(), "нет такого"); err == nil {
		t.Fatal("ожидалась ошибка валидации имени remote")
	}
}
