package syncengine

// acceptance_errors_test.go — приёмочные e2e-сценарии §23.7–§23.11
// (PROJECT.md): конфликты удаления, частичные удаления/push,
// недоступный remote и конкурентное изменение перед push.
//
// Ключевая идея проверок: успешные операции не откатываются,
// baseline не обновляется без полного подтверждения, повторные
// циклы добивают незавершённое.

import (
	"path/filepath"
	"testing"

	"github.com/RnD-Soft/gitbulk/internal/gittest"
)

// TestAcceptance23_7_DeleteConflict — §23.7 «Конфликт удаления»: один
// remote удаляет ветку, в другом — новые коммиты относительно baseline →
// ветка НЕ удалена нигде (tips остальных не тронуты), конфликт в отчёте,
// новые коммиты интегрированы локально.
func TestAcceptance23_7_DeleteConflict(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	gittest.Seed(t, rem["alpha"], "main", "main base")
	victim := gittest.Seed(t, rem["alpha"], "victim", "victim base")
	accRun(t, cfg)

	// alpha удаляет victim; beta коммитит в victim относительно baseline.
	gittest.DeleteBranch(t, rem["alpha"], "victim")
	kept := accCommit(t, rem["beta"], "victim", "kept.txt", "kept work")
	// Независимое изменение другой ветки (проверка изоляции).
	mainNext := accCommit(t, rem["gamma"], "main", "m.txt", "main change")

	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	if rep.Counts.BranchConflicts != 1 {
		t.Fatalf("BranchConflicts = %d, ожидался 1: %+v", rep.Counts.BranchConflicts, rep.Issues)
	}
	accRequireIssue(t, rep, stageDelete, "", "victim", "", "конфликт удаления")

	// Ветка НЕ удалена нигде (кроме удалившего alpha) и не перезаписана.
	if got := accTip(t, rem["alpha"], "victim"); got != "" {
		t.Fatalf("alpha/victim = %s: ветка не должна воскрешаться в удалившем remote", got)
	}
	if got := accTip(t, rem["beta"], "victim"); got != string(kept) {
		t.Fatalf("beta/victim = %s, ожидался %s (tips остальных не тронуты)", got, kept)
	}
	if got := accTip(t, rem["gamma"], "victim"); got != string(victim) {
		t.Fatalf("gamma/victim = %s, ожидался %s (tips остальных не тронуты)", got, victim)
	}
	// Новые коммиты интегрированы локально: локальная ветка содержит их.
	if got := accTip(t, local, "victim"); got != string(kept) {
		t.Fatalf("local/victim = %s, ожидался %s (изменения не отбрасываются)", got, kept)
	}
	// Baseline заморожен: удаление не подтверждено и не распространено.
	for _, name := range names {
		if got := accBaseline(t, local, name, "victim"); got != string(victim) {
			t.Fatalf("baseline %s/victim = %s, ожидался замороженный %s", name, got, victim)
		}
	}
	// Другие ветки продолжают синхронизироваться.
	for _, name := range names {
		if got := accTip(t, rem[name], "main"); got != string(mainNext) {
			t.Fatalf("%s/main = %s, ожидался %s (изоляция веток)", name, got, mainNext)
		}
	}
}

