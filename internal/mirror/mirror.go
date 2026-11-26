// Package mirror — ранер legacy-режима зеркалирования (gitbulk.yml).
//
// Режим воспроизводит поведение ruby-версии gitbulk (ruby/bin/gitbulk):
// на каждую запись repositories заводится mirror-клон источника
// (git clone --mirror) в workdir и выполняется push в каждое зеркало.
// Записи и зеркала обрабатываются независимо: локальная ошибка одной
// записи или одного зеркала не останавливает остальные (§8.4).
package mirror

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/RnD-Soft/gitbulk/internal/cli"
	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/gitapi"
	"github.com/RnD-Soft/gitbulk/internal/logging"
)

// SyncRunner — движок режима синхронизации (internal/syncengine),
// подключаемый для twoway-записей legacy-конфига: источник и его зеркала
// собираются в один config.SyncConfig как равноправные remote.
//
// Возвращает код 0/1/2 (Report.ExitCode движка; договорённость согласована
// с cli): 0 — цикл успешен; 1 — PARTIAL (ошибки выполнения); 2 — ошибки
// конфигурации или критическая ошибка локального репозитория (§15.4).
type SyncRunner func(ctx context.Context, cfg *config.SyncConfig, log *slog.Logger) (int, error)

// Run — вход из CLI в legacy-режим. Логи пишутся в stdout.
//
// Код возврата: 0 — все записи обработаны без ошибок; 1 — хотя бы одна
// запись завершена с ошибкой; 2 — ошибки конфигурации/окружения (конфиг
// не читается, workdir не создаётся, git непригоден).
func Run(ctx context.Context, cfgPath string, o cli.MirrorOptions, sync SyncRunner) (int, error) {
	return run(ctx, cfgPath, o, sync, os.Stdout)
}

// run — реализация Run с подменяемым выводом логов (для тестов).
func run(ctx context.Context, cfgPath string, o cli.MirrorOptions, sync SyncRunner, out io.Writer) (int, error) {
	// slog.Level.String() даёт «INFO»/«DEBUG»/…; logging.ParseLevel
	// регистронезависим — уровень MirrorOptions переносится без потерь.
	log := logging.New(o.LogLevel.String(), out)

	// Конфигурация. Ошибка чтения/разбора/валидации — код 2: это ошибка
	// окружения, обрабатывать записи нечего.
	cfg, err := config.LoadLegacy(cfgPath)
	if err != nil {
		log.Error("Ошибка конфигурации", slog.Any("error", err))
		return 2, err
	}
	if err := cfg.Validate(); err != nil {
		log.Error("Ошибка конфигурации", slog.Any("error", err))
		return 2, err
	}

	// Рабочий каталог: как ruby (File.expand_path + FileUtils.mkdir_p),
	// относительный путь разрешается от каталога запуска.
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
	// ruby-совместимость: ruby выставляла GITBULK_REPOS=Dir.getwd внутри
	// workdir (Dir.chdir + Dir.getwd); на переменную могут ссылаться хуки
	// и обвязка. Мы каталог процесса не меняем, поэтому кладём абсолютный
	// путь workdir — читающие переменную видят то же самое.
	if err := os.Setenv("GITBULK_REPOS", workdir); err != nil {
		// Не фатально: переменная нужна внешним скриптам, зеркалирование
		// работает и без неё.
		log.Warn("Не удалось выставить GITBULK_REPOS", slog.Any("error", err))
	}

	// Пригодность git: версия с merge-tree нужна движку; mirror-операции
	// скромнее, но проверка общая и дешёвая.
	if err := gitapi.CheckGitVersion(); err != nil {
		log.Error("Ошибка окружения", slog.Any("error", err))
		return 2, err
	}

	total := len(cfg.Repositories)
	okCount := 0
	var failed []string

	// Каждая запись обрабатывается ОТДЕЛЬНО и НЕЗАВИСИМО: ошибка записи
	// фиксируется, цикл продолжается (ruby: rescue StandardError).
	for i := range cfg.Repositories {
		repo := &cfg.Repositories[i]
		name, fallback := repoName(repo.Git)
		rlog := log.With(slog.String("repo", name))

		rlog.Info(fmt.Sprintf("Репозиторий %d/%d: %s", i+1, total, repo.Git))
		if fallback {
			rlog.Warn("в URL нет «:» — имя каталога взято из самого пути (ruby-версия здесь падала)")
		}

		if err := processEntry(ctx, repo, name, workdir, o, sync, rlog); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", repo.Git, err))
			rlog.Error("Запись завершена с ошибкой", slog.Any("error", err))
			continue
		}
		okCount++
	}

	// Сводка прогона.
	log.Info(fmt.Sprintf("Итог: записей %d, успешно %d, с ошибками %d", total, okCount, len(failed)))
	for _, line := range failed {
		log.Error("Ошибка записи: " + line)
	}
	if len(failed) > 0 {
		return 1, fmt.Errorf("зеркалирование завершено с ошибками: записей %d, с ошибками %d", total, len(failed))
	}
	return 0, nil
}

