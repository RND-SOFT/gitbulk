package syncengine

// acceptance_lifecycle_test.go — приёмочные e2e-сценарии §23.12–§23.17,
// §25.3-B, §25.4 и случай K1 (PROJECT.md): теги, повторные запуски,
// первоначальная инициализация, добавление remote, воскрешение удалённой
// ветки, несвязанные истории и запрет push в DELETED-remote.

import (
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

// TestAcceptance23_12_TagSync — §23.12 «Синхронизация тегов»:
// аннотированный тег в одном remote, нет в остальных → после цикла тег
// есть локально (refs/tags) и во всех remote с тем же OID.
func TestAcceptance23_12_TagSync(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg)

	// Аннотированный тег появляется в ОДНОМ remote (alpha).
	gittest.Tag(t, rem["alpha"], "v1.0", true)

	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)

	oid := accTagOID(t, local, "v1.0")
	if oid == "" {
		t.Fatalf("тег v1.0 не появился в локальном репозитории")
	}
	// Аннотированный тег — самостоятельный объект-тег (OID ≠ OID коммита).
	if tt := accTagType(t, local, "v1.0"); tt != "tag" {
		t.Fatalf("тип тега локально = %s, ожидался annotated (tag)", tt)
	}
	// Тег есть во всех remote с ТОЧНО тем же OID (метаданные сохранены).
	for _, name := range names {
		if got := accTagOID(t, rem[name], "v1.0"); got != oid {
			t.Fatalf("%s: v1.0 = %s, ожидался %s", name, got, oid)
		}
		if tt := accTagType(t, rem[name], "v1.0"); tt != "tag" {
			t.Fatalf("%s: тип тега = %s, ожидался annotated (tag)", name, tt)
		}
	}
	if rep.Counts.TagsPushed != 2 {
		t.Fatalf("TagsPushed = %d, ожидалось 2 (beta и gamma)", rep.Counts.TagsPushed)
	}
}

// TestAcceptance23_13_TagRestore — §23.13 «Восстановление удалённого
// тега»: тег есть в нескольких remote; в одном удалён → после цикла тег
// восстановлен с тем же OID; ни в одном remote тег не удалён.
func TestAcceptance23_13_TagRestore(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg)

	gittest.Tag(t, rem["alpha"], "v1.0", true)
	accRun(t, cfg) // тег разошёлся во все remote
	oid := accTagOID(t, local, "v1.0")
	if oid == "" {
		t.Fatalf("тег не синхронизирован локально")
	}

	// Тег удалён в одном remote (напрямую в bare).
	accDeleteTag(t, rem["beta"], "v1.0")
	if got := accTagOID(t, rem["beta"], "v1.0"); got != "" {
		t.Fatalf("подготовка: тег не удалён в beta")
	}

	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)

	// Тег восстановлен в beta с тем же OID; нигде не удалён.
	if got := accTagOID(t, rem["beta"], "v1.0"); got != oid {
		t.Fatalf("beta: v1.0 = %s, ожидалось восстановление %s", got, oid)
	}
	for _, name := range names {
		if got := accTagOID(t, rem[name], "v1.0"); got != oid {
			t.Fatalf("%s: v1.0 = %s, ожидался %s", name, got, oid)
		}
	}
	if got := accTagOID(t, local, "v1.0"); got != oid {
		t.Fatalf("local: v1.0 = %s, ожидался %s", got, oid)
	}
	if rep.Counts.TagsPushed != 1 {
		t.Fatalf("TagsPushed = %d, ожидался 1 (восстановление в beta)", rep.Counts.TagsPushed)
	}
}

