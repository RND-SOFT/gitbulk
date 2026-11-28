package syncengine

import (
	"log/slog"
	"strings"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/logging"
)

// Status — итоговый статус запуска (§19): SUCCESS / PARTIAL_SUCCESS / FAILED.
type Status string

const (
	// StatusSuccess — все операции завершены успешно (§19).
	StatusSuccess Status = "SUCCESS"
	// StatusPartial — часть операций завершена, есть ошибки или
	// неподтверждённые изменения (§19).
	StatusPartial Status = "PARTIAL_SUCCESS"
	// StatusFailed — запуск не смог безопасно продолжить работу из-за
	// критической ошибки локального репозитория (§15.4).
	StatusFailed Status = "FAILED"
)

// Имена этапов синхронизации — значения Issue.Stage и атрибут phase в логах.
const (
	stagePrepare   = "prepare"   // шаг 1: открытие/проверка репозитория, настройка remote
	stageFetch     = "fetch"     // шаг 2
	stageDecide    = "decide"    // шаги 3–5
	stageIntegrate = "integrate" // шаг 6
	stageDelete    = "delete"    // распространение/конфликты удаления (§10)
	stagePush      = "push"      // шаг 7
	stageTags      = "tags"      // шаг 8
	stageVerify    = "verify"    // шаг 9: ls-remote верификация
	stageBaseline  = "baseline"  // шаг 9: транзакция baseline (§25.6)
	stageReport    = "report"    // шаг 10
	stageInterrupt = "interrupt" // прерывание цикла (SIGINT/SIGTERM)
)

// Issue — одна проблема цикла (§19: remote, ветка/тег, этап, описание,
// повторная попытка). Все незавершённые операции повторяются следующим
// запуском (§3.4), поэтому WillRetry всегда true.
type Issue struct {
	Remote    string // remote, если ошибка относится к конкретному remote
	Branch    string // ветка, если ошибка относится к конкретной ветке
	Tag       string // тег, если ошибка относится к конкретному тегу
	Stage     string // этап синхронизации (см. stage*)
	Message   string // описание ошибки
	WillRetry bool   // будет ли повторная попытка в следующем запуске
}

// Counts — счётчики цикла (§19).
//
// Semantics:
//   - Branches — количество обнаруженных веток (§7);
//   - CreatedLocal — локальных веток создано движком;
//   - Modified — существующих веток изменило локальный tip (ff/merge);
//   - Deleted — локальных веток удалено (распространение удаления §10);
//   - Merges — успешных интеграций: merge-коммиты + fast-forward (§9.1);
//   - Pushes / PushDeletes — успешных отправок веток / удалений веток;
//   - BranchConflicts — веток в конфликтном состоянии (merge-конфликт,
//     несвязанные истории, конфликт удаления);
//   - TagsPushed — успешных отправок тегов (PushTag);
//   - TagsConflicts — конфликтных тегов (различные OID, §13.4);
//   - Errors — количество issues.
type Counts struct {
	Branches        int
	CreatedLocal    int
	Modified        int
	Deleted         int
	Merges          int
	Pushes          int
	PushDeletes     int
	BranchConflicts int
	TagsPushed      int
	TagsConflicts   int
	Errors          int
}

// RemoteStatus — состояние одного remote за цикл (§19: fetch + верификация).
type RemoteStatus struct {
	Name     string
	FetchOK  bool
	Verified bool
}

// Report — отчёт о цикле синхронизации (§19).
type Report struct {
	StartedAt  time.Time
	FinishedAt time.Time
	Remotes    []RemoteStatus
	Counts     Counts
	// Baselines — человекочитаемые действия по baseline за цикл
	// («b main: обновлён», «b feature: удалён», «b fix: не тронут (…)»).
	Baselines []string
	Issues    []Issue
	Status    Status
	// DryRun — цикл выполнен без отправки в remote (Config.DryRun).
	DryRun bool
}

// ExitCode — код возврата: 0 SUCCESS, 1 PARTIAL_SUCCESS, 2 FAILED (§19).
// Незавершённый отчёт (без статуса) трактуется как FAILED.
func (r *Report) ExitCode() int {
	switch r.Status {
	case StatusSuccess:
		return exitSuccess
	case StatusPartial:
		return exitPartial
	default:
		return exitFailed
	}
}

// phaseAttr — базовый атрибут фазы для записей лога.
func phaseAttr(phase string) slog.Attr { return slog.String("phase", phase) }

