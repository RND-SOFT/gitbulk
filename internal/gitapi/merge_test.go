package gitapi_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

// treeEntry — запись дерева для mktree (blob + имя файла).
type treeEntry struct {
	blob gitapi.Hash
	name string
}

// mkBlob создаёт blob-объект в репозитории r и возвращает его OID.
func mkBlob(t *testing.T, r *gitapi.Repo, content string) gitapi.Hash {
	t.Helper()
	out := gittest.RunStdin(t, r.Dir(), content, nil, "hash-object", "-w", "--stdin")
	return gitapi.Hash(strings.TrimSpace(out))
}

// mkTree создаёт tree-объект в репозитории r из записей entries.
func mkTree(t *testing.T, r *gitapi.Repo, entries ...treeEntry) gitapi.Hash {
	t.Helper()
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "100644 blob %s\t%s\n", e.blob, e.name)
	}
	out := gittest.RunStdin(t, r.Dir(), b.String(), nil, "mktree")
	return gitapi.Hash(strings.TrimSpace(out))
}

// mkCommit — обёртка над CommitTree с проверкой ошибки.
func mkCommit(t *testing.T, r *gitapi.Repo, tree gitapi.Hash, parents []gitapi.Hash, msg string) gitapi.Hash {
	t.Helper()
	h, err := r.CommitTree(context.Background(), tree, parents, msg)
	if err != nil {
		t.Fatalf("CommitTree(%s, %v, %q): %v", tree, parents, msg, err)
	}
	return h
}

// buildHistory создаёт в репозитории r историю:
//   - base: корневой коммит с base.txt;
//   - a, b: потомки base с НЕКОНФЛИКТУЮЩИМИ добавлениями (a.txt / b.txt);
//   - aConf, bConf: потомки base, меняющие base.txt по-разному (конфликт).
func buildHistory(t *testing.T, r *gitapi.Repo) (base, a, b, aConf, bConf gitapi.Hash) {
	t.Helper()
	blobBase := mkBlob(t, r, "base\n")
	treeBase := mkTree(t, r, treeEntry{blobBase, "base.txt"})
	base = mkCommit(t, r, treeBase, nil, "base")

	blobA := mkBlob(t, r, "A\n")
	treeA := mkTree(t, r, treeEntry{blobBase, "base.txt"}, treeEntry{blobA, "a.txt"})
	a = mkCommit(t, r, treeA, []gitapi.Hash{base}, "a")

	blobB := mkBlob(t, r, "B\n")
	treeB := mkTree(t, r, treeEntry{blobBase, "base.txt"}, treeEntry{blobB, "b.txt"})
	b = mkCommit(t, r, treeB, []gitapi.Hash{base}, "b")

	blobA1 := mkBlob(t, r, "A1\n")
	treeA1 := mkTree(t, r, treeEntry{blobA1, "base.txt"})
	aConf = mkCommit(t, r, treeA1, []gitapi.Hash{base}, "a-conflict")

	blobB1 := mkBlob(t, r, "B1\n")
	treeB1 := mkTree(t, r, treeEntry{blobB1, "base.txt"})
	bConf = mkCommit(t, r, treeB1, []gitapi.Hash{base}, "b-conflict")
	return
}

// treeOf возвращает дерево коммита c в репозитории r.
func treeOf(t *testing.T, r *gitapi.Repo, c gitapi.Hash) gitapi.Hash {
	t.Helper()
	out := gittest.Run(t, r.Dir(), nil, "rev-parse", string(c)+"^{tree}")
	return gitapi.Hash(strings.TrimSpace(out))
}