// TestAcceptance23_14_TagConflict — §23.14 «Конфликт тегов»: тег с
// одинаковым именем, разные OID (пересоздан в одном remote) → тег
// пропущен для конфликтного remote (tips остальных не тронуты),
// конфликт в отчёте, остальные теги и ветки продолжают
// синхронизироваться.
func TestAcceptance23_14_TagConflict(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg)

	gittest.Tag(t, rem["alpha"], "v1", true)
	accRun(t, cfg) // v1 разошёлся (OID t1)
	t1 := accTagOID(t, local, "v1")
	if t1 == "" {
		t.Fatalf("тег v1 не синхронизирован")
	}

	// В beta тег v1 пересоздаётся с ДРУГИМ OID (update-ref -d + тег заново
	// на новый коммит main).
	b1 := accCommit(t, rem["beta"], "main", "b1.txt", "b1")
	accDeleteTag(t, rem["beta"], "v1")
	gittest.MoveTag(t, rem["beta"], "v1", string(b1))
	t2 := accTagOID(t, rem["beta"], "v1")
	if t2 == "" || t2 == t1 {
		t.Fatalf("подготовка: тег v1 в beta не пересоздан (t1=%s t2=%s)", t1, t2)
	}

	// Остальные теги и ветки продолжают синхронизироваться.
	g1 := accCommit(t, rem["gamma"], "main", "g1.txt", "g1")
	gittest.Tag(t, rem["gamma"], "v2", true)

	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	if rep.Counts.TagsConflicts != 1 {
		t.Fatalf("TagsConflicts = %d, ожидался 1: %+v", rep.Counts.TagsConflicts, rep.Issues)
	}
	accRequireIssue(t, rep, stageTags, "beta", "", "v1", "конфликт тега")

	// Конфликтный тег пропущен для пары: не перезаписан ни в beta,
	// ни в остальных remote (по этой паре ничего не менялось).
	if got := accTagOID(t, rem["beta"], "v1"); got != t2 {
		t.Fatalf("beta/v1 = %s, ожидался %s (перезапись запрещена)", got, t2)
	}
	if got := accTagOID(t, rem["alpha"], "v1"); got != t1 {
		t.Fatalf("alpha/v1 = %s, ожидался %s (tips не тронуты)", got, t1)
	}
	if got := accTagOID(t, rem["gamma"], "v1"); got != t1 {
		t.Fatalf("gamma/v1 = %s, ожидался %s (tips не тронуты)", got, t1)
	}
	if got := accTagOID(t, local, "v1"); got != t1 {
		t.Fatalf("local/v1 = %s, ожидался %s", got, t1)
	}

	// Остальные теги синхронизированы несмотря на конфликт v1.
	v2 := accTagOID(t, local, "v2")
	if v2 == "" {
		t.Fatalf("тег v2 не получен локально")
	}
	for _, name := range names {
		if got := accTagOID(t, rem[name], "v2"); got != v2 {
			t.Fatalf("%s/v2 = %s, ожидался %s (конфликт v1 не блокирует остальные теги)", name, got, v2)
		}
	}

	// Ветки продолжают синхронизироваться: main = merge(b1, g1) везде.
	merged := accTip(t, local, "main")
	if merged == "" {
		t.Fatalf("main отсутствует локально")
	}
	if !accAncestor(t, local, string(b1), merged) || !accAncestor(t, local, string(g1), merged) {
		t.Fatalf("merge %s не содержит b1=%s и g1=%s", merged, b1, g1)
	}
	for _, name := range names {
		if got := accTip(t, rem[name], "main"); got != merged {
			t.Fatalf("%s/main = %s, ожидался %s (конфликт тега не блокирует ветки)", name, got, merged)
		}
		if got := accBaseline(t, local, name, "main"); got != merged {
			t.Fatalf("baseline %s/main = %s, ожидался %s", name, got, merged)
		}
	}
}

