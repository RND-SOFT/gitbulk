package syncengine

// acceptance_test.go — приёмочные e2e-сценарии §23.1–§23.6 (PROJECT.md)
// на реальном git: синхронизация, независимые слияния, произвольное
// число remote, изоляция конфликтов и удаление веток.
//
// Проверки — по фактическому состоянию refs удалённых bare-репозиториев
// (rev-parse/for-each-ref/merge-base), а не только по отчёту движка.

import (
	"fmt"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

// TestAcceptance23_1_PlainSync — §23.1 «Обычная синхронизация»:
// у remote одинаковые ветки; коммит в одном remote → после цикла коммит
// во всех remote, baseline обновлён (= tip у всех remote).
func TestAcceptance23_1_PlainSync(t *testing.T) {
	t.Parallel()
	rem, local := accCluster(t, "alpha", "beta", "gamma")
	cfg := buildCfg(t, local, accCfgRemotes(rem, "alpha", "beta", "gamma")...)

	// Шаг 1: одинаковые ветки и история во всех репозиториях
	// (исходная раздача базы из alpha).
	base := gittest.Seed(t, rem["alpha"], "main", "base")
	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)

	// Шаг 2: новый коммит появляется в ОДНОМ remote (beta).
	next := accCommit(t, rem["beta"], "main", "next.txt", "next change")

	// Шаг 3: цикл получает коммит и распространяет его во все остальные.
	rep = accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)
	for _, name := range []string{"alpha", "beta", "gamma"} {
		if got := accTip(t, rem[name], "main"); got != string(next) {
			t.Fatalf("%s/main = %s, ожидался %s", name, got, next)
		}
		if got := accBaseline(t, local, name, "main"); got != string(next) {
			t.Fatalf("baseline %s = %s, ожидался %s (обновлён только после полного подтверждения)", name, got, next)
		}
	}
	if got := accTip(t, local, "main"); got != string(next) {
		t.Fatalf("local/main = %s, ожидался %s", got, next)
	}
	// Коммит реально в истории remote (а не только совпадение tip).
	for _, name := range []string{"alpha", "gamma"} {
		if !accAncestor(t, rem[name], string(base), string(next)) {
			t.Fatalf("%s: base (%s) не предок next (%s)", name, base, next)
		}
	}
	if rep.Counts.Merges != 1 || rep.Counts.Pushes != 2 {
		t.Fatalf("счётчики цикла: ff=1, push=2, получено %+v", rep.Counts)
	}

	// Повторный цикл на стабильном состоянии — без действий (§16).
	rep = accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)
	if c := rep.Counts; c.Merges != 0 || c.Pushes != 0 || c.CreatedLocal != 0 || c.Modified != 0 {
		t.Fatalf("повторный цикл должен быть без действий: %+v", c)
	}
}

// TestAcceptance23_2_IndependentChanges — §23.2 «Независимые изменения»:
// коммиты в ОДНУ ветку в двух remote (общая база) → локальная ветка
// содержит ОБА (merge-коммит с двумя родителями), итоговая история
// во всех remote.
func TestAcceptance23_2_IndependentChanges(t *testing.T) {
	t.Parallel()
	rem, local := accCluster(t, "alpha", "beta", "gamma")
	cfg := buildCfg(t, local, accCfgRemotes(rem, "alpha", "beta", "gamma")...)

	gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg)

	// Независимые коммиты одной ветки в двух remote (общая база,
	// разные файлы — слияние безопасно).
	ca := accCommit(t, rem["alpha"], "main", "a.txt", "alpha change")
	cb := accCommit(t, rem["beta"], "main", "b.txt", "beta change")

	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)

	// Локальная ветка содержит ОБА изменения: merge-коммит с двумя родителями.
	merged := accTip(t, local, "main")
	if merged == "" {
		t.Fatalf("локальная ветка main отсутствует")
	}
	parents := accParents(t, local, merged)
	hasA, hasB := false, false
	for _, p := range parents {
		if p == string(ca) {
			hasA = true
		}
		if p == string(cb) {
			hasB = true
		}
	}
	if len(parents) != 2 || !hasA || !hasB {
		t.Fatalf("merge-коммит %s: родители %v, ожидались [%s %s] (alpha и beta)", merged, parents, ca, cb)
	}
	if got := accCount(t, local, "main"); got != 4 {
		t.Fatalf("в main %d коммитов, ожидалось 4 (base + 2 независимых + merge)", got)
	}

	// Итоговая история — во ВСЕХ remote (и содержательно, и по tip).
	for _, name := range []string{"alpha", "beta", "gamma"} {
		if got := accTip(t, rem[name], "main"); got != merged {
			t.Fatalf("%s/main = %s, ожидался merge %s", name, got, merged)
		}
		if !accAncestor(t, rem[name], string(ca), merged) || !accAncestor(t, rem[name], string(cb), merged) {
			t.Fatalf("%s: история не содержит оба независимых изменения", name)
		}
		if got := accBaseline(t, local, name, "main"); got != merged {
			t.Fatalf("baseline %s = %s, ожидался %s", name, got, merged)
		}
	}
}

