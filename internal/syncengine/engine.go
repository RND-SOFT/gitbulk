// Package syncengine — движок двусторонней синхронизации Git-репозиториев
// по спецификации PROJECT.md: один постоянный локальный bare-репозиторий
// (точка интеграции) и N равноправных удалённых репозиториев.
//
// Структура пакета:
//   - state.go / decide.go — ЧИСТЫЕ функции сбора и анализа состояний
//     (вход: снапшот refs; выход: решения) — табличные юнит-тесты без git;
//   - integrate.go / push.go / tags.go / baseline.go — исполнение решений
//     через узкий интерфейс gitRepo (обёртка над gitapi.Repo; в тестах
//     подменяется моком);
//   - report.go — отчёт цикла (§19);
//   - engine.go — оркестрация цикла (§5).
package syncengine

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/logging"
)

// Коды возврата цикла (§19).
const (
	exitSuccess = 0 // SUCCESS
	exitPartial = 1 // PARTIAL_SUCCESS
	exitFailed  = 2 // FAILED
)

// Config — вход цикла: интеграционный репозиторий и его remote.
type Config struct {
	// Path — каталог постоянного локального bare-репозитория (точка
	// интеграции). Создаётся при отсутствии.
	Path string
	// Remotes — равноправные удалённые репозитории; не менее одного.
	Remotes []Remote
	// Timeout — таймаут сетевых git-команд; 0 — gitapi.DefaultNetworkTimeout.
	Timeout time.Duration
	// DryRun — ничего не отправлять в remote: push, удаление ветки и
	// отправка тега только логируются (с префиксом DRYRUN). Fetch и
	// локальная интеграция выполняются как обычно.
	DryRun bool
}

// Remote — один удалённый репозиторий цели.
type Remote struct {
	// Name — имя remote; становится ref-компонентом:
	// refs/remotes/<name>/heads/*, refs/sync/baseline/<name>/heads/*.
	Name string
	URL  string
}

// Validate проверяет вход цикла. Правила имени remote (допустимые символы,
// «..», суффикс .lock) дополнительно проверяет git-слой при настройке
// remote; здесь — только структурные инварианты.
func (c *Config) Validate() error {
	if strings.TrimSpace(c.Path) == "" {
		return fmt.Errorf("не задан путь интеграционного репозитория")
	}
	if len(c.Remotes) == 0 {
		return fmt.Errorf("требуется хотя бы один удалённый репозиторий")
	}
	// Имена уникальны без учёта регистра: remote превращается в ref-компонент,
	// а на case-insensitive файловых системах коллизия имён сломала бы refs.
	seen := make(map[string]string, len(c.Remotes))
	for i, r := range c.Remotes {
		if strings.TrimSpace(r.Name) == "" {
			return fmt.Errorf("remotes[%d]: не задано имя", i)
		}
		lower := strings.ToLower(r.Name)
		if first, dup := seen[lower]; dup {
			return fmt.Errorf("remotes[%d]: дубликат имени %q (без учёта регистра совпадает с %q)", i, r.Name, first)
		}
		seen[lower] = r.Name
		if strings.TrimSpace(r.URL) == "" {
			return fmt.Errorf("remotes[%d]: не задан URL (remote %q)", i, r.Name)
		}
	}
	return nil
}

// RunCycle — один цикл синхронизации (§5) и выход. Контекст — механизм
// graceful-остановки (SIGINT/SIGTERM приходит из CLI).
//
// Возвращает отчёт (всегда непустой) и ошибку: ошибка ≠ nil только при
// неверном входе, критическом сбое локального репозитория (§15.4 → статус
// FAILED) или прерывании по сигналу (статус PARTIAL_SUCCESS с issue
// «цикл прерван»).
func RunCycle(ctx context.Context, cfg *Config, log *slog.Logger) (*Report, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if log == nil {
		log = slog.Default()
	}
	c := newCycle(cfg, log)
	defer c.finish()

	// Шаг 1 (§5.1): локальный репозиторий. Open создаёт bare-репозиторий,
	// отключает gc.auto и устанавливает служебный HEAD (gitapi).
	repo, err := gitapi.Open(cfg.Path)
	if err != nil {
		c.critical(stagePrepare, err)
		return c.rep, err
	}
	repo.SetLogger(log)
	repo.SetNetworkTimeout(cfg.Timeout)
	c.repo = repo

	rep, err := c.run(ctx)
	if err != nil && c.criticalErr == nil && c.interrupted == nil {
		// run вернул ошибку, не зафиксированную как critical/interrupt —
		// фиксируем как критическую, чтобы отчёт был консистентен.
		c.critical(stagePrepare, err)
	}
	return rep, err
}