// TestAcceptance23_15_RerunAfterError — §23.15 «Повторный запуск после
// ошибки»: интеграция успешна, часть push упала (хук) → процесс завершился;
// повторный запуск распознаёт выполненное (количество коммитов/merge НЕ
// выросло), недостающие повторяются; после снятия хука — успех и baseline.
func TestAcceptance23_15_RerunAfterError(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	base := gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg)

	y1 := accCommit(t, rem["alpha"], "main", "y1.txt", "change")
	gittest.RejectPushHook(t, rem["beta"])

	// Запуск 1: интеграция успешна, push в beta упал, процесс завершился.
	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	accRequireIssue(t, rep, stagePush, "beta", "main", "", "ошибка отправки ветки")
	if got := accCount(t, local, "main"); got != 2 {
		t.Fatalf("коммитов в main = %d, ожидалось 2 (base + y1)", got)
	}

	// Запуск 2 (отказ ещё действует): выполненное распознано — нет
	// повторных merge-коммитов, недостающие операции повторяются.
	rep = accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	accRequireIssue(t, rep, stagePush, "beta", "main", "", "ошибка отправки ветки")
	if got := accCount(t, local, "main"); got != 2 {
		t.Fatalf("коммитов в main = %d, ожидалось 2: повторный запуск создаёт дублирующие merge", got)
	}
	if rep.Counts.Merges != 0 {
		t.Fatalf("Merges = %d, ожидалось 0 (изменение уже интегрировано)", rep.Counts.Merges)
	}
	if got := accTip(t, local, "main"); got != string(y1) {
		t.Fatalf("local/main = %s, ожидался %s", got, y1)
	}
	// Успешный push (gamma) не потерян и не повторяется, baseline заморожен.
	if got := accTip(t, rem["gamma"], "main"); got != string(y1) {
		t.Fatalf("gamma/main = %s, ожидался %s", got, y1)
	}
	for _, name := range names {
		if got := accBaseline(t, local, name, "main"); got != string(base) {
			t.Fatalf("baseline %s/main = %s, ожидался %s", name, got, base)
		}
	}

	// Запуск 3 после снятия хука: недостающее добито, успех, baseline обновлён.
	accRemovePushHook(t, rem["beta"])
	rep = accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)
	if got := accTip(t, rem["beta"], "main"); got != string(y1) {
		t.Fatalf("beta/main = %s, ожидался добитый %s", got, y1)
	}
	for _, name := range names {
		if got := accBaseline(t, local, name, "main"); got != string(y1) {
			t.Fatalf("baseline %s/main = %s, ожидался %s", name, got, y1)
		}
	}
	if got := accCount(t, local, "main"); got != 2 {
		t.Fatalf("коммитов в main = %d, ожидалось 2 (без дублирующих merge)", got)
	}
}

// TestAcceptance23_16_InitialBootstrap — §23.16 «Пероначальная
// инициализация»: baseline нет; в разных remote уже ветки и коммиты
// (частично общая история, частично независимые) → совместимые
// интегрированы (merge-коммит), baseline создан только после полной
// синхронизации, всё разошлось во все remote.
func TestAcceptance23_16_InitialBootstrap(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	// Исходное состояние remote ДО первого запуска (baseline нет):
	// alpha: main = a1 → a2; beta: main = a1 → b1 (общая база a1,
	// независимые изменения); gamma: независимая ветка solo (корень).
	a1 := gittest.Seed(t, rem["alpha"], "main", "a1")
	a2 := gittest.Seed(t, rem["alpha"], "main", "a2")
	accCopyAt(t, rem["alpha"], rem["beta"], "main", string(a1))
	b1 := accCommit(t, rem["beta"], "main", "b1.txt", "b1")
	solo := accCommit(t, rem["gamma"], "solo", "solo.txt", "solo root")

	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)

	// Совместимые истории интегрированы: merge-коммит с родителями a2 и b1.
	merged := accTip(t, local, "main")
	if merged == "" {
		t.Fatalf("интегрированная ветка main отсутствует")
	}
	parents := accParents(t, local, merged)
	if len(parents) != 2 || parents[0] != string(a2) || parents[1] != string(b1) {
		t.Fatalf("merge-коммит %s: родители %v, ожидались [%s %s]", merged, parents, a2, b1)
	}
	// Ни один исходный коммит не потерян.
	for _, oid := range []string{string(a1), string(a2), string(b1)} {
		if !accAncestor(t, local, oid, merged) {
			t.Fatalf("коммит %s не в интегрированной истории", oid)
		}
	}
	// Всё разошлось во все remote (включая gamma, где main не было).
	for _, name := range names {
		if got := accTip(t, rem[name], "main"); got != merged {
			t.Fatalf("%s/main = %s, ожидался %s", name, got, merged)
		}
		if got := accTip(t, rem[name], "solo"); got != string(solo) {
			t.Fatalf("%s/solo = %s, ожидался %s", name, got, solo)
		}
		// Baseline создан только после полной синхронизации — на итог.
		if got := accBaseline(t, local, name, "main"); got != merged {
			t.Fatalf("baseline %s/main = %s, ожидался %s (создание только после подтверждения)", name, got, merged)
		}
		if got := accBaseline(t, local, name, "solo"); got != string(solo) {
			t.Fatalf("baseline %s/solo = %s, ожидался %s", name, got, solo)
		}
	}
}

