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
//   - engine.go — оркестрация цикла (§5) и режимы запуска.
package syncengine

import (
	"context"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/logging"
)

// Коды возврата режима sync (§19).
const (
	exitSuccess = 0 // SUCCESS
	exitPartial = 1 // PARTIAL_SUCCESS
	exitFailed  = 2 // FAILED
)

// Options — параметры режима sync на уровне Run.
type Options struct {
	// LogLevel — уровень логирования, уже разобранный уровнем выше (CLI/ENV).
	LogLevel slog.Level
	// Interval: >0 — циклы с фиксированным интервалом; 0 — интервал берётся
	// из schedule конфигурации; нигде не задан — один цикл.
	Interval time.Duration
}

// Run — полная работа режима sync (§3.1): загрузка конфигурации, логгер,
// циклы синхронизации. Возвращает код возврата: 0 SUCCESS, 1 PARTIAL_SUCCESS,
// 2 FAILED (§19).
//
// Конфигурация читается ОДИН РАЗ перед первым циклом: изменение конфига
// требует рестарта утилиты. Интервалы: CLI --interval > schedule конфига >
// одиночный цикл. В циклическом режиме между циклами ожидание тикера
// с проверкой контекста (graceful SIGINT/SIGTERM — контекст приходит из cli).
// Возврат — код последнего завершённого цикла.
func Run(ctx context.Context, cfgPath string, o Options) (int, error) {
	// Уровень передан уже разобранным; обратная конвертация в имя уровня
	// (промежуточные уровни slog срезаются до info — см. logging.ParseLevel).
	log := logging.New(o.LogLevel.String(), os.Stdout)

	cfg, err := config.LoadSync(cfgPath)
	if err != nil {
		log.Error("не удалось загрузить конфигурацию", phaseAttr(stagePrepare),
			slog.String("конфиг", cfgPath), slog.Any("error", err))
		return exitFailed, err
	}
	if err := cfg.Validate(); err != nil {
		log.Error("конфигурация некорректна", phaseAttr(stagePrepare),
			slog.String("конфиг", cfgPath), slog.Any("error", err))
		return exitFailed, err
	}
	if err := gitapi.CheckGitVersion(); err != nil {
		log.Error("проверка версии git не пройдена", phaseAttr(stagePrepare), slog.Any("error", err))
		return exitFailed, err
	}

	interval := resolveInterval(o, cfg)
	if interval > 0 {
		log.Info("циклический режим синхронизации (изменение конфигурации требует рестарта)",
			phaseAttr(stagePrepare), slog.String("interval", interval.String()))
	} else {
		log.Info("одиночный цикл синхронизации", phaseAttr(stagePrepare))
	}

	last := exitSuccess
	for {
		rep, err := RunCycle(ctx, cfg, log)
		if rep != nil {
			last = rep.ExitCode()
		}
		if err != nil {
			if ctx.Err() != nil {
				// Прерывание по сигналу: выполненные операции сохранены (§3.4),
				// код — последнего завершённого (пусть и частичного) цикла.
				log.Info("синхронизация остановлена по сигналу", phaseAttr(stageInterrupt))
				return last, nil
			}
			log.Error("цикл завершился критической ошибкой", phaseAttr(stageReport), slog.Any("error", err))
			return last, err
		}
		if interval <= 0 {
			return last, nil
		}
		ticker := time.NewTicker(interval)
		select {
		case <-ctx.Done():
			ticker.Stop()
			log.Info("синхронизация остановлена по сигналу", phaseAttr(stageInterrupt))
			return last, nil
		case <-ticker.C:
			ticker.Stop()
		}
	}
}

// resolveInterval: CLI --interval > schedule конфигурации > один цикл (0).
func resolveInterval(o Options, cfg *config.SyncConfig) time.Duration {
	if o.Interval > 0 {
		return o.Interval
	}
	if d, ok := cfg.Interval(); ok {
		return d
	}
	return 0
}

// RunCycle — один цикл синхронизации (§5). Выделен отдельно для
// тестируемости: полный цикл на готовом конфиге и логгере.
//
// Возвращает отчёт (всегда непустой) и ошибку: ошибка ≠ nil только при
// критическом сбое локального репозитория (§15.4 → статус FAILED) или
// прерывании по сигналу (статус PARTIAL_SUCCESS с issue «цикл прерван»).
func RunCycle(ctx context.Context, cfg *config.SyncConfig, log *slog.Logger) (*Report, error) {
	if log == nil {
		log = slog.Default()
	}
	c := newCycle(cfg, log)
	defer c.finish()

	// Шаг 1 (§5.1): локальный репозиторий. Open создаёт bare-репозиторий,
	// отключает gc.auto и устанавливает служебный HEAD (gitapi).
	repo, err := gitapi.Open(cfg.Local.Path)
	if err != nil {
		c.critical(stagePrepare, err)
		return c.rep, err
	}
	repo.SetLogger(log)
	repo.SetNetworkTimeout(cfg.TimeoutDuration())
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
	cfg  *config.SyncConfig
	log  *slog.Logger
	repo gitRepo
	ctx  context.Context
	rep  *Report

	remotes  []config.Remote // remote конфигурации, отсортированные по имени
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

func newCycle(cfg *config.SyncConfig, log *slog.Logger) *cycle {
	remotes := slices.Clone(cfg.Remotes)
	slices.SortFunc(remotes, func(a, b config.Remote) int { return strings.Compare(a.Name, b.Name) })
	return &cycle{
		cfg:          cfg,
		log:          log,
		rep:          &Report{StartedAt: time.Now()},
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
		c.log.Warn("цикл прерван", phaseAttr(stageInterrupt), slog.Any("error", err))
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
	c.log.Warn("проблема синхронизации: "+iss.Message, logAttrs(iss.Stage, iss.Remote, iss.Branch, iss.Tag)...)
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
	c.log.Info("цикл синхронизации начат", phaseAttr(stagePrepare), slog.String("репозиторий", c.cfg.Local.Path))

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