// branchResult — итог обработки ветки за цикл.
type branchResult struct {
	decision decisionKind
	// localTip — финальный локальный tip после шага 6 ("" — ветки нет).
	localTip gitapi.Hash
	// blocked — ветка заблокирована merge-конфликтом/UNRELATED (§9.3, §25.4).
	blocked bool
	// conflict — конфликтная ветка (merge-конфликт, UNRELATED или конфликт
	// удаления §10.2): не публикуется ни в один remote.
	conflict bool
	// propagated — удаление ветки распространялось в этом цикле.
	propagated bool
	// deferred — удаление отложено из-за UNKNOWN-remote (§25.2).
	deferred bool
}

// cycle — контекст исполнения одного цикла.
type cycle struct {
	cfg  *Config
	log  *slog.Logger
	repo gitRepo
	ctx  context.Context
	rep  *Report
	// dryRun — отправка в remote не выполняется (Config.DryRun).
	dryRun bool

	remotes  []Remote // remote конфигурации, отсортированные по имени
	fetchOK  map[string]bool
	verified map[string]bool
	// pushBlocked — remote с транспортной ошибкой проверки/отправки в шаге 7
	// (§25.1: недоступность remote блокирует его целиком, а не пару).
	// Ошибка самой отправки ветки остаётся парной (§25.1, строка 4).
	pushBlocked map[string]bool

	snap    *snapshot
	results map[string]*branchResult

	conflictTags map[string]bool

	criticalErr        error
	interrupted        error
	unconfirmedChanges bool
	finished           bool
}

func newCycle(cfg *Config, log *slog.Logger) *cycle {
	remotes := slices.Clone(cfg.Remotes)
	slices.SortFunc(remotes, func(a, b Remote) int { return strings.Compare(a.Name, b.Name) })
	return &cycle{
		cfg:          cfg,
		log:          log,
		dryRun:       cfg.DryRun,
		rep:          &Report{StartedAt: time.Now(), DryRun: cfg.DryRun},
		remotes:      remotes,
		fetchOK:      map[string]bool{},
		verified:     map[string]bool{},
		pushBlocked:  map[string]bool{},
		results:      map[string]*branchResult{},
		conflictTags: map[string]bool{},
	}
}

// allRemotes — имена remote конфигурации в порядке имени (детерминизм, §9.2).
func (c *cycle) allRemotes() []string {
	names := make([]string, len(c.remotes))
	for i, r := range c.remotes {
		names[i] = r.Name
	}
	return names
}

// okRemotes — имена remote с успешным fetch (§6.1: только с ними работаем).
func (c *cycle) okRemotes() []string {
	var out []string
	for _, r := range c.allRemotes() {
		if c.fetchOK[r] {
			out = append(out, r)
		}
	}
	return out
}

// stop — цикл прерван (критическая ошибка или сигнал остановки).
func (c *cycle) stop() bool { return c.criticalErr != nil || c.interrupted != nil }

// exitErr — ошибка цикла (critical имеет приоритет).
func (c *cycle) exitErr() error {
	if c.criticalErr != nil {
		return c.criticalErr
	}
	return c.interrupted
}