// TestAcceptance23_17_AddRemote — §23.17 «Добавление нового remote»:
// система уже синхронизирована (2 remote); добавляем третий с частью
// веток и собственными изменениями → изменения интегрированы и
// распространены, baseline для него создан только после подтверждения.
func TestAcceptance23_17_AddRemote(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg2 := buildCfg(t, local, accCfgRemotes(rem, "alpha", "beta")...)

	base := gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg2)

	// Развитие системы на двух remote: ветка feature + изменения main.
	f1 := accCommit(t, rem["alpha"], "feature", "f1.txt", "feature work")
	m1 := accCommit(t, rem["alpha"], "main", "m1.txt", "m1")
	rep := accRun(t, cfg2)
	accRequireStatus(t, rep, StatusSuccess)

	// Новый remote gamma: ЧАСТЬ веток (main на общей базе + собственное
	// изменение), feature отсутствует.
	accCopyAt(t, rem["alpha"], rem["gamma"], "main", string(base))
	c1 := accCommit(t, rem["gamma"], "main", "c1.txt", "own change of gamma")

	cfg3 := buildCfg(t, local, accCfgRemotes(rem, names...)...)
	// До синхронизации baseline нового remote не существует.
	if got := accBaseline(t, local, "gamma", "main"); got != "" {
		t.Fatalf("baseline gamma/main создан до синхронизации: %s", got)
	}

	rep = accRun(t, cfg3)
	accRequireStatus(t, rep, StatusSuccess)

	// Изменения gamma интегрированы (merge m1 + c1) и распространены.
	merged := accTip(t, local, "main")
	if merged == "" {
		t.Fatalf("main отсутствует локально")
	}
	if !accAncestor(t, local, string(m1), merged) || !accAncestor(t, local, string(c1), merged) {
		t.Fatalf("merge %s не содержит m1=%s и c1=%s (изменения нового remote потеряны)", merged, m1, c1)
	}
	for _, name := range names {
		if got := accTip(t, rem[name], "main"); got != merged {
			t.Fatalf("%s/main = %s, ожидался %s", name, got, merged)
		}
		if got := accTip(t, rem[name], "feature"); got != string(f1) {
			t.Fatalf("%s/feature = %s, ожидался %s (недостающая ветка доставлена в новый remote)", name, got, f1)
		}
	}
	// Baseline нового remote создан только после подтверждения.
	for _, name := range names {
		if got := accBaseline(t, local, name, "main"); got != merged {
			t.Fatalf("baseline %s/main = %s, ожидался %s", name, got, merged)
		}
		if got := accBaseline(t, local, name, "feature"); got != string(f1) {
			t.Fatalf("baseline %s/feature = %s, ожидался %s", name, got, f1)
		}
	}
}

