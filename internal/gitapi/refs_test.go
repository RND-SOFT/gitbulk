package gitapi_test

import (
	"context"
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

func TestUpdateRefsBatchAndReaders(t *testing.T) {
	r, _, tips := setupRepoWithRemote(t)
	err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{
		{Ref: "refs/heads/main", New: tips["main"]},
		{Ref: "refs/sync/baseline/up/heads/main", New: tips["main"]},
	})
	if err != nil {
		t.Fatalf("UpdateRefs: %v", err)
	}
	heads, err := r.Heads(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if heads["main"] != tips["main"] {
		t.Fatalf("Heads[main] = %s, ожидался %s", heads["main"], tips["main"])
	}
	// служебная цель HEAD живёт вне refs/heads — в Heads не попадает,
	// даже если она физически создана
	if _, ok := heads["service-head"]; ok {
		t.Fatalf("служебный ref попал в Heads: %v", heads)
	}
	base, err := r.Baselines(context.Background(), "up")
	if err != nil {
		t.Fatal(err)
	}
	if base["main"] != tips["main"] {
		t.Fatalf("Baselines[main] = %s, ожидался %s", base["main"], tips["main"])
	}
	// TrackingHeads для remote без данных — пустой map, не ошибка
	tr, err := r.TrackingHeads(context.Background(), "ghost")
	if err != nil {
		t.Fatal(err)
	}
	if len(tr) != 0 {
		t.Fatalf("TrackingHeads(ghost) = %v, ожидалось пусто", tr)
	}
}

func TestUpdateRefsUpdateExisting(t *testing.T) {
	r, _, tips := setupRepoWithRemote(t)
	// применяем, затем обновляем с корректным CAS
	if err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{
		{Ref: "refs/heads/main", New: tips["main"]},
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{
		{Ref: "refs/heads/main", New: tips["feature"], Old: tips["main"]},
	}); err != nil {
		t.Fatalf("UpdateRefs с корректным Old: %v", err)
	}
	heads, _ := r.Heads(context.Background())
	if heads["main"] != tips["feature"] {
		t.Fatalf("Heads[main] = %s, ожидался %s", heads["main"], tips["feature"])
	}
}

func TestUpdateRefsCASFailureAtomic(t *testing.T) {
	r, remote, tips := setupRepoWithRemote(t)
	if err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{
		{Ref: "refs/heads/main", New: tips["main"]},
	}); err != nil {
		t.Fatal(err)
	}
	// «чужой» Old: новый коммит на удалённике
	foreign := gittest.Seed(t, remote, "main", "c2")

	err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{
		{Ref: "refs/heads/extra", New: tips["feature"]},              // должен откатиться
		{Ref: "refs/heads/main", New: tips["feature"], Old: foreign}, // CAS-несовпадение
	})
	if err == nil {
		t.Fatal("ожидалась ошибка CAS-несовпадения")
	}
	if !strings.Contains(err.Error(), "update-ref") {
		t.Fatalf("ошибка без контекста команды: %v", err)
	}
	// АТОМАРНОСТЬ (§25.6): ничего из транзакции не применено
	heads, _ := r.Heads(context.Background())
	if _, ok := heads["extra"]; ok {
		t.Fatalf("refs/heads/extra создан несмотря на сбой транзакции: %v", heads)
	}
	if heads["main"] != tips["main"] {
		t.Fatalf("refs/heads/main изменён несмотря на сбой транзакции: %s != %s",
			heads["main"], tips["main"])
	}
}

func TestUpdateRefsDelete(t *testing.T) {
	r, _, tips := setupRepoWithRemote(t)
	if err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{
		{Ref: "refs/heads/main", New: tips["main"]},
	}); err != nil {
		t.Fatal(err)
	}

	// CAS-удаление с неверным Old — сбой, ref остаётся
	err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{
		{Ref: "refs/heads/main", Delete: true, Old: tips["feature"]},
	})
	if err == nil {
		t.Fatal("ожидалась ошибка CAS-удаления")
	}
	heads, _ := r.Heads(context.Background())
	if _, ok := heads["main"]; !ok {
		t.Fatal("refs/heads/main удалён несмотря на сбой CAS")
	}

	// CAS-удаление с верным Old
	if err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{
		{Ref: "refs/heads/main", Delete: true, Old: tips["main"]},
	}); err != nil {
		t.Fatalf("CAS-удаление с верным Old: %v", err)
	}
	heads, _ = r.Heads(context.Background())
	if _, ok := heads["main"]; ok {
		t.Fatalf("refs/heads/main не удалён: %v", heads)
	}
}