// interrupt — прерывание цикла (SIGINT/SIGTERM через контекст cli):
// выполненные операции сохраняются, остальные повторятся при следующем
// запуске (§3.4). Статус цикла — PARTIAL_SUCCESS (issue «цикл прерван»).
func (c *cycle) interrupt(err error) {
	if c.interrupted == nil {
		c.interrupted = err
		c.addIssue(Issue{
			Stage:   stageInterrupt,
			Message: "цикл прерван сигналом остановки: выполненные операции сохранены, остальные будут повторены при следующем запуске",
		})
		c.log.Warn("цикл прерван", phaseAttr(stageInterrupt), slog.Any("error", err), logging.MarkError())
	}
}

// critical — критическая ошибка локального репозитория (§15.4): дальнейшая
// работа небезопасна, цикл завершается со статусом FAILED. Если контекст уже
// отменён, «ошибка» на деле вызвана остановкой (git-процесс убит отменой) —
// квалифицируем как прерывание, а не как повреждение репозитория.
func (c *cycle) critical(stage string, err error) {
	if c.ctx != nil && c.ctx.Err() != nil {
		c.interrupt(c.ctx.Err())
		return
	}
	if c.criticalErr == nil {
		c.criticalErr = err
		c.addIssue(Issue{
			Stage:   stage,
			Message: "критическая ошибка локального репозитория (§15.4): " + err.Error(),
		})
		c.log.Error("критическая ошибка цикла: цикл остановлен", phaseAttr(stage), slog.Any("error", err))
	}
}

// addIssue — фиксация проблемы (§19) + warn в лог.
func (c *cycle) addIssue(iss Issue) {
	// §3.4: повторная попытка всех незавершённых операций — следующий запуск.
	iss.WillRetry = true
	c.rep.Issues = append(c.rep.Issues, iss)
	c.log.Warn("проблема синхронизации: "+iss.Message,
		append(logAttrs(iss.Stage, iss.Remote, iss.Branch, iss.Tag), logging.MarkError())...)
}

// dryRunSkip — dry run (Config.DryRun): отправка в remote (push, удаление
// ветки, отправка тега) не выполняется, только логируется с префиксом
// DRYRUN. Возвращает true, если операцию нужно пропустить; счётчики
// успешных отправок при этом не растут, а неподтверждённые изменения не
// считаются проблемой (см. verifyAndUpdateBaselines).
//
// Dry run не отменяет ЛОКАЛЬНЫЕ операции: интеграция (refs/heads, merge-
// коммиты) и удаление локальной ветки при распространении удаления
// выполняются как обычно — это состояние интеграционного репозитория
// следующего запуска. Baseline обновляется только по реальному
// подтверждению remote, поэтому в dry run остаётся прежним.
//
// attrs — атрибуты записи (logAttrs: phase, remote, ветка/тег).
func (c *cycle) dryRunSkip(attrs []any, format string, args ...any) bool {
	if !c.dryRun {
		return false
	}
	c.log.Info("DRYRUN: "+fmt.Sprintf(format, args...), attrs...)
	return true
}

