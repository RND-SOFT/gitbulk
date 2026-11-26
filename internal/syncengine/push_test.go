package syncengine

import (
	"context"
	"strings"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// TestPushNeverIntoDeletedRemote — ревью K1: в remote, где ветка удалена
// (DELETED, baseline существует), ветка НИКОГДА не отправляется.
func TestPushNeverIntoDeletedRemote(t *testing.T) {
	// Сценарий §10.1: удаление запрещено из-за неопубликованных коммитов —
	// ветка живёт обычной жизнью, beta (удаливший) не получает push.
	c, f := newTestCycle("alpha", "beta")
	bv := mkBV("main", "C2",
		map[string]BranchState{"alpha": StateUnchanged, "beta": StateDeleted},
		map[string]gitapi.Hash{"alpha": "C1"},
		map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"})
	// fresh alpha == C1, предок локального C2 → push допустим.
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.chain("C1", "C2")

	c.pushBranch(context.Background(), bv, "C2")

	if len(f.pushes) != 1 || f.pushes[0] != (pair{"alpha", "main"}) {
		t.Fatalf("pushes = %v, ожидался только alpha", f.pushes)
	}
	if hasRemote(f.pushes, "beta") {
		t.Fatalf("push в DELETED-remote beta выполнен (нарушение K1)")
	}
}

// TestPushSkipTrackingEqual — remote уже имеет состояние по fetch
// (pre-check даже не вызывается).
func TestPushSkipTrackingEqual(t *testing.T) {
	c, f := newTestCycle("alpha")
	bv := mkBV("main", "C1",
		map[string]BranchState{"alpha": StateUnchanged},
		map[string]gitapi.Hash{"alpha": "C1"},
		map[string]gitapi.Hash{"alpha": "C1"})
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.lsBranchErr[pair{"alpha", "main"}] = errBoom // pre-check не должен вызываться

	c.pushBranch(context.Background(), bv, "C1")
	if len(f.pushes) != 0 {
		t.Fatalf("pushes = %v, ожидался skip", f.pushes)
	}
}

// TestPushPreCheckError — транспортная ошибка pre-check блокирует ВЕСЬ
// remote на остаток шага 7 (§25.1, строка 1), остальные remote продолжают.
// (Для одиночной ветки пара и remote совпадают — см. многоветочный тест
// TestPushPreCheckErrorBlocksWholeRemote.)
func TestPushPreCheckError(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	bv := mkBV("main", "C2",
		map[string]BranchState{"alpha": StateModified, "beta": StateUnchanged},
		map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"},
		map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"})
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C1"})
	f.lsBranchErr[pair{"alpha", "main"}] = errBoom
	f.chain("C1", "C2")

	c.pushBranch(context.Background(), bv, "C2")

	if len(f.pushes) != 1 || f.pushes[0] != (pair{"beta", "main"}) {
		t.Fatalf("pushes = %v, ожидался только beta (alpha заблокирован)", f.pushes)
	}
	if n := issueCount(c.rep, stagePush); n != 1 {
		t.Fatalf("push-issues = %d, ожидался 1 (alpha)", n)
	}
	if c.rep.Issues[0].Remote != "alpha" || c.rep.Issues[0].Branch != "main" {
		t.Fatalf("issue = %+v", c.rep.Issues[0])
	}
}

// TestPushPreCheckErrorBlocksWholeRemote — §25.1 (строка 1): транспортная
// ошибка pre-check помечает remote недоступным до конца шага 7 — вторая
// ветка даже не пытается работать с этим remote (один issue на remote,
// а не по одному на каждую ветку).
func TestPushPreCheckErrorBlocksWholeRemote(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")

	// Ветка main: alpha MODIFIED, beta UNCHANGED, локально C2.
	bvMain := mkBV("main", "C2",
		map[string]BranchState{"alpha": StateModified, "beta": StateUnchanged},
		map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"},
		map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"})
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C1"})
	f.lsBranchErr[pair{"alpha", "main"}] = errBoom // транспортная ошибка alpha
	f.chain("C1", "C2")

	// Ветка dev: то же распределение — alpha уже должен быть заблокирован.
	bvDev := mkBV("dev", "D2",
		map[string]BranchState{"alpha": StateModified, "beta": StateUnchanged},
		map[string]gitapi.Hash{"alpha": "D1", "beta": "D1"},
		map[string]gitapi.Hash{"alpha": "D1", "beta": "D1"})
	f.setTracking("alpha", map[string]gitapi.Hash{"dev": "D1"})
	f.setTracking("beta", map[string]gitapi.Hash{"dev": "D1"})
	f.chain("D1", "D2")

	c.pushBranch(context.Background(), bvMain, "C2")
	c.pushBranch(context.Background(), bvDev, "D2")

	if hasRemote(f.pushes, "alpha") {
		t.Fatalf("push в заблокированный remote alpha: %v", f.pushes)
	}
	if len(f.pushes) != 2 || f.pushes[0] != (pair{"beta", "main"}) || f.pushes[1] != (pair{"beta", "dev"}) {
		t.Fatalf("pushes = %v, ожидались beta:main и beta:dev", f.pushes)
	}
	n := 0
	for _, iss := range c.rep.Issues {
		if iss.Remote == "alpha" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("issues по alpha = %d, ожидался 1 (remote блокируется целиком)", n)
	}
}

// TestPushCreateWhenFreshMissing — ветки на remote нет → push-создание.
func TestPushCreateWhenFreshMissing(t *testing.T) {
	c, f := newTestCycle("alpha")
	bv := mkBV("feature", "F1",
		map[string]BranchState{"alpha": StateAbsent},
		nil, // ветки нет и в tracking (новая ветка/новый remote)
		nil)
	f.setTracking("alpha", map[string]gitapi.Hash{})

	c.pushBranch(context.Background(), bv, "F1")
	if len(f.pushes) != 1 || f.pushes[0] != (pair{"alpha", "feature"}) {
		t.Fatalf("pushes = %v", f.pushes)
	}
	if c.rep.Counts.Pushes != 1 {
		t.Fatalf("Pushes = %d", c.rep.Counts.Pushes)
	}
}

// TestPushSkipWhenFreshEqualsTip — fresh tip совпадает с локальным.
func TestPushSkipWhenFreshEqualsTip(t *testing.T) {
	c, f := newTestCycle("alpha")
	bv := mkBV("main", "C2",
		map[string]BranchState{"alpha": StateModified},
		map[string]gitapi.Hash{"alpha": "C1"},
		map[string]gitapi.Hash{"alpha": "C1"})
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.lsHeads["alpha"] = map[string]gitapi.Hash{"main": "C2"} // свежий tip == локальному

	c.pushBranch(context.Background(), bv, "C2")
	if len(f.pushes) != 0 {
		t.Fatalf("pushes = %v, ожидался skip (fresh == localTip)", f.pushes)
	}
}

// TestPushDivergedAfterFetch — §11.1: fresh tip не предок локального →
// конкурентное изменение, push НЕ выполняется, пара блокируется.
func TestPushDivergedAfterFetch(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	bv := mkBV("main", "C2",
		map[string]BranchState{"alpha": StateUnchanged, "beta": StateUnchanged},
		map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"},
		map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"})
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C1"})
	// fresh alpha разошёлся (не предок C2), fresh beta — предок.
	f.lsHeads["alpha"] = map[string]gitapi.Hash{"main": "X9"}
	f.lsHeads["beta"] = map[string]gitapi.Hash{"main": "C1"}
	f.chain("C1", "C2")

	c.pushBranch(context.Background(), bv, "C2")

	if len(f.pushes) != 1 || f.pushes[0] != (pair{"beta", "main"}) {
		t.Fatalf("pushes = %v, ожидался только beta", f.pushes)
	}
	if n := issueCount(c.rep, stagePush); n != 1 {
		t.Fatalf("push-issues = %d", n)
	}
	if !strings.Contains(c.rep.Issues[0].Message, "конкурентное") {
		t.Fatalf("issue не о конкурентном изменении: %s", c.rep.Issues[0].Message)
	}
}

// TestPushErrorBlocksPair — §11.3, §25.1: ошибка push блокирует только пару
// (remote, ветка); ветка продолжает отправку в остальные remote.
func TestPushErrorBlocksPair(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	bv := mkBV("main", "C2",
		map[string]BranchState{"alpha": StateUnchanged, "beta": StateUnchanged},
		map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"},
		map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"})
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C1"})
	f.pushErr[pair{"alpha", "main"}] = errPush
	f.chain("C1", "C2")

	c.pushBranch(context.Background(), bv, "C2")

	if len(f.pushes) != 1 || f.pushes[0] != (pair{"beta", "main"}) {
		t.Fatalf("pushes = %v, ожидался только beta", f.pushes)
	}
	if n := issueCount(c.rep, stagePush); n != 1 {
		t.Fatalf("push-issues = %d", n)
	}
	if !strings.Contains(c.rep.Issues[0].Message, "отказ сервера") {
		t.Fatalf("issue без текста ошибки push: %s", c.rep.Issues[0].Message)
	}
}

// TestPushBehindRemote — fresh предок локального → обычный push (§11.1).
func TestPushBehindRemote(t *testing.T) {
	c, f := newTestCycle("alpha")
	bv := mkBV("main", "C2",
		map[string]BranchState{"alpha": StateUnchanged},
		map[string]gitapi.Hash{"alpha": "C1"},
		map[string]gitapi.Hash{"alpha": "C1"})
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.chain("C1", "C2")

	c.pushBranch(context.Background(), bv, "C2")
	if len(f.pushes) != 1 {
		t.Fatalf("pushes = %v", f.pushes)
	}
}

// ---- распространение удалений (§10) ----

// TestPropagateDelete — §10.1/§10.3: PushDelete в UNCHANGED-remote, локальная
// ветка удаляется с CAS, baseline СОХРАНЯЕТСЯ.
func TestPropagateDelete(t *testing.T) {
	c, f := newTestCycle("alpha", "beta")
	// alpha удалил ветку (tracking пуст, baseline есть); beta ещё держит.
	bv := mkBV("main", "C1",
		map[string]BranchState{"alpha": StateDeleted, "beta": StateUnchanged},
		map[string]gitapi.Hash{"beta": "C1"},
		map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"})
	f.setTracking("alpha", map[string]gitapi.Hash{})
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C1"})
	f.heads["main"] = "C1"

	c.propagateDelete(context.Background(), bv)

	if len(f.pushDeletes) != 1 || f.pushDeletes[0] != (pair{"beta", "main"}) {
		t.Fatalf("pushDeletes = %v, ожидалось удаление в beta", f.pushDeletes)
	}
	// Локальная ветка удалена с CAS.
	upds := f.headUpdates()
	if len(upds) != 1 || !upds[0].Delete || upds[0].Old != "C1" {
		t.Fatalf("headUpdates = %v, ожидалось CAS-удаление refs/heads/main", upds)
	}
	if _, ok := f.heads["main"]; ok {
		t.Fatalf("локальная ветка не удалена")
	}
	// §10.4: baseline сохранён.
	if f.baselines["alpha"]["main"] != "C1" || f.baselines["beta"]["main"] != "C1" {
		t.Fatalf("baseline удалён при распространении: %v", f.baselines)
	}
	if c.rep.Counts.PushDeletes != 1 || c.rep.Counts.Deleted != 1 {
		t.Fatalf("счётчики удаления: %+v", c.rep.Counts)
	}
}

// TestDeleteDeferredWhenDiverged — конкурентное изменение после
// fetch: удаление пары откладывается (расширение §11.1/K5 на удаления).
func TestDeleteDeferredWhenDiverged(t *testing.T) {
	c, f := newTestCycle("beta")
	bv := mkBV("main", "C1",
		map[string]BranchState{"beta": StateUnchanged},
		map[string]gitapi.Hash{"beta": "C1"},
		map[string]gitapi.Hash{"beta": "C1"})
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C1"})
	// После fetch в remote появился новый коммит.
	f.lsHeads["beta"] = map[string]gitapi.Hash{"main": "X9"}
	f.heads["main"] = "C1"

	c.propagateDelete(context.Background(), bv)

	if len(f.pushDeletes) != 0 {
		t.Fatalf("pushDeletes = %v, удаление должно быть отложено", f.pushDeletes)
	}
	// Локальная ветка удаляется (tip == baseline — публикации нет, история
	// сохраняется через baseline-refs, §10.4).
	if _, ok := f.heads["main"]; ok {
		t.Fatalf("локальная ветка должна быть удалена (§10.1)")
	}
	if f.baselines["beta"]["main"] != "C1" {
		t.Fatalf("baseline должен сохраниться")
	}
	if n := issueCount(c.rep, stageDelete); n != 1 {
		t.Fatalf("delete-issues = %d", n)
	}
}

// TestPropagateDeleteRemoteReject — отказ PushDelete: частичное удаление
// (§10.4), фиксируется issue; локальная ветка удаляется (tip == baseline,
// потерь нет).
func TestPropagateDeleteRemoteReject(t *testing.T) {
	c, f := newTestCycle("beta")
	bv := mkBV("main", "C1",
		map[string]BranchState{"beta": StateUnchanged},
		map[string]gitapi.Hash{"beta": "C1"},
		map[string]gitapi.Hash{"beta": "C1"})
	f.setTracking("beta", map[string]gitapi.Hash{"main": "C1"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "C1"})
	f.pushDeleteErr[pair{"beta", "main"}] = errPush
	f.heads["main"] = "C1"

	c.propagateDelete(context.Background(), bv)

	if n := issueCount(c.rep, stageDelete); n != 1 {
		t.Fatalf("delete-issues = %d, ожидался 1 (отказ beta)", n)
	}
	if _, ok := f.heads["main"]; ok {
		t.Fatalf("локальная ветка должна быть удалена (tip == baseline)")
	}
	if f.baselines["beta"]["main"] != "C1" {
		t.Fatalf("baseline должен сохраниться при частичном удалении (§10.4)")
	}
}

func hasRemote(pairs []pair, remote string) bool {
	for _, p := range pairs {
		if p[0] == remote {
			return true
		}
	}
	return false
}