// TestAcceptance23_3_ArbitraryRemotes — §23.3 «Произвольное количество
// репозиториев»: N=2,3,4,5; независимые изменения в разных remote →
// интеграция ВСЕХ изменений и распространение общего результата.
func TestAcceptance23_3_ArbitraryRemotes(t *testing.T) {
	t.Parallel()
	all := []string{"alpha", "beta", "gamma", "delta", "epsilon"}
	for _, n := range []int{2, 3, 4, 5} {
		names := all[:n]
		t.Run(fmt.Sprintf("N=%d", n), func(t *testing.T) {
			t.Parallel()
			rem, local := accCluster(t, names...)
			cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

			// Общая база из первого remote; исходная раздача.
			base := gittest.Seed(t, rem[names[0]], "main", "base")
			accRun(t, cfg)

			// Независимые изменения в КАЖДОМ remote (уникальные файлы).
			tips := make([]string, n)
			for i, name := range names {
				tips[i] = string(accCommit(t, rem[name], "main", "f-"+name+".txt", "change "+name))
			}

			rep := accRun(t, cfg)
			accRequireStatus(t, rep, StatusSuccess)

			merged := accTip(t, local, "main")
			if merged == "" {
				t.Fatalf("интегрированная ветка отсутствует")
			}
			for i, name := range names {
				if got := accTip(t, rem[name], "main"); got != merged {
					t.Fatalf("%s/main = %s, ожидался %s", name, got, merged)
				}
				if !accAncestor(t, rem[name], tips[i], merged) {
					t.Fatalf("%s: собственное изменение %s не в интегрированной истории", name, tips[i])
				}
				if got := accBaseline(t, local, name, "main"); got != merged {
					t.Fatalf("baseline %s = %s, ожидался %s", name, got, merged)
				}
			}
			// Изменения каждого remote разошлись во все остальные.
			for i, src := range names {
				for j, dst := range names {
					if i == j {
						continue
					}
					if !accAncestor(t, rem[dst], tips[i], merged) {
						t.Fatalf("%s: не содержит изменение remote %s", dst, src)
					}
				}
			}
			if !accAncestor(t, rem[names[0]], string(base), merged) {
				t.Fatalf("общая база не в интегрированной истории")
			}
			// Интеграция: fast-forward к первому + по merge на каждый
			// последующий remote — ровно N слияний (§9.1–§9.2).
			if rep.Counts.Merges != n {
				t.Fatalf("Merges = %d, ожидалось %d (ff + merge)", rep.Counts.Merges, n)
			}
			// Все N remote получают итоговое состояние (merge новый для всех).
			if rep.Counts.Pushes != n {
				t.Fatalf("Pushes = %d, ожидалось %d", rep.Counts.Pushes, n)
			}
		})
	}
}

