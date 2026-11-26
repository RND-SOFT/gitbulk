package gitapi_test

import (
	"context"
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

func TestLsRemoteHeads(t *testing.T) {
	r, _, tips := setupRepoWithRemote(t)
	heads, err := r.LsRemoteHeads(context.Background(), "up")
	if err != nil {
		t.Fatalf("LsRemoteHeads: %v", err)
	}
	if len(heads) != 2 {
		t.Fatalf("LsRemoteHeads = %v, ожидалось 2 ветки", heads)
	}
	if heads["main"] != tips["main"] {
		t.Fatalf("LsRemoteHeads[main] = %s, ожидался %s", heads["main"], tips["main"])
	}
	if heads["feature"] != tips["feature"] {
		t.Fatalf("LsRemoteHeads[feature] = %s, ожидался %s", heads["feature"], tips["feature"])
	}
}

func TestLsRemoteBranchPresent(t *testing.T) {
	r, _, tips := setupRepoWithRemote(t)
	got, ok, err := r.LsRemoteBranch(context.Background(), "up", "main")
	if err != nil {
		t.Fatalf("LsRemoteBranch: %v", err)
	}
	if !ok {
		t.Fatal("ветка main существует: ok=false")
	}
	if got != tips["main"] {
		t.Fatalf("LsRemoteBranch(main) = %s, ожидался %s", got, tips["main"])
	}
}

func TestLsRemoteBranchAbsent(t *testing.T) {
	r, _, _ := setupRepoWithRemote(t)
	got, ok, err := r.LsRemoteBranch(context.Background(), "up", "ghost")
	if err != nil {
		t.Fatalf("отсутствие ветки — не ошибка: %v", err)
	}
	if ok {
		t.Fatalf("ветки ghost нет: ok=true, hash=%s", got)
	}
	if got != "" {
		t.Fatalf("got = %q, ожидалась пустая строка", got)
	}
}

func TestLsRemoteBranchBadName(t *testing.T) {
	r, _, _ := setupRepoWithRemote(t)
	if _, _, err := r.LsRemoteBranch(context.Background(), "up", "плохая ветка!"); err == nil {
		t.Fatal("ожидалась ошибка валидации имени ветки")
	}
}

func TestLsRemoteTags(t *testing.T) {
	r, remote, tips := setupRepoWithRemote(t)
	gittest.Tag(t, remote, "ann", true)
	gittest.Tag(t, remote, "lw", false)

	tags, err := r.LsRemoteTags(context.Background(), "up")
	if err != nil {
		t.Fatalf("LsRemoteTags: %v", err)
	}
	if len(tags) != 2 {
		t.Fatalf("LsRemoteTags = %v, ожидалось 2 тега", tags)
	}
	// лёгкий тег: OID == OID коммита tip
	if tags["lw"] != tips["main"] {
		t.Fatalf("лёгкий тег lw = %s, ожидался OID коммита %s", tags["lw"], tips["main"])
	}
	// аннотированный тег: OID — объект тега (НЕ пиленный коммит), ревью K3
	annOID := strings.TrimSpace(gittest.Run(t, remote, nil, "rev-parse", "refs/tags/ann"))
	if tags["ann"] != gitapi.Hash(annOID) {
		t.Fatalf("аннотированный тег ann = %s, ожидался OID тега %s", tags["ann"], annOID)
	}
	if tags["ann"] == tips["main"] {
		t.Fatal("OID аннотированного тега совпал с коммитом: получен пиленный OID")
	}
	// фантомного ключа "^{}" быть не должно
	for name := range tags {
		if strings.HasSuffix(name, "^{}") {
			t.Fatalf("фантомный peeled-ключ %q в результате: %v", name, tags)
		}
	}
}

func TestLsRemoteBadRemote(t *testing.T) {
	r := newTestRepo(t)
	// несуществующий remote — ошибка (ls-remote не может обратиться)
	if _, err := r.LsRemoteHeads(context.Background(), "ghost"); err == nil {
		t.Fatal("ожидалась ошибка ls-remote для ненастроенного remote")
	}
	if _, _, err := r.LsRemoteBranch(context.Background(), "ghost", "main"); err == nil {
		t.Fatal("ожидалась ошибка ls-remote для ненастроенного remote")
	}
	if _, err := r.LsRemoteTags(context.Background(), "ghost"); err == nil {
		t.Fatal("ожидалась ошибка ls-remote для ненастроенного remote")
	}
}
