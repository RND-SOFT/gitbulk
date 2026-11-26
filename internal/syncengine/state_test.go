package syncengine

import (
	"context"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// TestClassifyBranch — таблица всех состояний §8 (включая ABSENT и UNKNOWN).
func TestClassifyBranch(t *testing.T) {
	tests := []struct {
		name        string
		fetchOK     bool
		hasTracking bool
		hasBaseline bool
		tracking    gitapi.Hash
		baseline    gitapi.Hash
		want        BranchState
	}{
		// §8.1 UNCHANGED
		{"unchanged", true, true, true, "C1", "C1", StateUnchanged},
		// §8.2 MODIFIED
		{"modified", true, true, true, "C2", "C1", StateModified},
		// §8.3 CREATED
		{"created", true, true, false, "C1", "", StateCreated},
		// §8.4 DELETED
		{"deleted", true, false, true, "", "C1", StateDeleted},
		// ревью B1 ABSENT: нет ни ветки, ни baseline
		{"absent", true, false, false, "", "", StateAbsent},
		// §8.5 UNKNOWN: failed fetch перевозит всё в UNKNOWN — даже при
		// наличии tracking/baseline данных
		{"unknown_fetch_failed", false, true, true, "C1", "C1", StateUnknown},
		{"unknown_no_refs", false, false, false, "", "", StateUnknown},
		{"unknown_baseline_only", false, false, true, "", "C1", StateUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := classifyBranch(tt.fetchOK, tt.hasTracking, tt.hasBaseline, tt.tracking, tt.baseline)
			if got != tt.want {
				t.Fatalf("classifyBranch(%v,%v,%v) = %s, ожидалось %s",
					tt.fetchOK, tt.hasTracking, tt.hasBaseline, got, tt.want)
			}
		})
	}
}

// TestLoadSnapshot — сбор множества веток (§7) и классификация (§8):
// heads ∪ tracking[OK] ∪ baselines[ALL]; tracking failed-remote НЕ читается.
func TestLoadSnapshot(t *testing.T) {
	f := newFake()
	// Локальные ветки: main (совпадает с baseline beta), orphan (только локально).
	f.heads["main"] = "B1"
	f.heads["orphan"] = "O1"

	// alpha — fetch OK: main изменился (MODIFIED), feature новая (CREATED).
	f.setTracking("alpha", map[string]gitapi.Hash{"main": "A2", "feature": "F1"})
	f.setBaseline("alpha", map[string]gitapi.Hash{"main": "B1"})

	// beta — fetch OK: main на baseline, ветки feature нет (ABSENT).
	f.setTracking("beta", map[string]gitapi.Hash{"main": "B1"})
	f.setBaseline("beta", map[string]gitapi.Hash{"main": "B1"})

	// gamma — fetch ПРОВАЛИЛСЯ: tracking не задаём (и читать его нельзя),
	// но baseline есть: ветка main числится синхронизированной.
	f.setBaseline("gamma", map[string]gitapi.Hash{"main": "B1"})

	snap, err := loadSnapshot(context.Background(), f, []string{"alpha", "beta", "gamma"},
		map[string]bool{"alpha": true, "beta": true, "gamma": false})
	if err != nil {
		t.Fatalf("loadSnapshot: %v", err)
	}

	// §6.1/K2: tracking читается только у OK-remote.
	if !containsString(f.trackingReads, "alpha") || !containsString(f.trackingReads, "beta") {
		t.Fatalf("tracking OK-remote не прочитан: %v", f.trackingReads)
	}
	if containsString(f.trackingReads, "gamma") {
		t.Fatalf("tracking failed-remote прочитан (нарушение §6.1/K2): %v", f.trackingReads)
	}

	// §7: множество веток = heads ∪ tracking[OK] ∪ baselines[ALL].
	wantBranches := []string{"feature", "main", "orphan"}
	got := snap.branchNames()
	if !equalStrings(got, wantBranches) {
		t.Fatalf("ветки = %v, ожидались %v", got, wantBranches)
	}

	// Классификация по remote.
	type want struct {
		branch, remote string
		state          BranchState
	}
	wants := []want{
		{"main", "alpha", StateModified},
		{"main", "beta", StateUnchanged},
		{"main", "gamma", StateUnknown},
		{"feature", "alpha", StateCreated},
		{"feature", "beta", StateAbsent},
		{"feature", "gamma", StateUnknown},
		{"orphan", "alpha", StateAbsent},
		{"orphan", "beta", StateAbsent},
		{"orphan", "gamma", StateUnknown},
	}
	for _, w := range wants {
		if got := snap.Branches[w.branch].Remote[w.remote]; got != w.state {
			t.Errorf("ветка %s / remote %s: состояние %s, ожидалось %s", w.branch, w.remote, got, w.state)
		}
	}

	// Tips — только у OK-remote с существующей веткой.
	if snap.Branches["main"].Tips["alpha"] != "A2" || snap.Branches["main"].Tips["beta"] != "B1" {
		t.Errorf("tips main некорректны: %v", snap.Branches["main"].Tips)
	}
	if _, ok := snap.Branches["main"].Tips["gamma"]; ok {
		t.Errorf("tip failed-remote попал в Tips (§6.1)")
	}
	// Baselines читаются у ВСЕХ remote (§7).
	if snap.Branches["main"].Baselines["gamma"] != "B1" {
		t.Errorf("baseline gamma не прочитан: %v", snap.Branches["main"].Baselines)
	}
	// Локальные tips.
	if snap.Branches["main"].Local != "B1" {
		t.Errorf("локальный tip main = %s, ожидался B1", snap.Branches["main"].Local)
	}
	if snap.Branches["feature"].hasLocal() {
		t.Errorf("у feature не должно быть локальной ветки")
	}
	if snap.Branches["orphan"].Local != "O1" {
		t.Errorf("локальный tip orphan = %s", snap.Branches["orphan"].Local)
	}
}

// TestLoadSnapshotLocalError — ошибка чтения локальных refs критична (§15.4).
func TestLoadSnapshotLocalError(t *testing.T) {
	f := newFake()
	f.healthErr = nil
	// Heads() не может «падать» в моке — ошибку локального чтения эмулируем
	// через healthErr в engine-тестах; здесь проверяем лишь детерминизм
	// пустого снапшота.
	snap, err := loadSnapshot(context.Background(), f, nil, nil)
	if err != nil {
		t.Fatalf("loadSnapshot: %v", err)
	}
	if len(snap.Branches) != 0 {
		t.Fatalf("ожидался пустой снапшот, получено %d веток", len(snap.Branches))
	}
}

// ---- мелкие утилиты ----

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