// TestAcceptance25_3B_ResurrectedBranch — §25.3-B: ветка удалена везде
// (полный цикл удаления, baseline исчез); кто-то создаёт ветку с тем же
// именем заново в одном remote (новый коммит поверх старой истории) →
// обрабатывается как НОВАЯ (CREATED): интегрируется и распространяется,
// baseline создан заново; «вечного конфликта» нет.
func TestAcceptance25_3B_ResurrectedBranch(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	gittest.Seed(t, rem["alpha"], "main", "main base")
	p1 := gittest.Seed(t, rem["alpha"], "phoenix", "phoenix v1")
	accRun(t, cfg)

	// Полный цикл удаления: ветка исчезает везде, baseline удалён.
	gittest.DeleteBranch(t, rem["alpha"], "phoenix")
	gone := func() bool {
		for _, name := range names {
			if accTip(t, rem[name], "phoenix") != "" || accBaseline(t, local, name, "phoenix") != "" {
				return false
			}
		}
		return true
	}
	accRunUntil(t, cfg, 3, "ветка phoenix удалена везде с baseline", gone)

	// Воскрешение: в beta создаётся ветка с тем же именем — новый коммит
	// ПОВЕРХ СТАРОЙ истории (p1 ещё в объектной базе beta).
	accSetBranch(t, rem["beta"], "phoenix", string(p1))
	p2 := accCommit(t, rem["beta"], "phoenix", "p2.txt", "phoenix v2")

	// Обрабатывается как новая ветка: без конфликтов и без последствий
	// завершённого удаления.
	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)
	if rep.Counts.BranchConflicts != 0 {
		t.Fatalf("BranchConflicts = %d: воскрешение после завершённого удаления не должно конфликтовать: %+v",
			rep.Counts.BranchConflicts, rep.Issues)
	}
	if len(rep.Issues) != 0 {
		t.Fatalf("не должно быть проблем «вечного конфликта»: %+v", rep.Issues)
	}
	// Ветка интегрирована и распространена во все remote; baseline создан заново.
	for _, name := range names {
		if got := accTip(t, rem[name], "phoenix"); got != string(p2) {
			t.Fatalf("%s/phoenix = %s, ожидался %s", name, got, p2)
		}
		if got := accBaseline(t, local, name, "phoenix"); got != string(p2) {
			t.Fatalf("baseline %s/phoenix = %s, ожидался созданный заново %s", name, got, p2)
		}
	}
	if got := accTip(t, local, "phoenix"); got != string(p2) {
		t.Fatalf("local/phoenix = %s, ожидался %s", got, p2)
	}
	// История: старый коммит + новый (воскрешение поверх старой истории:
	// main-base, p1, p2 — ветка Seed'илась от HEAD).
	if got := accCount(t, local, "phoenix"); got != 3 {
		t.Fatalf("коммитов в phoenix = %d, ожидалось 3 (main-base + p1 + p2)", got)
	}
	if !accAncestor(t, local, string(p1), string(p2)) {
		t.Fatalf("новая ветка не построена поверх старой истории (p1=%s)", p1)
	}
	// Стабилизация: ещё цикл — без действий.
	rep = accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)
	if c := rep.Counts; c.Pushes != 0 || c.CreatedLocal != 0 || c.Merges != 0 {
		t.Fatalf("повторный цикл должен быть без действий: %+v", c)
	}
}

// TestAcceptance25_4_UnrelatedHistories — §25.4: ветка с полностью
// несвязанной историей (независимые корневые коммиты в двух remote) при
// синхронизированной другой истории → ветка заблокирована с ошибкой
// UNRELATED_HISTORIES, ничего не пушится для неё, другие ветки живут.
func TestAcceptance25_4_UnrelatedHistories(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg)

	// Ветка alien с полностью несвязанными историями в alpha и beta
	// (независимые корневые коммиты — общей базы нет).
	ra := accOrphan(t, rem["alpha"], "alien", "root-a.txt", "alien root alpha")
	rb := accOrphan(t, rem["beta"], "alien", "root-b.txt", "alien root beta")
	// Другие ветки живут: изменение main в gamma.
	g1 := accCommit(t, rem["gamma"], "main", "g1.txt", "g1")
	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	if rep.Counts.BranchConflicts != 1 {
		t.Fatalf("BranchConflicts = %d, ожидался 1: %+v", rep.Counts.BranchConflicts, rep.Issues)
	}
	accRequireIssue(t, rep, stageIntegrate, "", "alien", "", "несвязанные истории")

	// Ветка заблокирована: tips конфликтующих remote не тронуты, в
	// gamma не появилась (ничего не пушится для этой ветки).
	if got := accTip(t, rem["alpha"], "alien"); got != string(ra) {
		t.Fatalf("alpha/alien = %s, ожидался %s (без принудительной перезаписи)", got, ra)
	}
	if got := accTip(t, rem["beta"], "alien"); got != string(rb) {
		t.Fatalf("beta/alien = %s, ожидался %s (без принудительной перезаписи)", got, rb)
	}
	if got := accTip(t, rem["gamma"], "alien"); got != "" {
		t.Fatalf("gamma/alien = %s: заблокированная ветка не должна публиковаться", got)
	}
	// Baseline для alien не создаётся (подтверждения нет).
	for _, name := range names {
		if got := accBaseline(t, local, name, "alien"); got != "" {
			t.Fatalf("baseline %s/alien = %s: создан без подтверждения", name, got)
		}
	}
	// Локальная ветка — от первого по имени remote (alpha).
	if got := accTip(t, local, "alien"); got != string(ra) {
		t.Fatalf("local/alien = %s, ожидался %s", got, ra)
	}

	// Другие ветки живут: main разошёлся во все remote.
	for _, name := range names {
		if got := accTip(t, rem[name], "main"); got != string(g1) {
			t.Fatalf("%s/main = %s, ожидался %s (изоляция веток)", name, got, g1)
		}
		if got := accBaseline(t, local, name, "main"); got != string(g1) {
			t.Fatalf("baseline %s/main = %s, ожидался %s", name, got, g1)
		}
	}
}

