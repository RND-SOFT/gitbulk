package syncengine

import (
	"context"
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// newTestCycle — цикл с моком и успешным fetch заданных remote
// (для точечных тестов шагов 6/7).
func newTestCycle(remotes ...string) (*cycle, *fakeRepo) {
	cfg := &config.SyncConfig{Local: config.LocalConfig{Path: "/tmp/fake-local.git"}, Remotes: testRemotes(remotes...)}
	c := newCycle(cfg, testLogger())
	f := newFake()
	c.repo = f
	c.ctx = context.Background()
	for _, r := range remotes {
		c.fetchOK[r] = true
	}
	return c, f
}

// TestIntegrateSkipNoChanges — идемпотентность §9.2: равные tips и
// уже включённые tips пропускаются без действий.
func TestIntegrateSkipNoChanges(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	bv := mkBV("main", "L1",
		map[string]BranchState{"alpha": StateUnchanged, "beta": StateModified},
		map[string]gitapi.Hash{"alpha": "L1", "beta": "R1"},
		nil)
	// tip alpha равен local; tip beta — уже предок local.
	f.chain("R1", "L1")

	tip, blocked := c.integrateBranch(context.Background(), bv)
	if blocked {
		t.Fatalf("ветка неожиданно заблокирована")
	}
	if tip != "L1" {
		t.Fatalf("tip = %s, ожидался L1", tip)
	}
	if len(f.refTxs) != 0 || len(f.commits) != 0 {
		t.Fatalf("ожидались нулевые действия, есть транзакции %v / коммиты %v", f.refTxs, f.commits)
	}
	if c.rep.Counts.Merges != 0 || c.rep.Counts.CreatedLocal != 0 || c.rep.Counts.Modified != 0 {
		t.Fatalf("счётчики не нулевые: %+v", c.rep.Counts)
	}
}

// TestIntegrateFastForward — §9.1.2: локальная ветка предок удалённой → ff,
// merge-коммит не создаётся.
func TestIntegrateFastForward(t *testing.T) {
	c, f := newTestCycle("alpha")
	bv := mkBV("main", "L1",
		map[string]BranchState{"alpha": StateModified},
		map[string]gitapi.Hash{"alpha": "R1"},
		map[string]gitapi.Hash{"alpha": "L1"})
	f.heads["main"] = "L1"
	f.chain("L1", "R1")

	tip, blocked := c.integrateBranch(context.Background(), bv)
	if blocked || tip != "R1" {
		t.Fatalf("tip=%s blocked=%v, ожидался ff до R1", tip, blocked)
	}
	if len(f.commits) != 0 {
		t.Fatalf("ff не должен создавать коммиты, созданы: %v", f.commits)
	}
	// CAS: Old = прежний локальный tip.
	upds := f.headUpdates()
	if len(upds) != 1 || upds[0].New != "R1" || upds[0].Old != "L1" {
		t.Fatalf("headUpdates = %v, ожидался ff-апдейт L1→R1", upds)
	}
	if f.heads["main"] != "R1" {
		t.Fatalf("локальная ветка не обновлена: %v", f.heads)
	}
	if c.rep.Counts.Merges != 1 || c.rep.Counts.Modified != 1 {
		t.Fatalf("счётчики ff: %+v", c.rep.Counts)
	}
}

// TestIntegrateMerge — §9.1.3: независимые изменения → merge-коммит с двумя
// родителями и фикссированным сообщением.
func TestIntegrateMerge(t *testing.T) {
	c, f := newTestCycle("alpha")
	bv := mkBV("main", "L1",
		map[string]BranchState{"alpha": StateModified},
		map[string]gitapi.Hash{"alpha": "R1"},
		map[string]gitapi.Hash{"alpha": "B0"})
	f.heads["main"] = "L1"
	f.base("L1", "R1", "B0")

	tip, blocked := c.integrateBranch(context.Background(), bv)
	if blocked {
		t.Fatalf("ветка заблокирована: %v", c.rep.Issues)
	}
	if tip != "M:L1+R1" {
		t.Fatalf("tip = %s, ожидался merge-коммит M:L1+R1", tip)
	}
	if len(f.commits) != 1 || f.commits[0] != "gitbulk: merge branch main from remote alpha" {
		t.Fatalf("коммиты = %v", f.commits)
	}
	if upds := f.headUpdates(); len(upds) != 1 || upds[0].Old != "L1" {
		t.Fatalf("merge должен обновить ветку с CAS: %v", upds)
	}
	if c.rep.Counts.Merges != 1 {
		t.Fatalf("Merges = %d", c.rep.Counts.Merges)
	}
}

// TestIntegrateMergeConflict — §9.3, §25.1: конфликт блокирует ветку,
// синхронизация ветки прекращается (break), участники перечислены в issue.
func TestIntegrateMergeConflict(t *testing.T) {
	c, f := newTestCycle("alpha", "beta", "gamma")
	// Локальное состояние уже содержит изменения beta (его tip — предок local).
	bv := mkBV("main", "L1",
		map[string]BranchState{"alpha": StateUnchanged, "beta": StateUnchanged, "gamma": StateModified},
		map[string]gitapi.Hash{"alpha": "L1", "beta": "B1", "gamma": "G1"},
		map[string]gitapi.Hash{"alpha": "B0", "beta": "B0", "gamma": "B0"})
	f.chain("B1", "L1")
	f.base("L1", "G1", "B0")
	f.mergeTree[[2]gitapi.Hash{"L1", "G1"}] = gitapi.MergeResult{Clean: false, ConflictInfo: "data.txt"}

	tip, blocked := c.integrateBranch(context.Background(), bv)
	if !blocked {
		t.Fatalf("ветка должна быть заблокирована")
	}
	if tip != "L1" {
		t.Fatalf("tip = %s (локальное состояние не должно меняться при конфликте)", tip)
	}
	if len(c.rep.Issues) != 1 {
		t.Fatalf("issues = %v", c.rep.Issues)
	}
	iss := c.rep.Issues[0]
	if iss.Stage != stageIntegrate || iss.Branch != "main" {
		t.Fatalf("issue = %+v", iss)
	}
	// §25.1: участники — gamma (конфликтная сторона) и beta (уже в local).
	for _, r := range []string{"gamma", "beta"} {
		if !strings.Contains(iss.Message, r) {
			t.Fatalf("issue не содержит участника %s: %s", r, iss.Message)
		}
	}
	if !strings.Contains(iss.Message, "data.txt") {
		t.Fatalf("issue не содержит диагностику конфликтов: %s", iss.Message)
	}
	// §9.3: конфликта достаточно — merge-коммитов быть не должно.
	if len(f.commits) != 0 {
		t.Fatalf("созданы коммиты при конфликте: %v", f.commits)
	}
}

// TestIntegrateUnrelated — §25.4: несвязанные истории блокируют ветку.
func TestIntegrateUnrelated(t *testing.T) {
	c, f := newTestCycle("alpha")
	bv := mkBV("main", "L1",
		map[string]BranchState{"alpha": StateModified},
		map[string]gitapi.Hash{"alpha": "R1"},
		map[string]gitapi.Hash{"alpha": "B0"})
	// mergeBase не задан → общей базы нет.

	tip, blocked := c.integrateBranch(context.Background(), bv)
	if !blocked {
		t.Fatalf("ветка должна быть заблокирована (UNRELATED_HISTORIES)")
	}
	if tip != "L1" {
		t.Fatalf("tip = %s", tip)
	}
	if len(c.rep.Issues) != 1 || !strings.Contains(c.rep.Issues[0].Message, "несвязанные истории") {
		t.Fatalf("issues = %v", c.rep.Issues)
	}
	if len(f.commits) != 0 {
		t.Fatalf("коммиты при UNRELATED: %v", f.commits)
	}
}

// TestIntegrateRecreateLocal — localMissing: ветка создаётся из первого
// (по имени) OK-remote, остальные интегрируются поверх.
func TestIntegrateRecreateLocal(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	bv := mkBV("main", "",
		map[string]BranchState{"alpha": StateCreated, "beta": StateCreated},
		map[string]gitapi.Hash{"alpha": "A1", "beta": "B1"},
		nil)
	f.base("A1", "B1", "B0")

	tip, blocked := c.integrateBranch(context.Background(), bv)
	if blocked {
		t.Fatalf("ветка заблокирована: %v", c.rep.Issues)
	}
	// Сначала создание из alpha, затем merge beta.
	if tip != "M:A1+B1" {
		t.Fatalf("tip = %s, ожидался merge A1+B1", tip)
	}
	upds := f.headUpdates()
	if len(upds) != 2 {
		t.Fatalf("ожидались 2 обновления ветки (create + merge), есть %v", upds)
	}
	if upds[0].New != "A1" || upds[0].Old != "" {
		t.Fatalf("первое обновление должно создавать ветку из alpha: %v", upds[0])
	}
	if upds[1].Old != "A1" {
		t.Fatalf("второе обновление — merge с CAS: %v", upds[1])
	}
	if c.rep.Counts.CreatedLocal != 1 {
		t.Fatalf("CreatedLocal = %d", c.rep.Counts.CreatedLocal)
	}
}

// TestIntegrateIdempotent — §16: повторная интеграция тех же данных не
// создаёт новых merge-коммитов.
func TestIntegrateIdempotent(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	f.base("A1", "B1", "B0")
	for run := 0; run < 2; run++ {
		// После первого прогона local = M:A1+B1; ancestry для идемпотентности.
		f.chain("A1", "M:A1+B1")
		f.chain("B1", "M:A1+B1")
		bv := mkBV("main", "M:A1+B1",
			map[string]BranchState{"alpha": StateModified, "beta": StateModified},
			map[string]gitapi.Hash{"alpha": "A1", "beta": "B1"},
			nil)
		tip, blocked := c.integrateBranch(context.Background(), bv)
		if blocked {
			t.Fatalf("прогон %d: ветка заблокирована", run)
		}
		if tip != "M:A1+B1" {
			t.Fatalf("прогон %d: tip = %s", run, tip)
		}
	}
	if len(f.commits) != 0 {
		t.Fatalf("созданы повторные merge-коммиты: %v", f.commits)
	}
}