// TestAcceptance23_8_PartialDeletion — §23.8 «Частичное удаление»:
// удаление в нескольких remote прошло, один отклоняет (denyDeletes) →
// успешные удаления сохранены, baseline НЕ очищен, повторный цикл
// продолжает операцию; после снятия запрета — завершение.
func TestAcceptance23_8_PartialDeletion(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	gittest.Seed(t, rem["alpha"], "main", "main base")
	victim := gittest.Seed(t, rem["alpha"], "obsolete", "obsolete base")
	accRun(t, cfg)

	// alpha удаляет ветку; gamma «серверно» отклоняет удаления веток.
	gittest.DeleteBranch(t, rem["alpha"], "obsolete")
	accDenyDeletes(t, rem["gamma"], true)

	// Цикл 1: удаление выполнено в beta, gamma отказал.
	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	accRequireIssue(t, rep, stageDelete, "gamma", "obsolete", "", "не удалось удалить ветку")
	if rep.Counts.PushDeletes != 1 {
		t.Fatalf("PushDeletes = %d, ожидался 1 (только beta)", rep.Counts.PushDeletes)
	}
	// Успешные удаления сохранены (не откатываются).
	if got := accTip(t, rem["alpha"], "obsolete"); got != "" {
		t.Fatalf("alpha: ветка должна отсутствовать")
	}
	if got := accTip(t, rem["beta"], "obsolete"); got != "" {
		t.Fatalf("beta: успешное удаление откатилось: ветка = %s", got)
	}
	// Отказавший remote сохранил ветку; локальная ветка удалена.
	if got := accTip(t, rem["gamma"], "obsolete"); got != string(victim) {
		t.Fatalf("gamma/obsolete = %s, ожидался %s", got, victim)
	}
	if got := accTip(t, local, "obsolete"); got != "" {
		t.Fatalf("local/obsolete = %s: локальная ветка должна быть удалена", got)
	}
	// Baseline НЕ очищен: удаление не завершено (§10.4).
	for _, name := range names {
		if got := accBaseline(t, local, name, "obsolete"); got != string(victim) {
			t.Fatalf("baseline %s/obsolete = %s, ожидался сохранённый %s", name, got, victim)
		}
	}

	// Повторный цикл (запрет ещё действует): операция продолжается,
	// отказ пары честно фиксируется, успешные удаления НЕ откатываются.
	rep = accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	accRequireIssue(t, rep, stageDelete, "gamma", "obsolete", "", "")
	if got := accTip(t, rem["beta"], "obsolete"); got != "" {
		t.Fatalf("beta: успешное удаление откатилось при повторе: ветка = %s", got)
	}
	if got := accTip(t, rem["gamma"], "obsolete"); got != string(victim) {
		t.Fatalf("gamma/obsolete = %s: удаление не должно выполняться при отказе", got)
	}
	for _, name := range names {
		if got := accBaseline(t, local, name, "obsolete"); got != string(victim) {
			t.Fatalf("baseline %s/obsolete = %s, ожидался %s", name, got, victim)
		}
	}

	// Запрет снят → следующий цикл завершает удаление и финализирует baseline.
	accDenyDeletes(t, rem["gamma"], false)
	rep = accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)
	for _, name := range names {
		if got := accTip(t, rem[name], "obsolete"); got != "" {
			t.Fatalf("%s/obsolete = %s: удаление должно завершиться", name, got)
		}
		if got := accBaseline(t, local, name, "obsolete"); got != "" {
			t.Fatalf("baseline %s/obsolete = %s: должен быть удалён после подтверждения", name, got)
		}
	}
	if got := accTip(t, local, "obsolete"); got != "" {
		t.Fatalf("local/obsolete = %s: ветка должна быть удалена", got)
	}
}

