package gitapi_test

import (
	"context"
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

func TestPushCreatesBranch(t *testing.T) {
	r, _, tips := setupRepoWithRemote(t)
	if err := r.Push(context.Background(), "up", tips["main"], "release"); err != nil {
		t.Fatalf("Push: %v", err)
	}
	got, ok, err := r.LsRemoteBranch(context.Background(), "up", "release")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("ветка release не создана на remote")
	}
	if got != tips["main"] {
		t.Fatalf("release = %s, ожидался %s", got, tips["main"])
	}
}

func TestPushSameTipNoop(t *testing.T) {
	r, _, tips := setupRepoWithRemote(t)
	// push того же tip в существующую ветку — up-to-date, не ошибка
	if err := r.Push(context.Background(), "up", tips["main"], "main"); err != nil {
		t.Fatalf("Push того же tip: %v", err)
	}
	got, ok, err := r.LsRemoteBranch(context.Background(), "up", "main")
	if err != nil || !ok || got != tips["main"] {
		t.Fatalf("main = %s ok=%v err=%v, ожидался %s", got, ok, err, tips["main"])
	}
}

func TestPushRejectedByHook(t *testing.T) {
	r, remote, tips := setupRepoWithRemote(t)
	gittest.RejectPushHook(t, remote)
	err := r.Push(context.Background(), "up", tips["main"], "release2")
	if err == nil {
		t.Fatal("ожидался отказ push (pre-receive hook)")
	}
	if !strings.Contains(err.Error(), "hook declined") {
		t.Fatalf("ошибка должна содержать причину отказа (stderr):\n%v", err)
	}
	// ветка не создана
	if _, ok, _ := r.LsRemoteBranch(context.Background(), "up", "release2"); ok {
		t.Fatal("ветка release2 создана несмотря на отказ")
	}
}

func TestPushNonFastForwardRejected(t *testing.T) {
	r, remote, tips := setupRepoWithRemote(t)
	gittest.DenyNonFastForwards(t, remote)

	// remote продвигается вперёд, локальный tip «остаётся позади»
	gittest.Seed(t, remote, "main", "c2")
	// подтягиваем новые коммиты, чтобы push был честной «перемоткой назад»
	if err := r.Fetch(context.Background(), "up"); err != nil {
		t.Fatal(err)
	}
	err := r.Push(context.Background(), "up", tips["main"], "main")
	if err == nil {
		t.Fatal("ожидался отказ non-fast-forward")
	}
	lower := strings.ToLower(err.Error())
	if !strings.Contains(lower, "rejected") && !strings.Contains(lower, "non-fast-forward") {
		t.Fatalf("ошибка должна содержать признак отклонения:\n%v", err)
	}
}

func TestPushInvalidArgs(t *testing.T) {
	r, _, tips := setupRepoWithRemote(t)
	if err := r.Push(context.Background(), "up", "zzz", "main"); err == nil {
		t.Error("ожидалась ошибка валидации хэша")
	}
	if err := r.Push(context.Background(), "up", tips["main"], "плохая ветка"); err == nil {
		t.Error("ожидалась ошибка валидации имени ветки")
	}
	if err := r.Push(context.Background(), "нет", tips["main"], "main"); err == nil {
		t.Error("ожидалась ошибка валидации имени remote")
	}
}

func TestPushDelete(t *testing.T) {
	r, _, _ := setupRepoWithRemote(t)
	if err := r.PushDelete(context.Background(), "up", "feature"); err != nil {
		t.Fatalf("PushDelete: %v", err)
	}
	if _, ok, _ := r.LsRemoteBranch(context.Background(), "up", "feature"); ok {
		t.Fatal("ветка feature не удалена на remote")
	}
	// остальные ветки не тронуты
	if _, ok, _ := r.LsRemoteBranch(context.Background(), "up", "main"); !ok {
		t.Fatal("ветка main исчезла")
	}
}