// run — исполнение шагов 1–9 цикла (§5) через внедрённый gitRepo.
// Вызывается из RunCycle (реальный gitapi.Repo) и из тестов (мок).
func (c *cycle) run(ctx context.Context) (*Report, error) {
	c.ctx = ctx
	if err := ctx.Err(); err != nil {
		c.interrupt(err)
		return c.rep, err
	}

	// Шаг 1 (§5.1): проверка локального репозитория (§25.6 — восстановление
	// после аварийного завершения предыдущего запуска).
	if err := c.repo.Health(ctx); err != nil {
		c.critical(stagePrepare, err)
		return c.rep, err
	}
	c.log.Info("цикл синхронизации начат", phaseAttr(stagePrepare), slog.String("репозиторий", c.cfg.Path))

	// Шаг 1 (продолжение): настройка remote (§4.1). Ошибка настройки remote
	// приравнивается к недоступности: состояние веток UNKNOWN (§6.1, §15.1),
	// остальные remote продолжают.
	for _, r := range c.remotes {
		if err := c.repo.EnsureRemote(r.Name, r.URL); err != nil {
			c.fetchOK[r.Name] = false
			c.addIssue(Issue{
				Remote:  r.Name,
				Stage:   stagePrepare,
				Message: "не удалось настроить remote: " + err.Error(),
			})
			continue
		}
		c.fetchOK[r.Name] = true
	}

	// Шаг 2 (§6): fetch. Ошибка → remote недоступен: его tracking refs
	// нигде не читаются, состояние веток UNKNOWN, в него не пушится (§6.1).
	for _, r := range c.remotes {
		if !c.fetchOK[r.Name] {
			continue
		}
		if err := ctx.Err(); err != nil {
			c.interrupt(err)
			return c.rep, err
		}
		if err := c.repo.Fetch(ctx, r.Name); err != nil {
			c.fetchOK[r.Name] = false
			c.addIssue(Issue{
				Remote:  r.Name,
				Stage:   stageFetch,
				Message: "не удалось получить данные remote: " + err.Error(),
			})
			continue
		}
		c.log.Info("данные remote получены", logAttrs(stageFetch, r.Name, "", "")...)
	}
	if c.stop() {
		return c.rep, c.exitErr()
	}

	// Шаги 3–4 (§7, §8): сбор состояний.
	snap, err := loadSnapshot(ctx, c.repo, c.allRemotes(), c.fetchOK)
	if err != nil {
		c.critical(stageDecide, err)
		return c.rep, err
	}
	c.snap = snap
	c.log.Info("состояние синхронизации собрано", phaseAttr(stageDecide),
		slog.Int("веток", len(snap.Branches)), slog.Int("remote", len(snap.Remotes)))

	// Шаги 5–6: решения по веткам, интеграция и распространение удалений.
	for _, name := range snap.branchNames() {
		if c.stop() {
			break
		}
		if err := ctx.Err(); err != nil {
			c.interrupt(err)
			break
		}
		bv := snap.Branches[name]
		d := decideBranch(bv)
		c.log.Debug("решение по ветке",
			append(logAttrs(stageDecide, "", name, ""), slog.String("решение", string(d.Kind)))...)

		res := &branchResult{decision: d.Kind, localTip: bv.Local}
		switch d.Kind {
		case decisionDeferredDelete:
			// §25.2: удаление отложено — никаких операций с веткой (не пушить,
			// не удалять локально, baseline не трогать: распространять нечего).
			res.deferred = true
		case decisionFinalizeDelete:
			// Финализация удаления — в шаге 9 после верификации отсутствия.
		case decisionPropagateDelete:
			c.propagateDelete(ctx, bv)
			res.localTip = "" // локальная ветка удалена (или отсутствовала)
			res.propagated = true
		default: // decisionIntegrate и decisionDeleteConflict
			if d.Kind == decisionDeleteConflict {
				// §10.2, §25.3-A: интегрируем локально, но НИКУДА не пушим.
				res.conflict = true
				c.addIssue(Issue{Branch: name, Stage: stageDelete, Message: deleteConflictMessage(d)})
			}
			tip, blocked := c.integrateBranch(ctx, bv)
			res.localTip = tip
			res.blocked = blocked
			if blocked {
				res.conflict = true
			}
		}
		c.results[name] = res
	}
	if c.stop() {
		return c.rep, c.exitErr()
	}

	// Шаг 7 (§11): push неконфликтных живых веток (не удалённых в этом цикле
	// и не отложенного удаления — они не проходят фильтр decision).
	for _, name := range snap.branchNames() {
		if c.stop() {
			break
		}
		if err := ctx.Err(); err != nil {
			c.interrupt(err)
			break
		}
		res := c.results[name]
		if res == nil || res.decision != decisionIntegrate || res.conflict || res.localTip == "" {
			continue
		}
		c.pushBranch(ctx, snap.Branches[name], res.localTip)
	}
	if c.stop() {
		return c.rep, c.exitErr()
	}

	// Шаг 8 (§13): теги.
	c.syncTags(ctx)
	if c.stop() {
		return c.rep, c.exitErr()
	}

	// Шаг 9 (§12): верификация и baseline (итоговый отчёт — шаг 10 —
	// формируется в finish()).
	c.verifyAndUpdateBaselines(ctx)

	return c.rep, c.exitErr()
}