// TestAcceptance23_9_PartialPush — §23.9 «Частичный push»: интегрированные
// изменения; один remote принимает, другой отклоняет (хук) → успешные push
// не откатываются, baseline не обновлён; после снятия хука следующий цикл
// повторяет, завершает и обновляет baseline.
func TestAcceptance23_9_PartialPush(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	base := gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg)

	y1 := accCommit(t, rem["alpha"], "main", "y1.txt", "integrated change")
	gittest.RejectPushHook(t, rem["beta"]) // beta отклоняет push

	// Цикл 2: gamma приняла, beta отказал.
	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	accRequireIssue(t, rep, stagePush, "beta", "main", "", "ошибка отправки ветки")
	// Успешные push не откатываются.
	if got := accTip(t, rem["alpha"], "main"); got != string(y1) {
		t.Fatalf("alpha/main = %s, ожидался %s", got, y1)
	}
	if got := accTip(t, rem["gamma"], "main"); got != string(y1) {
		t.Fatalf("gamma/main = %s, ожидался %s (успешный push не откатывается)", got, y1)
	}
	// Отказавший remote не изменён.
	if got := accTip(t, rem["beta"], "main"); got != string(base) {
		t.Fatalf("beta/main = %s, ожидался %s", got, base)
	}
	// Локальная интеграция сохранена; baseline не обновлён ни у кого.
	if got := accTip(t, local, "main"); got != string(y1) {
		t.Fatalf("local/main = %s, ожидался %s", got, y1)
	}
	for _, name := range names {
		if got := accBaseline(t, local, name, "main"); got != string(base) {
			t.Fatalf("baseline %s/main = %s, ожидался %s (нет полного подтверждения)", name, got, base)
		}
	}

	// Хук снят → следующий цикл добивает отправку и подтверждает baseline.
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
	// Без дублирующих коммитов: история — ровно base + y1.
	if got := accCount(t, local, "main"); got != 2 {
		t.Fatalf("коммитов в main = %d, ожидалось 2 (без повторных merge)", got)
	}
}

// TestAcceptance23_10_UnavailableRemote — §23.10 «Недоступный remote»:
// один remote с битым URL + у остальных новые изменения → доступные
// синхронизируются между собой; недоступный не считается подтверждённым
// (baseline не обновлён ни у кого, включая доступные); после
// восстановления URL — подтверждение и baseline.
func TestAcceptance23_10_UnavailableRemote(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta", "gamma"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	base := gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg)

	y1 := accCommit(t, rem["alpha"], "main", "y1.txt", "change while beta down")

	// Ломаем URL beta: несуществующий путь → ошибка fetch (§6.1).
	accSetURL(t, cfg, "beta", filepath.Join(t.TempDir(), "missing.git"))

	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	accRequireIssue(t, rep, stageFetch, "beta", "", "", "не удалось получить данные remote")
	if rs := accRemoteStatus(rep, "beta"); rs == nil || rs.FetchOK || rs.Verified {
		t.Fatalf("beta в отчёте должен быть недоступен: %+v", rs)
	}
	// Доступные remote синхронизированы между собой.
	if got := accTip(t, rem["alpha"], "main"); got != string(y1) {
		t.Fatalf("alpha/main = %s, ожидался %s", got, y1)
	}
	if got := accTip(t, rem["gamma"], "main"); got != string(y1) {
		t.Fatalf("gamma/main = %s, ожидался %s (доступные продолжают синхронизацию)", got, y1)
	}
	if got := accTip(t, local, "main"); got != string(y1) {
		t.Fatalf("local/main = %s, ожидался %s", got, y1)
	}
	// Недоступный remote не тронут.
	if got := accTip(t, rem["beta"], "main"); got != string(base) {
		t.Fatalf("beta/main = %s, ожидался %s", got, base)
	}
	// Baseline не обновлён НИ У КОГО (включая доступные): подтверждения
	// от всех N remote нет (§12.3).
	for _, name := range names {
		if got := accBaseline(t, local, name, "main"); got != string(base) {
			t.Fatalf("baseline %s/main = %s, ожидался прежний %s (недоступный remote не подтверждён)", name, got, base)
		}
	}

	// Пока beta недоступен, повторный цикл ничего не подтверждает (идемпотентность).
	rep = accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	for _, name := range names {
		if got := accBaseline(t, local, name, "main"); got != string(base) {
			t.Fatalf("baseline %s/main = %s, ожидался %s", name, got, base)
		}
	}

	// Восстановление URL → синхронизация завершается, baseline обновлён.
	accSetURL(t, cfg, "beta", rem["beta"])
	rep = accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)
	if got := accTip(t, rem["beta"], "main"); got != string(y1) {
		t.Fatalf("beta/main = %s, ожидался %s", got, y1)
	}
	for _, name := range names {
		if got := accBaseline(t, local, name, "main"); got != string(y1) {
			t.Fatalf("baseline %s/main = %s, ожидался %s", name, got, y1)
		}
	}
}