// processEntry обрабатывает одну запись. Ошибка не останавливает остальные
// записи — вызывающая сторона лишь фиксирует её в итоге.
func processEntry(ctx context.Context, e *config.LegacyRepo, name, workdir string, o cli.MirrorOptions, sync SyncRunner, rlog *slog.Logger) error {
	// Отмена контекста (SIGINT/SIGTERM): запись не начинаем, git-процессы
	// не плодим; оставшиеся записи так же честно попадут в ошибки итога.
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("запись не обработана: %w", err)
	}
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("не удалось определить имя каталога зеркала из %q", e.Git)
	}
	if err := safeMirrorName(name); err != nil {
		return fmt.Errorf("небезопасное имя каталога для %q: %w", e.Git, err)
	}

	// Двусторонний режим: флаг CLI включает его для всех записей, поле
	// записи — только для неё (ruby: @opts[:twoway] || repo['twoway']).
	if o.TwoWay || bool(e.TwoWay) {
		return runTwoWay(ctx, e, workdir, sync, rlog)
	}
	return runSimple(ctx, e, workdir, name, o.DryRun, rlog)
}

// runTwoWay — twoway-запись: источник и зеркала передаются движку
// синхронизации одним конфигом (ruby гоняла git-repo-sync по каждой паре
// url_a/url_b; мы отдаём весь набор равноправных remote штатному движку).
func runTwoWay(ctx context.Context, e *config.LegacyRepo, workdir string, sync SyncRunner, rlog *slog.Logger) error {
	if sync == nil {
		// Движок не подключён (ещё в разработке) — ошибка записи, НЕ паника:
		// остальные записи продолжают обрабатываться.
		return fmt.Errorf("twoway: движок синхронизации не подключён")
	}

	// Имена remote по позиции: детерминированы и валидны как ref-компоненты
	// (см. config.validateRemoteName). Источник — remote-1, зеркала — далее
	// по порядку конфигурации.
	remotes := make([]config.Remote, 0, len(e.Mirrors)+1)
	remotes = append(remotes, config.Remote{Name: "remote-1", URL: e.Git})
	for i, m := range e.Mirrors {
		remotes = append(remotes, config.Remote{
			Name: fmt.Sprintf("remote-%d", i+2),
			URL:  m,
		})
	}
	cfg := &config.SyncConfig{
		// Каталог репозитория движка — slug от URL (ruby name_slug), в workdir.
		Local:   config.LocalConfig{Path: filepath.Join(workdir, nameSlug(e.Git)+".git")},
		Remotes: remotes,
	}
	rlog.Info("twoway: запуск движка синхронизации",
		slog.String("phase", "sync"),
		slog.Int("remotes", len(remotes)))

	code, err := sync(ctx, cfg, rlog)
	if err != nil {
		// Отчёт-строки движка уже прошли через общий логгер; фиксируем ошибку записи.
		rlog.Error("twoway: движок синхронизации вернул ошибку", slog.Any("error", err))
		return fmt.Errorf("twoway: %w", err)
	}
	if code != 0 {
		return fmt.Errorf("twoway: движок синхронизации вернул код %d", code)
	}
	rlog.Info("twoway: синхронизация выполнена")
	return nil
}

// runSimple — простой режим (ruby simple_sync): обновление mirror-клона
// источника и push в каждое зеркало.
//
// Осознанные отличия от ruby:
//   - зеркала обрабатываются в порядке конфигурации, а не mirrors.shuffle —
//     повторы прогона детерминированы;
//   - кроме push --all выполняется push --tags: ruby в simple-режиме теги
//     не пушл, но зеркало без тегов бессмысленно.
func runSimple(ctx context.Context, e *config.LegacyRepo, workdir, name string, dryRun bool, rlog *slog.Logger) error {
	dir := filepath.Join(workdir, name)

	// Существующий git-каталог обновляем, иначе клонируем. Ruby смотрела
	// только на существование каталога (File.exist?): мусорный каталог
	// давал загадочный отказ fetch; мы проверяем git-репозиторий — clone
	// отклонит непустой каталог с внятной причиной.
	if gitapi.IsGitRepository(ctx, dir, rlog) {
		rlog.Info("Обновление mirror-клона из origin", slog.String("phase", "fetch"))
		if err := gitapi.MirrorFetch(ctx, dir, rlog); err != nil {
			return fmt.Errorf("обновление клона: %w", err)
		}
	} else {
		// dryrun не отменяет клонирование: ruby и в dryrun выполняла
		// fetch/clone (это чтения), «сухими» были только push.
		rlog.Info("Клонирование источника", slog.String("phase", "clone"))
		if err := gitapi.CloneMirror(ctx, e.Git, dir, rlog); err != nil {
			return fmt.Errorf("клонирование: %w", err)
		}
	}

	if len(e.Mirrors) == 0 {
		rlog.Info("Зеркала не заданы: выполнен только fetch источника")
		return nil
	}

	okMirrors := 0
	var errs []string
	for _, m := range e.Mirrors {
		// Ошибка зеркала не рушит запись и остальные зеркала: фиксируем
		// в логе с контекстом зеркала и переходим к следующему.
		if err := pushMirror(ctx, dir, m, dryRun, rlog); err != nil {
			errs = append(errs, err.Error())
			continue
		}
		okMirrors++
	}

	if len(errs) > 0 {
		rlog.Error(fmt.Sprintf("Итог записи: зеркал %d, ошибок %d", okMirrors, len(errs)))
		return fmt.Errorf("зеркал обновлено %d из %d: %s", okMirrors, len(e.Mirrors), strings.Join(errs, "; "))
	}
	rlog.Info(fmt.Sprintf("Итог записи: зеркал %d, ошибок 0", okMirrors))
	return nil
}