// TestAcceptance23_4_BranchConflictIsolation — §23.4 «Конфликт одной
// ветки»: несовместимые изменения одной ветки в двух remote + безопасные
// изменения другой ветки → конфликтующая ветка не отправлена НИКУДА
// (фактические tips remote не изменились), отчёт содержит конфликт
// (PARTIAL, код 1), вторая ветка синхронизирована во все remote.
func TestAcceptance23_4_BranchConflictIsolation(t *testing.T) {
	t.Parallel()
	rem, local := accCluster(t, "alpha", "beta", "gamma")
	cfg := buildCfg(t, local, accCfgRemotes(rem, "alpha", "beta", "gamma")...)

	base := gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg)

	// Несовместимые изменения ОДНОЙ ветки в двух remote: gittest.Seed
	// дописывает строки в одно и то же место data.txt → настоящий
	// merge-конфликт (§9.3).
	ca := gittest.Seed(t, rem["alpha"], "main", "alpha-incompatible")
	cb := gittest.Seed(t, rem["beta"], "main", "beta-incompatible")
	// Безопасные изменения ДРУГОЙ ветки (уникальный файл).
	feature := accCommit(t, rem["alpha"], "feature", "feature.txt", "feature work")

	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	if rep.Counts.BranchConflicts != 1 {
		t.Fatalf("BranchConflicts = %d, ожидался 1: %+v", rep.Counts.BranchConflicts, rep.Issues)
	}
	accRequireIssue(t, rep, stageIntegrate, "", "main", "", "конфликт слияния ветки")
	accRequireIssue(t, rep, stageIntegrate, "", "main", "", "beta")

	// Конфликтующая ветка не отправлена НИКУДА: фактические tips
	// всех remote не изменились (включая gamma, где изменений не было).
	if got := accTip(t, rem["alpha"], "main"); got != string(ca) {
		t.Fatalf("alpha/main = %s, ожидался собственный коммит %s (ветка не публиковалась)", got, ca)
	}
	if got := accTip(t, rem["beta"], "main"); got != string(cb) {
		t.Fatalf("beta/main = %s, ожидался собственный коммит %s (ветка не публиковалась)", got, cb)
	}
	if got := accTip(t, rem["gamma"], "main"); got != string(base) {
		t.Fatalf("gamma/main = %s, ожидался %s (конфликтная ветка не отправлена никуда)", got, base)
	}
	// Baseline конфликтной ветки заморожен.
	for _, name := range []string{"alpha", "beta", "gamma"} {
		if got := accBaseline(t, local, name, "main"); got != string(base) {
			t.Fatalf("baseline %s/main = %s, ожидался замороженный %s", name, got, base)
		}
	}

	// Вторая (безопасная) ветка синхронизирована во ВСЕХ remote.
	for _, name := range []string{"alpha", "beta", "gamma"} {
		if got := accTip(t, rem[name], "feature"); got != string(feature) {
			t.Fatalf("%s/feature = %s, ожидался %s (изоляция веток §9.4)", name, got, feature)
		}
		if got := accBaseline(t, local, name, "feature"); got != string(feature) {
			t.Fatalf("baseline %s/feature = %s, ожидался %s", name, got, feature)
		}
	}
}

// TestAcceptance23_5_ConflictDoesNotBlockOthers — §23.5 «Конфликт не
// блокирует остальные remote»: конфликт в одной паре remote по одной
// ветке + независимые изменения других веток в других remote →
// изменения распространены между доступными remote.
func TestAcceptance23_5_ConflictDoesNotBlockOthers(t *testing.T) {
	t.Parallel()
	rem, local := accCluster(t, "alpha", "beta", "gamma")
	cfg := buildCfg(t, local, accCfgRemotes(rem, "alpha", "beta", "gamma")...)

	base := gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg)

	// Конфликт одной ветки в двух remote.
	ca := gittest.Seed(t, rem["alpha"], "main", "alpha-incompatible")
	cb := gittest.Seed(t, rem["beta"], "main", "beta-incompatible")
	// Независимые изменения ДРУГИХ веток в ДРУГИХ remote.
	dev := accCommit(t, rem["beta"], "dev", "dev.txt", "dev work")
	fix := accCommit(t, rem["gamma"], "fix", "fix.txt", "fix work")

	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	accRequireIssue(t, rep, stageIntegrate, "", "main", "", "конфликт слияния ветки")

	// Конфликтная ветка не тронута ни в одном remote.
	if got := accTip(t, rem["alpha"], "main"); got != string(ca) {
		t.Fatalf("alpha/main = %s, ожидался %s", got, ca)
	}
	if got := accTip(t, rem["beta"], "main"); got != string(cb) {
		t.Fatalf("beta/main = %s, ожидался %s", got, cb)
	}
	if got := accTip(t, rem["gamma"], "main"); got != string(base) {
		t.Fatalf("gamma/main = %s, ожидался %s", got, base)
	}

	// Изменения остальных веток распространены между ВСЕМИ remote.
	for _, name := range []string{"alpha", "beta", "gamma"} {
		if got := accTip(t, rem[name], "dev"); got != string(dev) {
			t.Fatalf("%s/dev = %s, ожидался %s (изменения beta не разошлись)", name, got, dev)
		}
		if got := accTip(t, rem[name], "fix"); got != string(fix) {
			t.Fatalf("%s/fix = %s, ожидался %s (изменения gamma не разошлись)", name, got, fix)
		}
		if got := accBaseline(t, local, name, "dev"); got != string(dev) {
			t.Fatalf("baseline %s/dev = %s, ожидался %s", name, got, dev)
		}
		if got := accBaseline(t, local, name, "fix"); got != string(fix) {
			t.Fatalf("baseline %s/fix = %s, ожидался %s", name, got, fix)
		}
	}
	// Конфликтная ветка не подтверждена — baseline заморожен.
	for _, name := range []string{"alpha", "beta", "gamma"} {
		if got := accBaseline(t, local, name, "main"); got != string(base) {
			t.Fatalf("baseline %s/main = %s, ожидался %s", name, got, base)
		}
	}
}