func TestPushDeleteRejectedByHook(t *testing.T) {
	r, remote, _ := setupRepoWithRemote(t)
	gittest.RejectPushHook(t, remote)
	err := r.PushDelete(context.Background(), "up", "main")
	if err == nil {
		t.Fatal("ожидался отказ удаления (pre-receive hook)")
	}
	if !strings.Contains(err.Error(), "hook declined") {
		t.Fatalf("ошибка должна содержать причину отказа:\n%v", err)
	}
	if _, ok, _ := r.LsRemoteBranch(context.Background(), "up", "main"); !ok {
		t.Fatal("ветка main удалена несмотря на отказ")
	}
}

func TestPushDeleteInvalid(t *testing.T) {
	r, _, _ := setupRepoWithRemote(t)
	if err := r.PushDelete(context.Background(), "up", "плохая ветка"); err == nil {
		t.Error("ожидалась ошибка валидации имени ветки")
	}
	if err := r.PushDelete(context.Background(), "нет", "main"); err == nil {
		t.Error("ожидалась ошибка валидации имени remote")
	}
}

func TestPushTag(t *testing.T) {
	// тег с remote A распространяется в remote B (§13.2)
	r := newTestRepo(t)
	remoteA := gittest.NewRemote(t, "a")
	remoteB := gittest.NewRemote(t, "b")
	gittest.Seed(t, remoteA, "main", "c1")
	gittest.Tag(t, remoteA, "v1", true)
	if err := r.EnsureRemote("ra", remoteA); err != nil {
		t.Fatal(err)
	}
	if err := r.EnsureRemote("rb", remoteB); err != nil {
		t.Fatal(err)
	}
	// объекты + сам тег
	if err := r.Fetch(context.Background(), "ra"); err != nil {
		t.Fatal(err)
	}
	if err := r.FetchTag(context.Background(), "ra", "v1"); err != nil {
		t.Fatal(err)
	}
	if err := r.PushTag(context.Background(), "rb", "v1"); err != nil {
		t.Fatalf("PushTag: %v", err)
	}
	tags, err := r.LsRemoteTags(context.Background(), "rb")
	if err != nil {
		t.Fatal(err)
	}
	local, _ := r.Tags(context.Background())
	if tags["v1"] != local["v1"] {
		t.Fatalf("тег v1 на remote B = %s, ожидался локальный OID %s", tags["v1"], local["v1"])
	}
}

func TestPushTagRejectedByHook(t *testing.T) {
	r := newTestRepo(t)
	remoteA := gittest.NewRemote(t, "a")
	remoteB := gittest.NewRemote(t, "b")
	gittest.Seed(t, remoteA, "main", "c1")
	gittest.Tag(t, remoteA, "v1", true)
	r.EnsureRemote("ra", remoteA)
	r.EnsureRemote("rb", remoteB)
	gittest.RejectPushHook(t, remoteB)
	if err := r.Fetch(context.Background(), "ra"); err != nil {
		t.Fatal(err)
	}
	if err := r.FetchTag(context.Background(), "ra", "v1"); err != nil {
		t.Fatal(err)
	}
	err := r.PushTag(context.Background(), "rb", "v1")
	if err == nil {
		t.Fatal("ожидался отказ push тега (pre-receive hook)")
	}
	if !strings.Contains(err.Error(), "hook declined") {
		t.Fatalf("ошибка должна содержать причину отказа:\n%v", err)
	}
	// тег не появился на remote B
	if tags, _ := r.LsRemoteTags(context.Background(), "rb"); len(tags) != 0 {
		t.Fatalf("тег появился на remote B несмотря на отказ: %v", tags)
	}
}

func TestPushTagInvalid(t *testing.T) {
	r, _, _ := setupRepoWithRemote(t)
	if err := r.PushTag(context.Background(), "up", "плохой тег"); err == nil {
		t.Error("ожидалась ошибка валидации имени тега")
	}
	if err := r.PushTag(context.Background(), "нет", "v1"); err == nil {
		t.Error("ожидалась ошибка валидации имени remote")
	}
}