// pushMirror отправляет ветки и теги клона в одно зеркало.
func pushMirror(ctx context.Context, dir, mirror string, dryRun bool, rlog *slog.Logger) error {
	mlog := rlog.With(slog.String("mirror", mirror))
	if dryRun {
		// «Сухой» push: только печать команды (ruby: tagged('DRYRUN')).
		mlog.Info(fmt.Sprintf("DRYRUN: git push --all %s", mirror), slog.String("phase", "push"))
		mlog.Info(fmt.Sprintf("DRYRUN: git push --tags %s", mirror), slog.String("phase", "push"))
		return nil
	}
	mlog.Info("Отправка веток", slog.String("phase", "push"))
	if err := gitapi.MirrorPushAll(ctx, dir, mirror, mlog); err != nil {
		mlog.Error("Push веток не удался", slog.Any("error", err))
		return fmt.Errorf("%s (ветки): %w", mirror, err)
	}
	mlog.Info("Отправка тегов", slog.String("phase", "push"))
	if err := gitapi.MirrorPushTags(ctx, dir, mirror, mlog); err != nil {
		mlog.Error("Push тегов не удался", slog.Any("error", err))
		return fmt.Errorf("%s (теги): %w", mirror, err)
	}
	return nil
}

// nonWordRe — серии «не-словесных» символов для nameSlug (ruby \W+).
var nonWordRe = regexp.MustCompile(`\W+`)

// nameSlug — ruby name_slug: нижний регистр, серии символов вне
// [a-zA-Z0-9_] схлопываются в «_». Используется как имя каталога
// twoway-репозитория движка.
func nameSlug(s string) string {
	return nonWordRe.ReplaceAllString(strings.ToLower(s), "_")
}

// repoName — имя каталога mirror-клона записи (внутри workdir).
//
// ruby: `_host, name = git.split(':')` — для основного scp-подобного
// формата «user@host:group/repo.git» это «group/repo.git»; имя может
// содержать «/» (вложенные группы). Мы берём всё после ПЕРВОГО «:» —
// для scp-формы результат идентичен (многоколониные экзотические URL
// ruby обрезала по второму двоеточию непредсказуемо — повторять это
// сознательно не стали).
//
// Если «:» нет — ruby оставалась с nil и падала на первой же операции;
// мы аккуратнее: берём сам путь (URL без «:» схемы не содержит),
// вызывающая сторона печатает предупреждение (fallback=true).
func repoName(git string) (name string, fallback bool) {
	if i := strings.Index(git, ":"); i >= 0 {
		return git[i+1:], false
	}
	return git, true
}

// safeMirrorName защищает от выхода каталога клона за пределы workdir
// (path traversal): имя приходит из конфигурации, и адрес вида
// «user@host:../../elsewhere/repo.git» не должен клонироваться вне workdir.
// Конфиг считается доверенным, но clamp — дешёвая страховка.
//
// Абсолютный путь НЕ запрещён: он легитимен как фолбэк для URL без «:»
// (локальный путь), а filepath.Join поглощает ведущий «/» — выхода за
// workdir в этом случае нет. Реальная угроза — компоненты «..».
func safeMirrorName(name string) error {
	if strings.ContainsRune(name, '\\') {
		// «\» — разделитель на Windows, в имени каталога недопустим
		// (на Linux прошёл бы как обычный символ и открыл бы обход на Windows).
		return fmt.Errorf("имя не может содержать «\\»")
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." {
			return fmt.Errorf("имя не может содержать компонент «..»")
		}
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("имя не может содержать управляющие символы")
		}
	}
	return nil
}