func TestMergeTreeClean(t *testing.T) {
	r := newTestRepo(t)
	base, a, b, _, _ := buildHistory(t, r)

	res, err := r.MergeTree(context.Background(), a, b)
	if err != nil {
		t.Fatalf("MergeTree: %v", err)
	}
	if !res.Clean {
		t.Fatalf("ожидался чистый merge: %+v", res)
	}
	// в результирующем дереве — файлы обеих сторон и базы
	ls := gittest.Run(t, r.Dir(), nil, "ls-tree", string(res.Tree))
	for _, name := range []string{"base.txt", "a.txt", "b.txt"} {
		if !strings.Contains(ls, name) {
			t.Fatalf("в дереве %s нет %s:\n%s", res.Tree, name, ls)
		}
	}

	// слияние коммита с его предком — чистое, дерево равно дереву коммита
	resAncestor, err := r.MergeTree(context.Background(), a, base)
	if err != nil {
		t.Fatalf("MergeTree(a, base): %v", err)
	}
	if !resAncestor.Clean {
		t.Fatalf("merge с предком должен быть чистым: %+v", resAncestor)
	}
	if resAncestor.Tree != treeOf(t, r, a) {
		t.Fatalf("дерево merge(a, base) = %s, ожидалось дерево коммита a = %s",
			resAncestor.Tree, treeOf(t, r, a))
	}
}

func TestMergeTreeSameCommit(t *testing.T) {
	r := newTestRepo(t)
	_, a, _, _, _ := buildHistory(t, r)
	res, err := r.MergeTree(context.Background(), a, a)
	if err != nil {
		t.Fatalf("MergeTree(a, a): %v", err)
	}
	if !res.Clean {
		t.Fatalf("merge коммита с самим собой должен быть чистым: %+v", res)
	}
	if res.Tree != treeOf(t, r, a) {
		t.Fatalf("дерево merge(a, a) = %s, ожидалось %s", res.Tree, treeOf(t, r, a))
	}
}

func TestMergeTreeConflict(t *testing.T) {
	r := newTestRepo(t)
	_, _, _, aConf, bConf := buildHistory(t, r)

	res, err := r.MergeTree(context.Background(), aConf, bConf)
	if err != nil {
		// Настоящий merge-конфликт (exit 1) — НЕ ошибка уровня gitapi
		t.Fatalf("merge-конфликт не должен быть ошибкой: %v", err)
	}
	if res.Clean {
		t.Fatalf("ожидался конфликт: %+v", res)
	}
	if res.Tree != "" {
		t.Fatalf("«best effort» дерево не должно возвращаться: %s", res.Tree)
	}
	if !strings.Contains(res.ConflictInfo, "base.txt") {
		t.Fatalf("ConflictInfo без конфликтного файла: %q", res.ConflictInfo)
	}
}

func TestMergeTreeMissingObject(t *testing.T) {
	r := newTestRepo(t)
	_, a, _, _, _ := buildHistory(t, r)
	// синтаксически корректный, но отсутствующий в репозитории хэш:
	// exit 1 с пустым stdout — ошибка, а не конфликт
	fake := gitapi.Hash(strings.Repeat("1", 40))
	if _, err := r.MergeTree(context.Background(), a, fake); err == nil {
		t.Fatal("ожидалась ошибка: объект отсутствует")
	}
}

func TestMergeTreeBadHash(t *testing.T) {
	r := newTestRepo(t)
	if _, err := r.MergeTree(context.Background(), "zzz", "xxx"); err == nil {
		t.Fatal("ожидалась ошибка валидации хэшей")
	}
}

func TestMergeBaseCommon(t *testing.T) {
	r := newTestRepo(t)
	base, a, b, _, _ := buildHistory(t, r)
	got, ok, err := r.MergeBase(context.Background(), a, b)
	if err != nil {
		t.Fatalf("MergeBase: %v", err)
	}
	if !ok {
		t.Fatal("у a и b есть общая база: ok=false")
	}
	if got != base {
		t.Fatalf("MergeBase(a, b) = %s, ожидался %s", got, base)
	}
	// коммит с самим собой
	got, ok, err = r.MergeBase(context.Background(), a, a)
	if err != nil || !ok || got != a {
		t.Fatalf("MergeBase(a, a) = %s ok=%v err=%v, ожидался %s true nil", got, ok, err, a)
	}
}

