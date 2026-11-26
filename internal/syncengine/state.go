package syncengine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
)

// BranchState — состояние ветки в конкретном remote относительно baseline (§8).
type BranchState string

const (
	// StateUnknown — fetch remote не удался: состояние ветки неизвестно (§8.5).
	// Нельзя трактовать ни как UNCHANGED, ни как DELETED.
	StateUnknown BranchState = "UNKNOWN"
	// StateUnchanged — текущий tip совпадает с baseline (§8.1).
	StateUnchanged BranchState = "UNCHANGED"
	// StateModified — ветка есть, baseline есть, tip отличается (§8.2).
	StateModified BranchState = "MODIFIED"
	// StateCreated — ветка есть, baseline отсутствует (§8.3).
	StateCreated BranchState = "CREATED"
	// StateDeleted — baseline есть, ветки после успешного fetch нет (§8.4).
	StateDeleted BranchState = "DELETED"
	// StateAbsent — нет ни ветки, ни baseline (ревью B1: явное «нейтральное»
	// состояние нового remote/новой ветки). Не участвует в интеграции,
	// разрешает push-создание; подтверждение создаёт baseline.
	StateAbsent BranchState = "ABSENT"
)

// branchView — сводное состояние одной ветки (§7, §8): локальный tip
// и состояние в каждом настроенном remote.
type branchView struct {
	Name string
	// Local — локальный интегрированный tip ("" — локальной ветки нет, §4.2).
	Local gitapi.Hash
	// Remote — состояние ветки в каждом remote конфигурации (включая UNKNOWN
	// для remote с неуспешным fetch).
	Remote map[string]BranchState
	// Tips — tracking-ветки ONLY у remote с успешным fetch (§6.1, ревью K2:
	// устаревшие tracking-refs failed-remote не читаются вообще).
	Tips map[string]gitapi.Hash
	// Baselines — baseline-значения всех remote, где они есть (§4.3; baseline
	// читается у ВСЕХ remote, включая failed — это наши собственные refs,
	// нужные для построения множества веток §7).
	Baselines map[string]gitapi.Hash
}

// snapshot — состояние цикла после fetch: вход чистых функций решения (шаг 5).
type snapshot struct {
	Remotes  []string // имена remote конфигурации в порядке обработки (sorted)
	Branches map[string]*branchView
}

// branchNames — имена веток в порядке имени (§7: детерминизм обработки).
func (s *snapshot) branchNames() []string {
	return slices.Sorted(maps.Keys(s.Branches))
}

// hasLocal — есть ли локальная интегрированная ветка.
func (bv *branchView) hasLocal() bool { return bv.Local != "" }

// hasRemoteBranch — есть ли ветка хотя бы в одном OK-remote (по данным fetch).
func (bv *branchView) hasRemoteBranch() bool { return len(bv.Tips) > 0 }

// anyState — встречается ли состояние st среди известных remote.
func (bv *branchView) anyState(st BranchState) bool {
	for _, s := range bv.Remote {
		if s == st {
			return true
		}
	}
	return false
}

// unpublishedLocal — есть ли в локальной ветке неопубликованные коммиты (§10.1):
// ∃ remote с baseline, не равным локальному tip. Проверяется по baseline ВСЕХ
// remote (это наши refs), но реально используется только в ветке решений,
// где все remote успешно прошли fetch (§25.2 проверяется раньше).
func (bv *branchView) unpublishedLocal() bool {
	if !bv.hasLocal() {
		return false
	}
	for _, base := range bv.Baselines {
		if base != bv.Local {
			return true
		}
	}
	return false
}

// classifyBranch — чистая функция классификации состояния ветки в remote (§8).
// Порядок проверок важен: failed-fetch переводит всё в UNKNOWN независимо
// от refs (§8.5).
func classifyBranch(fetchOK, hasTracking, hasBaseline bool, tracking, baseline gitapi.Hash) BranchState {
	if !fetchOK {
		return StateUnknown // §8.5
	}
	switch {
	case hasTracking && hasBaseline:
		if tracking == baseline {
			return StateUnchanged // §8.1
		}
		return StateModified // §8.2
	case hasTracking:
		return StateCreated // §8.3
	case hasBaseline:
		return StateDeleted // §8.4
	default:
		return StateAbsent // ревью B1
	}
}

// loadSnapshot — шаги 3–4 (§7, §8): сбор множества веток и классификация.
//
// Tracking-refs читаются ТОЛЬКО у remote с успешным fetch (§6.1, ревью K2),
// baselines — у всех: baseline живёт в нашем репозитории и нужен для
// построения множества веток (§7) даже у failed-remote.
//
// Множество веток (§7): heads ∪ tracking[OK-remote] ∪ baselines[все remote].
// Ошибки чтения локальных refs — критические (§15.4).
func loadSnapshot(ctx context.Context, repo gitRepo, remoteNames []string, fetchOK map[string]bool) (*snapshot, error) {
	heads, err := repo.Heads(ctx)
	if err != nil {
		return nil, fmt.Errorf("чтение локальных веток: %w", err)
	}

	trackings := make(map[string]map[string]gitapi.Hash, len(remoteNames))
	baselines := make(map[string]map[string]gitapi.Hash, len(remoteNames))
	branchSet := make(map[string]bool)

	for _, r := range remoteNames {
		ok := fetchOK[r]
		if ok {
			tracking, err := repo.TrackingHeads(ctx, r)
			if err != nil {
				return nil, fmt.Errorf("чтение tracking-состояния remote %s: %w", r, err)
			}
			trackings[r] = tracking
			for b := range tracking {
				branchSet[b] = true // §7: ветки OK-remote
			}
		}
		base, err := repo.Baselines(ctx, r)
		if err != nil {
			return nil, fmt.Errorf("чтение baseline remote %s: %w", r, err)
		}
		baselines[r] = base
		for b := range base {
			branchSet[b] = true // §7: ветки по baseline, включая failed-remote
		}
	}
	for b := range heads {
		branchSet[b] = true // §7: локальные интегрированные ветки
	}

	branches := make(map[string]*branchView, len(branchSet))
	for b := range branchSet {
		bv := &branchView{
			Name:      b,
			Local:     heads[b],
			Remote:    make(map[string]BranchState, len(remoteNames)),
			Tips:      make(map[string]gitapi.Hash),
			Baselines: make(map[string]gitapi.Hash),
		}
		for _, r := range remoteNames {
			tracking, hasT := trackings[r][b]
			base, hasB := baselines[r][b]
			bv.Remote[r] = classifyBranch(fetchOK[r], hasT, hasB, tracking, base)
			if hasT {
				bv.Tips[r] = tracking
			}
			if hasB {
				bv.Baselines[r] = base
			}
		}
		branches[b] = bv
	}
	return &snapshot{Remotes: slices.Clone(remoteNames), Branches: branches}, nil
}

// sortedNames — ключи map в порядке имени (детерминизм всех обходов).
func sortedNames[V any](m map[string]V) []string {
	return slices.Sorted(maps.Keys(m))
}

// stringsJoin — обёртка для читаемости (участники конфликтов, причины).
func stringsJoin(parts []string) string { return strings.Join(parts, ", ") }