// TestAcceptance23_11_RaceBeforePush — §23.11 «Конкурентное изменение
// перед push»: после fetch (внутри цикла) remote-ветка меняется до
// отправки. Эмулируется post-receive-хуком: успешный push ветки-триггера
// (sorted-порядок — раньше main) конкурентно перемещает beta/main на
// коммит, неизвестный движку на момент fetch. Сервис обязан обнаружить
// расхождение свежим pre-check (§11.1) и НЕ выполнить небезопасную
// отправку: никакого force, beta/main не перезаписан, пара блокируется,
// статус PARTIAL. Следующий цикл безопасно интегрирует и завершает.
func TestAcceptance23_11_RaceBeforePush(t *testing.T) {
	t.Parallel()
	names := []string{"alpha", "beta"}
	rem, local := accCluster(t, names...)
	cfg := buildCfg(t, local, accCfgRemotes(rem, names...)...)

	base := gittest.Seed(t, rem["alpha"], "main", "base")
	accRun(t, cfg)

	// Материал «гонки»: коммит beta, который движок не увидит на fetch
	// (на отдельной ветке), плюс обычные изменения в alpha.
	raceTip := gittest.Seed(t, rem["beta"], "zzz-race", "race change")
	y1 := accCommit(t, rem["alpha"], "main", "y1.txt", "y1")
	accCommit(t, rem["alpha"], "aaa", "aaa.txt", "trigger branch") // триггер хука

	// Хук: при успешном пуш ветки aaa ветка main в beta конкурентно
	// «перепрыгивает» на zzz-race — изменение ВНУТРИ цикла, после fetch.
	accRaceHook(t, rem["beta"], "aaa", "main", "zzz-race")

	rep := accRun(t, cfg)
	accRequireStatus(t, rep, StatusPartial)
	accRequireIssue(t, rep, stagePush, "beta", "main", "", "конкурентное изменение ветки после fetch")

	// Отправка НЕ выполнена: beta/main остался на race-tip — force нет.
	if got := accTip(t, rem["beta"], "main"); got != string(raceTip) {
		t.Fatalf("beta/main = %s, ожидался %s: небезопасная отправка без force не должна выполняться", got, raceTip)
	}
	if got := accTip(t, rem["alpha"], "main"); got != string(y1) {
		t.Fatalf("alpha/main = %s, ожидался %s", got, y1)
	}
	if got := accTip(t, local, "main"); got != string(y1) {
		t.Fatalf("local/main = %s, ожидался %s", got, y1)
	}
	// Baseline не обновлён (подтверждения нет).
	for _, name := range names {
		if got := accBaseline(t, local, name, "main"); got != string(base) {
			t.Fatalf("baseline %s/main = %s, ожидался %s", name, got, base)
		}
	}

	// Следующий цикл: повторная интеграция (merge y1 + race) — безопасно,
	// без force; завершение и подтверждение.
	rep = accRun(t, cfg)
	accRequireStatus(t, rep, StatusSuccess)
	merged := accTip(t, local, "main")
	if merged == "" || merged == string(y1) || merged == string(raceTip) {
		t.Fatalf("local/main = %s: ожидался merge-коммит обоих изменений", merged)
	}
	if !accAncestor(t, local, string(y1), merged) || !accAncestor(t, local, string(raceTip), merged) {
		t.Fatalf("merge %s не содержит обе стороны (y1=%s, race=%s)", merged, y1, raceTip)
	}
	for _, name := range names {
		if got := accTip(t, rem[name], "main"); got != merged {
			t.Fatalf("%s/main = %s, ожидался %s", name, got, merged)
		}
		if got := accBaseline(t, local, name, "main"); got != merged {
			t.Fatalf("baseline %s/main = %s, ожидался %s", name, got, merged)
		}
	}
}