func TestMergeBaseNoCommon(t *testing.T) {
	r := newTestRepo(t)
	// два независимых корневых коммита — несвязанные истории (§25.4)
	blobX := mkBlob(t, r, "x\n")
	rootX := mkCommit(t, r, mkTree(t, r, treeEntry{blobX, "x.txt"}), nil, "root-x")
	blobY := mkBlob(t, r, "y\n")
	rootY := mkCommit(t, r, mkTree(t, r, treeEntry{blobY, "y.txt"}), nil, "root-y")

	got, ok, err := r.MergeBase(context.Background(), rootX, rootY)
	if err != nil {
		// «нет общей базы» — не ошибка
		t.Fatalf("несвязанные истории не ошибка: %v", err)
	}
	if ok {
		t.Fatalf("ожидалось ok=false, получено ok=true, base=%s", got)
	}
}

func TestIsAncestor(t *testing.T) {
	r := newTestRepo(t)
	base, a, b, _, _ := buildHistory(t, r)

	for _, tc := range []struct {
		a, b   gitapi.Hash
		expect bool
	}{
		{base, a, true},  // base — предок a
		{base, b, true},  // base — предок b
		{a, b, false},    // a и b — сиблинги
		{b, a, false},    // a и b — сиблинги
		{a, a, true},     // коммит — предок самого себя
		{a, base, false}, // потомок не предок родителя
	} {
		got, err := r.IsAncestor(context.Background(), tc.a, tc.b)
		if err != nil {
			t.Fatalf("IsAncestor(%s, %s): %v", tc.a, tc.b, err)
		}
		if got != tc.expect {
			t.Fatalf("IsAncestor(%s, %s) = %v, ожидалось %v", tc.a, tc.b, got, tc.expect)
		}
	}
}

func TestCommitTree(t *testing.T) {
	r := newTestRepo(t)
	base, a, b, _, _ := buildHistory(t, r)

	// merge-коммит с двумя родителями
	c := mkCommit(t, r, treeOf(t, r, a), []gitapi.Hash{a, b}, "merge msg")
	body := gittest.Run(t, r.Dir(), nil, "cat-file", "commit", string(c))
	for _, want := range []string{
		"author gitbulk <gitbulk@localhost>",
		"committer gitbulk <gitbulk@localhost>",
		"parent " + string(a),
		"parent " + string(b),
		"\n\nmerge msg",
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("в коммите %s нет %q:\n%s", c, want, body)
		}
	}

	// обычный коммит с одним родителем
	c1 := mkCommit(t, r, treeOf(t, r, a), []gitapi.Hash{a}, "single parent")
	body1 := gittest.Run(t, r.Dir(), nil, "cat-file", "commit", string(c1))
	if !strings.Contains(body1, "parent "+string(a)) {
		t.Fatalf("в коммите %s нет родителя:\n%s", c1, body1)
	}

	// корневой коммит без родителей
	c0 := mkCommit(t, r, treeOf(t, r, base), nil, "root msg")
	body0 := gittest.Run(t, r.Dir(), nil, "cat-file", "commit", string(c0))
	if strings.Contains(body0, "parent") {
		t.Fatalf("в корневом коммите %s не должно быть parent:\n%s", c0, body0)
	}
	if !strings.Contains(body0, "root msg") {
		t.Fatalf("в коммите %s нет сообщения:\n%s", c0, body0)
	}
	// a — потомок base (структура buildHistory)
	if ok, err := r.IsAncestor(context.Background(), base, a); err != nil || !ok {
		t.Fatalf("IsAncestor(base, a) = %v err=%v, ожидалось true", ok, err)
	}
}

func TestCommitTreeInvalid(t *testing.T) {
	r := newTestRepo(t)
	_, a, _, _, _ := buildHistory(t, r)
	if _, err := r.CommitTree(context.Background(), "not-a-hash", nil, "m"); err == nil {
		t.Fatal("ожидалась ошибка валидации дерева")
	}
	if _, err := r.CommitTree(context.Background(), treeOf(t, r, a), []gitapi.Hash{"bad"}, "m"); err == nil {
		t.Fatal("ожидалась ошибка валидации родителя")
	}
}
