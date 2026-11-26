package syncengine

import (
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// mkBV — сборка branchView для табличных тестов решений.
// states: remote → состояние; tips: remote → tip; bases: remote → baseline.
func mkBV(name string, local gitapi.Hash, states map[string]BranchState,
	tips, bases map[string]gitapi.Hash) *branchView {
	if tips == nil {
		tips = map[string]gitapi.Hash{}
	}
	if bases == nil {
		bases = map[string]gitapi.Hash{}
	}
	return &branchView{Name: name, Local: local, Remote: states, Tips: tips, Baselines: bases}
}

// TestDecideBranch — таблица решений шага 5 (§8, §10, §25.2, §25.3).
func TestDecideBranch(t *testing.T) {
	tests := []struct {
		name string
		bv   *branchView
		want decisionKind
	}{
		{
			// §10.2: удаление одновременно с изменением — конфликт удаления.
			name: "конфликт_удаления",
			bv: mkBV("main", "C2",
				map[string]BranchState{"alpha": StateDeleted, "beta": StateModified},
				map[string]gitapi.Hash{"beta": "C2"},
				map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"}),
			want: decisionDeleteConflict,
		},
		{
			// §25.2: удаление при UNKNOWN-remote отложено целиком.
			name: "отложенное_удаление",
			bv: mkBV("main", "C1",
				map[string]BranchState{"alpha": StateUnknown, "beta": StateDeleted},
				nil,
				map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"}),
			want: decisionDeferredDelete,
		},
		{
			// §10.1: у локальной ветки есть неопубликованные коммиты —
			// удаление запрещено, ветка живёт обычной жизнью.
			name: "удаление_запрещено_неопубликованные",
			bv: mkBV("main", "C2",
				map[string]BranchState{"alpha": StateDeleted, "beta": StateUnchanged},
				map[string]gitapi.Hash{"beta": "C1"},
				map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"}),
			want: decisionIntegrate,
		},
		{
			// §10.1/§10.3: чистое удаление — распространение.
			name: "распространение_удаления",
			bv: mkBV("main", "C1",
				map[string]BranchState{"alpha": StateDeleted, "beta": StateUnchanged},
				map[string]gitapi.Hash{"beta": "C1"},
				map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"}),
			want: decisionPropagateDelete,
		},
		{
			// Вариант с отсутствующей локальной веткой: прошлый цикл уже
			// удалил локально, удаление продолжает распространяться.
			name: "распространение_без_локальной",
			bv: mkBV("main", "",
				map[string]BranchState{"alpha": StateDeleted, "beta": StateUnchanged},
				map[string]gitapi.Hash{"beta": "C1"},
				map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"}),
			want: decisionPropagateDelete,
		},
		{
			// Ветка удалена ВЕЗДЕ (удаление уже распространено) —
			// финализация по baselines после верификации.
			name: "завершение_удаления_везде",
			bv: mkBV("main", "",
				map[string]BranchState{"alpha": StateDeleted, "beta": StateDeleted},
				nil,
				map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"}),
			want: decisionPropagateDelete, // нет целей для PushDelete → только финализация в шаге 9
		},
		{
			// §25.3-B: ветки нет локально, но есть у remote (baseline удалён
			// или отсутствует) — пересоздание + обычная интеграция.
			name: "пересоздание_локальной",
			bv: mkBV("feature", "",
				map[string]BranchState{"alpha": StateCreated, "beta": StateAbsent},
				map[string]gitapi.Hash{"alpha": "F1"},
				nil),
			want: decisionIntegrate,
		},
		{
			// Шаг 5.3: localMissing и ветки нет ни в одном OK-remote,
			// baseline остался — финализация удаления.
			name: "финализация_по_baselines",
			bv: mkBV("main", "",
				map[string]BranchState{"alpha": StateAbsent, "gamma": StateUnknown},
				nil,
				map[string]gitapi.Hash{"gamma": "C1"}),
			want: decisionFinalizeDelete,
		},
		{
			// Обычная жизнь: локальная ветка + изменение у remote.
			name: "обычная_интеграция_modified",
			bv: mkBV("main", "C1",
				map[string]BranchState{"alpha": StateModified, "beta": StateUnchanged},
				map[string]gitapi.Hash{"alpha": "C2", "beta": "C1"},
				map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"}),
			want: decisionIntegrate,
		},
		{
			// Стабильное состояние: всё UNCHANGED, локальный tip == baseline.
			name: "стабильное_состояние",
			bv: mkBV("main", "C1",
				map[string]BranchState{"alpha": StateUnchanged, "beta": StateUnchanged},
				map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"},
				map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"}),
			want: decisionIntegrate,
		},
		{
			// Ревью K1.2: UNKNOWN НЕ подавляет детекцию конфликта удаления
			// среди известных remote.
			name: "unknown_не_подавляет_конфликт",
			bv: mkBV("main", "C2",
				map[string]BranchState{"alpha": StateDeleted, "beta": StateModified, "gamma": StateUnknown},
				map[string]gitapi.Hash{"beta": "C2"},
				map[string]gitapi.Hash{"alpha": "C1", "beta": "C1", "gamma": "C1"}),
			want: decisionDeleteConflict,
		},
		{
			// CREATED в одном remote + DELETED в другом — тоже конфликт удаления.
			name: "created_против_deleted",
			bv: mkBV("feature", "F1",
				map[string]BranchState{"alpha": StateDeleted, "beta": StateCreated},
				map[string]gitapi.Hash{"beta": "F2"},
				map[string]gitapi.Hash{"alpha": "F1"}),
			want: decisionDeleteConflict,
		},
		{
			// Новый remote (ABSENT) не мешает обычной интеграции.
			name: "новый_remote_не_мешает",
			bv: mkBV("main", "C1",
				map[string]BranchState{"alpha": StateModified, "beta": StateUnchanged, "new": StateAbsent},
				map[string]gitapi.Hash{"alpha": "C2", "beta": "C1"},
				map[string]gitapi.Hash{"alpha": "C1", "beta": "C1"}),
			want: decisionIntegrate,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := decideBranch(tt.bv)
			if got.Kind != tt.want {
				t.Fatalf("решение = %s, ожидалось %s", got.Kind, tt.want)
			}
		})
	}
}

// TestDecideBranchFields — служебные поля решения для отчётов.
func TestDecideBranchFields(t *testing.T) {
	bv := mkBV("main", "C2",
		map[string]BranchState{"alpha": StateDeleted, "beta": StateModified, "gamma": StateUnknown},
		map[string]gitapi.Hash{"beta": "C2"},
		map[string]gitapi.Hash{"alpha": "C1", "beta": "C1", "gamma": "C1"})
	d := decideBranch(bv)
	if equalStrings(d.DeletingRemotes, []string{"alpha"}) == false {
		t.Errorf("DeletingRemotes = %v", d.DeletingRemotes)
	}
	if equalStrings(d.ChangedRemotes, []string{"beta"}) == false {
		t.Errorf("ChangedRemotes = %v", d.ChangedRemotes)
	}
	if !d.AnyUnknown {
		t.Errorf("AnyUnknown = false, ожидался true")
	}
	if !d.LocalUnpublished {
		t.Errorf("LocalUnpublished = false (локальный C2 != baseline C1)")
	}

	// localUnpublished: локальный tip равен всем baseline → false.
	bv2 := mkBV("main", "C1",
		map[string]BranchState{"alpha": StateUnchanged},
		map[string]gitapi.Hash{"alpha": "C1"},
		map[string]gitapi.Hash{"alpha": "C1"})
	if d2 := decideBranch(bv2); d2.LocalUnpublished {
		t.Errorf("LocalUnpublished = true при tip == baseline")
	}
}
