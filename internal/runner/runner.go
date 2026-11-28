// Package runner — обход целей конфигурации gitbulk.
//
// gitbulk всегда работает со списком целей repositories — даже если в нём
// один элемент. Для каждой цели в workdir создаётся интеграционный
// репозиторий: каталог — каноническое имя из адреса git (config.CanonicalName),
// оно же идентифицирует цель в логах (атрибут «цель»).
//
// Режим цели задаётся конфигурацией (twoway):
//   - twoway=true — движок синхронизации (internal/syncengine): git и mirrors
//     становятся равноправными remote интеграционного репозитория (объединение
//     изменений, baseline, распространение удалений, отчёт);
//   - twoway=false — односторонний режим: mirror-клон базового репозитория
//     и отправка его веток и тегов в каждое зеркало.
//
// Цели обрабатываются независимо: ошибка одной цели не останавливает
// остальные (§15.5); в конце печатается сводка.
//
// Адреса репозиториев попадают в логи и ошибки с замаскированным userinfo
// (gitapi.RedactSecrets): учётные данные из URL не должны утекать в вывод.
package runner

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/logging"
	"github.com/RnD-Soft/gitbulk/internal/syncengine"
)

// Options — параметры запуска (формируются CLI).
type Options struct {
	// Config — источник конфигурации: путь к файлу gitbulk.yml или
	// встроенный JSON.
	Config string
	// DryRun — ничего не отправлять в remote; получение данных и локальная
	// интеграция выполняются.
	DryRun bool
	// LogLevel — уровень логирования. Применяется, только если задан явно
	// (LogLevelExplicit); иначе — log_level конфигурации, а если и он не
	// задан — info.
	LogLevel         slog.Level
	LogLevelExplicit bool
	// NoColor — выключить ANSI-цвета логов (опция --no-color);
	// по умолчанию цвет включён всегда.
	NoColor bool
}

// Engine — движок twoway-цели: один цикл синхронизации. Возвращает отчёт
// цикла и ошибку (критическая ошибка локального репозитория, §15.4).
type Engine func(ctx context.Context, cfg *syncengine.Config, log *slog.Logger) (*syncengine.Report, error)

// Run — вход из CLI. Логи пишутся в stdout.
//
// Код возврата: 0 — все цели обработаны без ошибок; 1 — хотя бы одна цель
// завершена с ошибкой (включая PARTIAL_SUCCESS цикла); 2 — ошибка
// конфигурации/окружения (конфиг не читается или невалиден, workdir не
// создаётся, git непригоден) — цели не обрабатываются.
func Run(ctx context.Context, o Options) (int, error) {
	return run(ctx, o, nil, os.Stdout)
}

// run — реализация Run с подменяемым движком (nil — настоящий движок)
// и выводом логов (для тестов).
func run(ctx context.Context, o Options, engine Engine, out io.Writer) (int, error) {
	if engine == nil {
		engine = syncengine.RunCycle
	}
	log := logging.New(o.LogLevel.String(), out, o.NoColor)

	// Конфигурация. Ошибка чтения/разбора/валидации — код 2: это ошибка
	// окружения, обрабатывать цели нечего.
	// Текст ошибок конфигурации маскируется: даже если в сообщение попал
	// адрес с учётными данными, в лог он должен попасть замаскированным.
	cfg, err := config.Load(o.Config)
	if err != nil {
		log.Error("Ошибка конфигурации", slog.String("error", gitapi.RedactSecrets(err.Error())))
		return 2, err
	}
	if err := cfg.Validate(); err != nil {
		log.Error("Ошибка конфигурации", slog.String("error", gitapi.RedactSecrets(err.Error())))
		return 2, err
	}
	// log_level конфигурации применяется, если уровень не задан явно
	// флагом --debug или ENV LOG_LEVEL.
	if !o.LogLevelExplicit && cfg.LogLevel != "" {
		log = logging.New(cfg.LogLevel, out, o.NoColor)
	}
	// Неизвестные поля игнорируются, но опечатка («repository» вместо
	// «repositories») не должна остаться незамеченной: иначе запуск молча
	// завершится с кодом 0, ничего не сделав.
	for _, field := range cfg.UnknownFields() {
		log.Warn("Неизвестное поле конфигурации проигнорировано", slog.String("поле", field))
	}

	workdir, err := filepath.Abs(cfg.Workdir)
	if err != nil {
		err = fmt.Errorf("рабочий каталог %s: %w", cfg.Workdir, err)
		log.Error("Ошибка окружения", slog.Any("error", err))
		return 2, err
	}
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		err = fmt.Errorf("не удалось создать рабочий каталог %s: %w", workdir, err)
		log.Error("Ошибка окружения", slog.Any("error", err))
		return 2, err
	}
	// Абсолютный путь workdir — для внешних скриптов и хуков, которые
	// могут на него опираться.
	if err := os.Setenv("GITBULK_REPOS", workdir); err != nil {
		// Не фатально: переменная нужна внешним скриптам.
		log.Warn("Не удалось выставить GITBULK_REPOS", slog.Any("error", err), logging.MarkError())
	}
	if err := gitapi.CheckGitVersion(); err != nil {
		log.Error("Ошибка окружения", slog.Any("error", err))
		return 2, err
	}

	total := len(cfg.Repositories)
	var failed []string
	for i := range cfg.Repositories {
		t := &cfg.Repositories[i]
		name := t.Name()
		twoWay := t.TwoWayEnabled(cfg.TwoWayEnabled())
		// Все записи движка и простого режима наследуют атрибут «цель» —
		// текущая цель видна в каждой относящейся к ней строке лога.
		tlog := log.With(slog.String("цель", name))
		dir := filepath.Join(workdir, name)

		tlog.Info(fmt.Sprintf("Цель %d/%d: %s", i+1, total, gitapi.RedactSecrets(t.Git)),
			logging.MarkTarget(),
			slog.String("режим", modeName(twoWay)),
			slog.String("каталог", dir),
			slog.Int("зеркала", len(t.Mirrors)))
		if err := processTarget(ctx, t, dir, twoWay, cfg, o, engine, tlog); err != nil {
			failed = append(failed, name)
			tlog.Error("Цель завершена с ошибкой", slog.Any("error", err))
			continue
		}
	}

	// Сводка прогона: полный текст ошибок уже напечатан под своей целью,
	// здесь — только перечень целей с ошибками (по каноническому имени,
	// как и остальной лог).
	summary := logging.MarkReport()
	if len(failed) > 0 {
		summary = logging.MarkError()
	}
	log.Info(fmt.Sprintf("Итог: целей %d, успешно %d, с ошибками %d", total, total-len(failed), len(failed)), summary)
	for _, name := range failed {
		log.Error("Цель с ошибкой: " + name)
	}
	if len(failed) > 0 {
		return 1, fmt.Errorf("синхронизация завершена с ошибками: целей %d, с ошибками %d", total, len(failed))
	}
	return 0, nil
}

