package gittest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFixedDateDeterministic(t *testing.T) {
	d0 := FixedDate(0)
	d60 := FixedDate(60)
	if !d60.Equal(d0.Add(time.Minute)) {
		t.Fatalf("FixedDate(60) = %v, ожидалось FixedDate(0)+1m = %v", d60, d0.Add(time.Minute))
	}
	if FixedDate(0) != FixedDate(0) {
		t.Fatal("FixedDate не детерминирован")
	}
}

func TestSeedEmptyAndExistingBranch(t *testing.T) {
	remote := NewRemote(t, "up")
	// первый коммит: ветки на remote нет → корневой коммит
	tip1 := Seed(t, remote, "main", "c1")
	if tip1 == "" {
		t.Fatal("пустой tip")
	}
	// второй коммит в ту же ветку
	tip2 := Seed(t, remote, "main", "c2")
	if tip1 == tip2 {
		t.Fatalf("tip не изменился после нового коммита: %s", tip1)
	}
	out := Run(t, remote, nil, "rev-parse", "refs/heads/main")
	if strings.TrimSpace(out) != string(tip2) {
		t.Fatalf("refs/heads/main = %s, ожидался %s", strings.TrimSpace(out), tip2)
	}
	// новая ветка создаётся от текущего HEAD клона → main в предках
	tipDev := Seed(t, remote, "dev", "d1")
	// (exit 0 = main является предком dev)
	Run(t, remote, nil, "merge-base", "--is-ancestor", string(tip2), string(tipDev))
	// контент растёт: в data.txt обе строки
	blob := Run(t, remote, nil, "cat-file", "blob", string(tipDev)+":data.txt")
	if !strings.Contains(blob, "line-") {
		t.Fatalf("data.txt без растущего контента:\n%s", blob)
	}
}

func TestSeedDivergentBranchesConflict(t *testing.T) {
	// расходящиеся ветки меняют один файл → предусловие тестов конфликтов
	remote := NewRemote(t, "up")
	Seed(t, remote, "main", "c1")
	tipA := Seed(t, remote, "branchA", "a1")
	tipB := Seed(t, remote, "branchB", "b1")
	// merge двух расходящихся веток обязан конфликтовать
	RunFail(t, remote, nil, "merge-tree", "--write-tree", string(tipA), string(tipB))
}

func TestTagAnnotatedAndLightweight(t *testing.T) {
	remote := NewRemote(t, "up")
	tip := Seed(t, remote, "main", "c1")
	Tag(t, remote, "ann", true)
	Tag(t, remote, "lw", false)

	lw := strings.TrimSpace(Run(t, remote, nil, "rev-parse", "refs/tags/lw"))
	ann := strings.TrimSpace(Run(t, remote, nil, "rev-parse", "refs/tags/ann"))
	if lw != string(tip) {
		t.Fatalf("лёгкий тег должен указывать на коммит: %s != %s", lw, tip)
	}
	if ann == string(tip) {
		t.Fatal("аннотированный тег должен быть отдельным объектом")
	}
	// теги запушены
	tags := Run(t, remote, nil, "ls-remote", "--tags", ".")
	if !strings.Contains(tags, "refs/tags/ann") || !strings.Contains(tags, "refs/tags/lw") {
		t.Fatalf("теги не запушены:\n%s", tags)
	}
}

func TestMoveTag(t *testing.T) {
	remote := NewRemote(t, "up")
	tip1 := Seed(t, remote, "main", "c1")
	tip2 := Seed(t, remote, "main", "c2")
	Tag(t, remote, "v1", true)
	before := strings.TrimSpace(Run(t, remote, nil, "rev-parse", "refs/tags/v1"))
	MoveTag(t, remote, "v1", string(tip1))
	after := strings.TrimSpace(Run(t, remote, nil, "rev-parse", "refs/tags/v1"))
	if after != string(tip1) || after == before {
		t.Fatalf("тег не перезаписан: before=%s after=%s tip1=%s", before, after, tip1)
	}
	if after == string(tip2) {
		t.Fatalf("тег должен указывать на %s, указывает на %s", tip1, after)
	}
}