// logAttrs — атрибуты [phase remote branch tag] с пропусками пустых значений
// (формат логгера: [phase=fetch remote=github ветка=main]).
func logAttrs(phase, remote, branch, tag string) []any {
	attrs := []any{phaseAttr(phase)}
	if remote != "" {
		attrs = append(attrs, slog.String("remote", remote))
	}
	if branch != "" {
		attrs = append(attrs, slog.String("ветка", branch))
	}
	if tag != "" {
		attrs = append(attrs, slog.String("тег", tag))
	}
	return attrs
}

// truncateRunes — укорачивание длинной диагностики с многоточием.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// finish — шаг 10 (§19): финализация отчёта и человекочитаемая сводка в лог.
// Вызывается один раз (RunCycle/тесты — через defer).
func (c *cycle) finish() {
	if c.finished {
		return
	}
	c.finished = true
	rep := c.rep
	rep.FinishedAt = time.Now()

	for _, r := range c.allRemotes() {
		rep.Remotes = append(rep.Remotes, RemoteStatus{
			Name:     r,
			FetchOK:  c.fetchOK[r],
			Verified: c.verified[r],
		})
	}
	if c.snap != nil {
		rep.Counts.Branches = len(c.snap.Branches)
	}
	for _, res := range c.results {
		if res.conflict {
			rep.Counts.BranchConflicts++
		}
	}
	rep.Counts.TagsConflicts = len(c.conflictTags)
	rep.Counts.Errors = len(rep.Issues)

	switch {
	case c.criticalErr != nil:
		rep.Status = StatusFailed // §15.4
	case len(rep.Issues) > 0 || c.unconfirmedChanges:
		rep.Status = StatusPartial // §19: ошибки или неподтверждённые изменения
	default:
		rep.Status = StatusSuccess
	}
	// Прерванный цикл всегда содержит issue «цикл прерван» → PARTIAL_SUCCESS.

	c.logSummary()
}

// logSummary — сводка цикла в лог (info): счётчики, remote, baseline, issues.
func (c *cycle) logSummary() {
	rep := c.rep
	cnt := rep.Counts
	log := c.log
	summary := logging.MarkReport()
	if rep.Status != StatusSuccess {
		summary = logging.MarkError()
	}
	log.Info("итог цикла: "+string(rep.Status),
		phaseAttr(stageReport),
		summary,
		slog.String("длительность", rep.FinishedAt.Sub(rep.StartedAt).Round(time.Millisecond).String()))
	if rep.DryRun {
		log.Info("dry run: отправка в remote не выполнялась", phaseAttr(stageReport))
	}
	log.Info("счётчики",
		phaseAttr(stageReport),
		slog.Int("веток", cnt.Branches),
		slog.Int("создано_локально", cnt.CreatedLocal),
		slog.Int("изменено", cnt.Modified),
		slog.Int("удалено", cnt.Deleted),
		slog.Int("слияний", cnt.Merges),
		slog.Int("push", cnt.Pushes),
		slog.Int("push_удалений", cnt.PushDeletes),
		slog.Int("конфликтных_веток", cnt.BranchConflicts),
		slog.Int("тегов_отправлено", cnt.TagsPushed),
		slog.Int("конфликтных_тегов", cnt.TagsConflicts),
		slog.Int("ошибок", cnt.Errors))
	for _, rs := range rep.Remotes {
		log.Info("remote: fetch="+boolRu(rs.FetchOK)+" проверен(ls-remote)="+boolRu(rs.Verified),
			phaseAttr(stageReport), slog.String("remote", rs.Name))
	}
	for _, note := range rep.Baselines {
		log.Info("baseline: "+note, phaseAttr(stageReport))
	}
	for _, iss := range rep.Issues {
		parts := []string{"[" + iss.Stage + "]"}
		if iss.Remote != "" {
			parts = append(parts, "remote="+iss.Remote)
		}
		if iss.Branch != "" {
			parts = append(parts, "ветка="+iss.Branch)
		}
		if iss.Tag != "" {
			parts = append(parts, "тег="+iss.Tag)
		}
		retry := "нет"
		if iss.WillRetry {
			retry = "да"
		}
		log.Warn("проблема: "+iss.Message+" ("+strings.Join(parts, " ")+"; повторная попытка в следующем запуске: "+retry+")",
			phaseAttr(stageReport), logging.MarkError())
	}
}

// boolRu — да/нет для человекочитаемых строк отчёта.
func boolRu(b bool) string {
	if b {
		return "да"
	}
	return "нет"
}