func TestUpdateRefsDeleteNoOld(t *testing.T) {
	r, _, tips := setupRepoWithRemote(t)
	if err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{
		{Ref: "refs/heads/tmp", New: tips["main"]},
	}); err != nil {
		t.Fatal(err)
	}
	// удаление без CAS
	if err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{
		{Ref: "refs/heads/tmp", Delete: true},
	}); err != nil {
		t.Fatalf("удаление без Old: %v", err)
	}
	heads, _ := r.Heads(context.Background())
	if _, ok := heads["tmp"]; ok {
		t.Fatalf("refs/heads/tmp не удалён: %v", heads)
	}
}

func TestUpdateRefsEmptyNoOp(t *testing.T) {
	r, _, _ := setupRepoWithRemote(t)
	if err := r.UpdateRefs(context.Background(), nil); err != nil {
		t.Fatalf("пустая транзакция должна быть no-op: %v", err)
	}
	if err := r.UpdateRefs(context.Background(), []gitapi.RefUpdate{}); err != nil {
		t.Fatalf("пустая транзакция должна быть no-op: %v", err)
	}
}

func TestUpdateRefsInvalidInput(t *testing.T) {
	r, _, tips := setupRepoWithRemote(t)
	cases := []struct {
		name    string
		updates []gitapi.RefUpdate
	}{
		{"ref без refs/", []gitapi.RefUpdate{{Ref: "heads/main", New: tips["main"]}}},
		{"плохой New", []gitapi.RefUpdate{{Ref: "refs/heads/x", New: "zzz"}}},
		{"плохой Old", []gitapi.RefUpdate{{Ref: "refs/heads/x", New: tips["main"], Old: "not-a-hash"}}},
		{"Delete вместе с New", []gitapi.RefUpdate{{Ref: "refs/heads/x", New: tips["main"], Delete: true}}},
	}
	for _, c := range cases {
		if err := r.UpdateRefs(context.Background(), c.updates); err == nil {
			t.Errorf("%s: ожидалась ошибка валидации", c.name)
		}
	}
	// после всех отказов refs/heads пуст
	heads, _ := r.Heads(context.Background())
	if len(heads) != 0 {
		t.Fatalf("в refs/heads ничего не должно быть применено: %v", heads)
	}
}

func TestFetchTagCreatesLocalTag(t *testing.T) {
	r, remote, _ := setupRepoWithRemote(t)
	gittest.Tag(t, remote, "v1", true)
	if err := r.FetchTag(context.Background(), "up", "v1"); err != nil {
		t.Fatalf("FetchTag: %v", err)
	}
	tags, err := r.Tags(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// локальный тег — тот же OID объекта тега (не пиленный)
	want := strings.TrimSpace(gittest.Run(t, remote, nil, "rev-parse", "refs/tags/v1"))
	if tags["v1"] != gitapi.Hash(want) {
		t.Fatalf("Tags[v1] = %s, ожидался %s", tags["v1"], want)
	}
}

func TestFetchTagClobberRejected(t *testing.T) {
	r, remote, tips := setupRepoWithRemote(t)
	gittest.Tag(t, remote, "v1", true)
	if err := r.FetchTag(context.Background(), "up", "v1"); err != nil {
		t.Fatal(err)
	}
	before, _ := r.Tags(context.Background())

	// тег перезаписали на удалённике (аннотированный → лёгкий на другом OID)
	gittest.MoveTag(t, remote, "v1", string(tips["feature"]))

	// повторный fetch БЕЗ force должен отклонить перезапись (§13.4)
	err := r.FetchTag(context.Background(), "up", "v1")
	if err == nil {
		t.Fatal("ожидался отказ: локальный тег отличается от удалённого")
	}
	if !strings.Contains(err.Error(), "fetch") {
		t.Fatalf("ошибка без контекста команды: %v", err)
	}
	// локальный тег не перезаписан
	after, _ := r.Tags(context.Background())
	if after["v1"] != before["v1"] {
		t.Fatalf("локальный тег перезаписан: %s != %s", after["v1"], before["v1"])
	}
}

func TestFetchTagBadName(t *testing.T) {
	r, _, _ := setupRepoWithRemote(t)
	if err := r.FetchTag(context.Background(), "up", "плохий тег"); err == nil {
		t.Fatal("ожидалась ошибка валидации имени тега")
	}
	if err := r.FetchTag(context.Background(), "нет", "v1"); err == nil {
		t.Fatal("ожидалась ошибка валидации имени remote")
	}
}