// TestAcceptanceK1_NoPushIntoDeletedRemote — случай K1: push не создаёт
// ветку в remote, где она DELETED (baseline существует). Локальная ветка
// содержит неопубликованные коммиты (§10.1): удаление запрещено, ветка
// живёт, но удаливший remote ветку НЕ получает (не воскрешается).
func TestAcceptanceK1_NoPushIntoDeletedRemote(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	gittest.Seed(t, rem["alpha"], "main", "main base")
	v1 := gittest.Seed(t, rem["alpha"], "victim", "victim base")
	accRun(t, cfg)

	// Локальные неопубликованные коммиты: beta продвигает victim, а
	// alpha и gamma отклоняют публикацию → local victim = x, baselines = v1.
	x := accCommit(t, rem["beta"], "victim", "x.txt", "beta advances victim")
	gittest.RejectPushHook(t, rem["alpha"])
	gittest.RejectPushHook(t, rem["gamma"])
	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	if got := accTip(t, local, "victim"); got != string(x) {
		t.Fatalf("local/victim = %s, ожидался %s (коммиты beta интегрированы)", got, x)
	}
	if got := accTip(t, rem["alpha"], "victim"); got != string(v1) {
		t.Fatalf("alpha/victim = %s, ожидался %s (публикация отклонена хуком)", got, v1)
	}

	// beta удаляет ветку; хуки сняты.
	gittest.DeleteBranch(t, rem["beta"], "victim")
	accRemovePushHook(t, rem["alpha"])
	accRemovePushHook(t, rem["gamma"])

	rep = accRun(t, cfg)
	// K1: push НЕ создаёт ветку в remote, где она DELETED (baseline есть).
	if got := accTip(t, rem["beta"], "victim"); got != "" {
		t.Fatalf("K1: beta/victim = %s: ветка воскрешена в удалившем её remote", got)
	}
	// Неопубликованные коммиты не теряются: alpha и gamma получают x.
	if got := accTip(t, rem["alpha"], "victim"); got != string(x) {
		t.Fatalf("alpha/victim = %s, ожидался %s", got, x)
	}
	if got := accTip(t, rem["gamma"], "victim"); got != string(x) {
		t.Fatalf("gamma/victim = %s, ожидался %s", got, x)
	}
	// Локальная ветка не удалена (неопубликованные изменения, §10.1).
	if got := accTip(t, local, "victim"); got != string(x) {
		t.Fatalf("local/victim = %s: удаление с неопубликованными коммитами запрещено", got)
	}
	// Подтверждения нет (beta без ветки) → baseline заморожен.
	for _, name := range names {
		if got := accBaseline(t, local, name, "victim"); got != string(v1) {
			t.Fatalf("baseline %s/victim = %s, ожидался %s", name, got, v1)
		}
	}
	accRequireStatus(t, rep, StatusPartial)
}