func TestDeleteBranch(t *testing.T) {
	remote := NewRemote(t, "up")
	Seed(t, remote, "main", "c1")
	Seed(t, remote, "dev", "d1")
	DeleteBranch(t, remote, "dev")
	out := Run(t, remote, nil, "for-each-ref", "refs/heads/dev")
	if strings.TrimSpace(out) != "" {
		t.Fatalf("ветка dev не удалена: %s", out)
	}
	out = Run(t, remote, nil, "for-each-ref", "refs/heads/main")
	if strings.TrimSpace(out) == "" {
		t.Fatal("ветка main не должна удаляться")
	}
}

func TestRejectPushHook(t *testing.T) {
	remote := NewRemote(t, "up")
	Seed(t, remote, "main", "c1")
	RejectPushHook(t, remote)
	hook := filepath.Join(remote, "hooks", "pre-receive")
	st, err := os.Stat(hook)
	if err != nil {
		t.Fatalf("хук не создан: %v", err)
	}
	if st.Mode()&0o111 == 0 {
		t.Fatal("хук должен быть исполняемым")
	}
	// хук реально отклоняет push
	work := filepath.Join(t.TempDir(), "wd")
	Run(t, "", nil, "clone", remote, work)
	f := filepath.Join(work, "x.txt")
	if err := os.WriteFile(f, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	Run(t, work, nil, "add", "x.txt")
	Run(t, work, identityEnv, "commit", "-m", "x")
	out := RunFail(t, work, nil, "push", "origin", "HEAD:refs/heads/newb")
	if !strings.Contains(out, "hook declined") {
		t.Fatalf("push не отклонён хуком:\n%s", out)
	}
}

func TestDenyNonFastForwards(t *testing.T) {
	remote := NewRemote(t, "up")
	Seed(t, remote, "main", "c1")
	DenyNonFastForwards(t, remote)
	out := strings.TrimSpace(Run(t, remote, nil, "config", "--get", "receive.denyNonFastForwards"))
	if out != "true" {
		t.Fatalf("receive.denyNonFastForwards = %q, ожидалось true", out)
	}
}

func TestEnvIsolated(t *testing.T) {
	env := Env(t)
	m := map[string]string{}
	for _, kv := range env {
		if i := strings.IndexByte(kv, '='); i > 0 {
			m[kv[:i]] = kv[i+1:]
		}
	}
	if m["GIT_CONFIG_GLOBAL"] != "/dev/null" {
		t.Fatalf("GIT_CONFIG_GLOBAL = %q", m["GIT_CONFIG_GLOBAL"])
	}
	if m["GIT_CONFIG_SYSTEM"] != "/dev/null" {
		t.Fatalf("GIT_CONFIG_SYSTEM = %q", m["GIT_CONFIG_SYSTEM"])
	}
	if m["GIT_CONFIG_NOSYSTEM"] != "1" {
		t.Fatalf("GIT_CONFIG_NOSYSTEM = %q", m["GIT_CONFIG_NOSYSTEM"])
	}
	if m["GIT_TERMINAL_PROMPT"] != "0" {
		t.Fatalf("GIT_TERMINAL_PROMPT = %q", m["GIT_TERMINAL_PROMPT"])
	}
	if st, err := os.Stat(m["HOME"]); err != nil || !st.IsDir() {
		t.Fatalf("HOME = %q не является каталогом: %v", m["HOME"], err)
	}
	// дубликатов ключей нет
	seen := map[string]bool{}
	for _, kv := range env {
		k := kv
		if i := strings.IndexByte(kv, '='); i > 0 {
			k = kv[:i]
		}
		if seen[k] {
			t.Fatalf("дубликат переменной %q в Env", k)
		}
		seen[k] = true
	}
}

func TestSetEnvDate(t *testing.T) {
	when := FixedDate(42)
	SetEnvDate(t, when)
	work := filepath.Join(t.TempDir(), "wd")
	Run(t, "", nil, "init", work)
	f := filepath.Join(work, "x.txt")
	if err := os.WriteFile(f, []byte("x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	Run(t, work, nil, "add", "x.txt")
	Run(t, work, identityEnv, "commit", "-m", "x")
	out := Run(t, work, nil, "log", "-1", "--format=%aI")
	if strings.TrimSpace(out) != when.Format(time.RFC3339) {
		t.Fatalf("дата коммита = %q, ожидалась %q", strings.TrimSpace(out), when.Format(time.RFC3339))
	}
}