// modeName — человекочитаемое имя режима цели.
func modeName(twoWay bool) string {
	if twoWay {
		return "двусторонний"
	}
	return "односторонний"
}

// processTarget обрабатывает одну цель. Ошибка не останавливает остальные
// цели — вызывающая сторона лишь фиксирует её в итоге.
func processTarget(ctx context.Context, t *config.Target, dir string, twoWay bool, cfg *config.Config, o Options, engine Engine, tlog *slog.Logger) error {
	// Отмена контекста (SIGINT/SIGTERM): цель не начинаем, git-процессы
	// не плодим; оставшиеся цели так же честно попадут в ошибки итога.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("цель не обработана: %w", err)
	}
	if twoWay {
		return twoWayTarget(ctx, t, dir, cfg, o, engine, tlog)
	}
	return simpleTarget(ctx, t, dir, cfg, o, tlog)
}

// twoWayTarget — двусторонняя цель: git и mirrors — равноправные remote
// одного интеграционного репозитория (каталог dir). Имена remote —
// канонические формы адресов (устойчивы к порядку в конфигурации и
// читаемы в логах и baseline-refs).
func twoWayTarget(ctx context.Context, t *config.Target, dir string, cfg *config.Config, o Options, engine Engine, tlog *slog.Logger) error {
	remotes := make([]syncengine.Remote, 0, len(t.Mirrors)+1)
	for _, url := range t.AllURLs() {
		remotes = append(remotes, syncengine.Remote{Name: config.CanonicalName(url), URL: url})
	}
	ecfg := &syncengine.Config{
		Path:    dir,
		Remotes: remotes,
		Timeout: cfg.TimeoutDuration(),
		DryRun:  o.DryRun,
	}
	tlog.Info("Запуск цикла синхронизации", slog.String("phase", "sync"))

	rep, err := engine(ctx, ecfg, tlog)
	if err != nil {
		// Отчёт-строки движка уже прошли через общий логгер; фиксируем ошибку цели.
		return fmt.Errorf("цикл синхронизации: %w", err)
	}
	if rep == nil || rep.ExitCode() != 0 {
		return fmt.Errorf("цикл синхронизации: статус %s", reportStatus(rep))
	}
	return nil
}

// reportStatus — статус отчёта для сообщения об ошибке (nil — FAILED).
func reportStatus(rep *syncengine.Report) syncengine.Status {
	if rep == nil {
		return syncengine.StatusFailed
	}
	return rep.Status
}