// TestAcceptance23_6_BranchDeletion — §23.6 «Удаление ветки»: ветка была
// везде; один remote удаляет; в остальных изменений относительно baseline
// нет → после цикла(ов) ветки нет во ВСЕХ remote и локально,
// refs/sync/baseline/*/heads/<b> УДАЛЁН (финализация после подтверждения).
func TestAcceptance23_6_BranchDeletion(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	mainTip := gittest.Seed(t, rem["alpha"], "main", "main base")
	gittest.Seed(t, rem["alpha"], "obsolete", "obsolete base")
	accRun(t, cfg)

	// Один remote удаляет ветку; в остальных изменений нет.
	gittest.DeleteBranch(t, rem["alpha"], "obsolete")

	// Распространение + финализация могут занять несколько циклов —
	// прогоняем до стабилизации (не более 3).
	gone := func() bool {
		for _, name := range names {
			if accTip(t, rem[name], "obsolete") != "" {
				return false
			}
			if accBaseline(t, local, name, "obsolete") != "" {
				return false
			}
		}
		return accTip(t, local, "obsolete") == ""
	}
	reps := accRunUntil(t, cfg, 3, "ветка obsolete удалена везде, baseline удалён", gone)
	if len(reps) == 0 {
		t.Fatalf("удаление должно обрабатываться хотя бы одним циклом")
	}
	// Удаление завершено безопасно: критических проблем нет, статус цикла — SUCCESS.
	accRequireStatus(t, reps[len(reps)-1], StatusSuccess)

	// Конечное состояние: ветки нет НИГДЕ, baseline-refs удалены.
	for _, name := range names {
		if got := accTip(t, rem[name], "obsolete"); got != "" {
			t.Fatalf("%s/obsolete = %s: ветка должна быть удалена везде", name, got)
		}
		if got := accBaseline(t, local, name, "obsolete"); got != "" {
			t.Fatalf("baseline %s/obsolete = %s: должен быть удалён после подтверждения полного удаления", name, got)
		}
		// Инвентаризация for-each-ref: ветки нет, main на месте.
		heads := accHeads(t, rem[name])
		if _, ok := heads["obsolete"]; ok {
			t.Fatalf("%s: for-each-ref всё ещё содержит ветку obsolete", name)
		}
		if _, ok := heads["main"]; !ok {
			t.Fatalf("%s: for-each-ref потерял ветку main", name)
		}
	}
	if got := accTip(t, local, "obsolete"); got != "" {
		t.Fatalf("local/obsolete = %s: локальная ветка должна быть удалена", got)
	}

	// Остальные ветки продолжают жить синхронно.
	for _, name := range names {
		if got := accTip(t, rem[name], "main"); got != string(mainTip) {
			t.Fatalf("%s/main = %s, ожидался %s", name, got, mainTip)
		}
		if got := accBaseline(t, local, name, "main"); got != string(mainTip) {
			t.Fatalf("baseline %s/main = %s, ожидался %s", name, got, mainTip)
		}
	}

	// Ещё один цикл — стабильное состояние без действий.
	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)
	if c := rep.Counts; c.Pushes != 0 || c.PushDeletes != 0 || c.Deleted != 0 {
		t.Fatalf("повторный цикл после удаления должен быть без действий: %+v", c)
	}
}