// simpleTarget — односторонняя цель (twoway=false): обновление mirror-клона
// базового репозитория в dir и отправка его веток и тегов в каждое зеркало.
//
// Существующий каталог должен быть клоном (remote origin настроен): каталог,
// созданный движком (цель ранее обрабатывалась с twoway=true), клоном не
// является — обновлять в нём нечего. Если адрес базового репозитория в
// конфигурации изменился, origin клона переводится на новый адрес.
//
// Отправка идёт в порядке конфигурации — повторы прогона детерминированы.
// Отправка всегда без force: ограничения приёмной стороны не обходятся.
func simpleTarget(ctx context.Context, t *config.Target, dir string, cfg *config.Config, o Options, tlog *slog.Logger) error {
	timeout := cfg.TimeoutDuration()
	// dryrun не отменяет клонирование и обновление: это чтение, «сухой»
	// является только отправка в зеркала.
	if gitapi.IsGitRepository(ctx, dir, tlog) {
		origin, ok, err := gitapi.CloneOriginURL(ctx, dir, tlog)
		if err != nil {
			return fmt.Errorf("каталог %s: %w", dir, err)
		}
		if !ok {
			return fmt.Errorf("каталог %s — git-репозиторий, но не клон базового репозитория (нет remote origin): "+
				"вероятно, цель ранее обрабатывалась с twoway=true; удалите каталог или верните прежний режим", dir)
		}
		// git хранит локальный путь origin в абсолютной форме (`git clone
		// ./src` записывает полный путь): сравниваем и применяем адрес в той
		// же форме, иначе относительный путь из конфигурации каждый раз
		// считался бы «изменённым», а записанный обратно относительный путь
		// ломал бы обновление клона.
		want := t.Git
		if abs, ok := gitapi.LocalPath(t.Git); ok {
			want = abs
		}
		if !gitapi.SameRemote(origin, want) {
			tlog.Info("Адрес базового репозитория изменён: origin клона обновлён", slog.String("phase", "fetch"))
			if err := gitapi.SetCloneOrigin(ctx, dir, want, tlog); err != nil {
				return fmt.Errorf("обновление адреса origin: %w", err)
			}
		}
		tlog.Info("Обновление клона базового репозитория", slog.String("phase", "fetch"))
		if err := gitapi.MirrorFetch(ctx, dir, timeout, tlog); err != nil {
			return fmt.Errorf("обновление клона: %w", err)
		}
	} else {
		tlog.Info("Клонирование базового репозитория", slog.String("phase", "clone"))
		if err := gitapi.CloneMirror(ctx, t.Git, dir, timeout, tlog); err != nil {
			return fmt.Errorf("клонирование: %w", err)
		}
	}

	if len(t.Mirrors) == 0 {
		tlog.Info("Зеркала не заданы: выполнено только обновление клона", logging.MarkReport())
		return nil
	}

	ok := 0
	var errs []string
	for _, m := range t.Mirrors {
		// Ошибка зеркала не рушит цель и остальные зеркала: полный текст
		// ошибки логируется с контекстом зеркала (pushMirror), в итог цели
		// попадает только его адрес.
		if err := pushMirror(ctx, dir, m, timeout, o.DryRun, tlog); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		ok++
	}

	if len(errs) > 0 {
		tlog.Error(fmt.Sprintf("Итог цели: зеркал %d, ошибок %d", ok, len(errs)))
		return fmt.Errorf("зеркал обновлено %d из %d: %s", ok, len(t.Mirrors), strings.Join(errs, "; "))
	}
	tlog.Info(fmt.Sprintf("Итог цели: зеркал %d, ошибок 0", ok), logging.MarkReport())
	return nil
}

// pushMirror отправляет ветки и теги клона в одно зеркало. Полный текст
// ошибки git логируется здесь; возвращаемая ошибка короткая (адрес и этап) —
// она попадает в агрегирующую ошибку цели.
func pushMirror(ctx context.Context, dir, mirror string, timeout time.Duration, dryRun bool, tlog *slog.Logger) error {
	mlog := tlog.With(slog.String("mirror", gitapi.RedactSecrets(mirror)))
	if dryRun {
		// «Сухой» push: только печать команды.
		mlog.Info(fmt.Sprintf("DRYRUN: git push --all %s", gitapi.RedactSecrets(mirror)), slog.String("phase", "push"))
		mlog.Info(fmt.Sprintf("DRYRUN: git push --tags %s", gitapi.RedactSecrets(mirror)), slog.String("phase", "push"))
		return nil
	}
	mlog.Info("Отправка веток", slog.String("phase", "push"))
	if err := gitapi.MirrorPushAll(ctx, dir, mirror, timeout, mlog); err != nil {
		mlog.Error("Push веток не удался", slog.Any("error", err))
		return fmt.Errorf("%s (ветки)", gitapi.RedactSecrets(mirror))
	}
	mlog.Info("Отправка тегов", slog.String("phase", "push"))
	if err := gitapi.MirrorPushTags(ctx, dir, mirror, timeout, mlog); err != nil {
		mlog.Error("Push тегов не удался", slog.Any("error", err))
		return fmt.Errorf("%s (теги)", gitapi.RedactSecrets(mirror))
	}
	return nil
}
