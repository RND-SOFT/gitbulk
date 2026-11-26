package cli

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/logging"
)

// Дефолтные пути конфигураций: legacy — как в ruby-версии, sync — по спецификации (§17).
const (
	defaultLegacyConfig = "./gitbulk.yml"
	defaultSyncConfig   = "./gitbulk.sync.yml"
)

// setEnvHelp — записывает текст ENV-переменных в аннотацию команды;
// справка печатает его в конце usage-блока.
func setEnvHelp(cmd *cobra.Command, text string) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[envHelpKey] = text
}

// newRootCommand собирает корневую команду. Запуск без подкоманды —
// legacy-режим зеркалирования: поведение ruby-версии, где подкоманд не было.
func newRootCommand(deps Deps, log *slog.Logger) (*cobra.Command, error) {
	root := &cobra.Command{
		Use:   "gitbulk",
		Short: "Синхронизация нескольких Git-репозиториев",
		Long: `gitbulk — утилита синхронизации нескольких Git-репозиториев.

Запуск без подкоманды (или подкоманда mirror) выполняет legacy-режим
зеркалирования по конфигурации gitbulk.yml — CLI, флаги и ENV
совместимы с предыдущей ruby-версией утилиты.

Подкоманда sync включает режим синхронизации по спецификации: один
постоянный локальный репозиторий и произвольное число равноправных
удалённых репозиториев (gitbulk.sync.yml).`,
		Example: `  gitbulk                                     # зеркалирование по ./gitbulk.yml
  gitbulk --config /etc/gitbulk/gitbulk.yml
  gitbulk --dryrun --twoway
  GITBULK_DRYRUN=yes gitbulk                  # dry run через ENV`,
		RunE: runMirrorE(deps, log),
		// SilenceUsage/SilenceErrors: usage печатаем только сами (см. Execute),
		// бизнес-ошибки не должны сопровождаться простынёй использования.
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	// Встроенную команду completion отключаем: она шумит в русской справке
	// и не несёт пользы для конечного пользователя утилиты.
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetHelpCommand(newHelpCommand())

	if err := addMirrorFlags(root); err != nil {
		return nil, err
	}
	setEnvHelp(root, envHelpMirror)

	mirror := &cobra.Command{
		Use:   "mirror",
		Short: "Legacy-режим зеркалирования (gitbulk.yml)",
		Long: `Legacy-режим зеркалирования — явный аналог запуска без подкоманды.

Читает конфигурацию gitbulk.yml: для каждого репозитория git выполняется
fetch/clone и push во все mirrors.`,
		Example: `  gitbulk mirror --config /etc/gitbulk/gitbulk.yml
  gitbulk mirror --dryrun`,
		RunE:          runMirrorE(deps, log),
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	if err := addMirrorFlags(mirror); err != nil {
		return nil, err
	}
	setEnvHelp(mirror, envHelpMirror)

	syncCmd := newSyncCommand(deps, log)

	root.AddCommand(mirror, syncCmd, newVersionCommand())
	applyTemplates(root)
	return root, nil
}

// addMirrorFlags — флаги legacy-режима; имена 1-в-1 с ruby-версией
// (--config, --dryrun, --twoway, --debug).
//
// Приоритет «флаг > ENV > дефолт» реализован так: дефолт флага берётся
// из ENV при регистрации, а явный флаг всегда перекрывает дефолт
// (признак pflag .Changed проверяется неявно — значение флага уже
// либо взято из ENV, либо введено пользователем).
func addMirrorFlags(cmd *cobra.Command) error {
	dryrun, err := envBool("GITBULK_DRYRUN")
	if err != nil {
		return err
	}
	twoway, err := envBool("GITBULK_TWOWAY")
	if err != nil {
		return err
	}
	f := cmd.Flags()
	f.String("config", envString("GITBULK_CONFIG", defaultLegacyConfig),
		"путь к конфигурации gitbulk.yml (ENV: GITBULK_CONFIG)")
	f.Bool("dryrun", dryrun,
		"dry run: печатать команды, ничего не выполнять (ENV: GITBULK_DRYRUN)")
	f.Bool("twoway", twoway,
		"экспериментальный двусторонний режим (ENV: GITBULK_TWOWAY)")
	f.Bool("debug", false,
		"подробное логирование (ENV: LOG_LEVEL=debug)")
	return nil
}

// runMirrorE — общий RunE корня и подкоманды mirror.
func runMirrorE(deps Deps, log *slog.Logger) func(cmd *cobra.Command, args []string) error {
	return func(cmd *cobra.Command, _ []string) error {
		level, err := resolveLogLevel(cmd)
		if err != nil {
			return cliUsageError(err)
		}
		if deps.RunMirror == nil {
			return cliUsageError(errors.New("зависимость RunMirror не настроена"))
		}
		o := MirrorOptions{
			ConfigPath: flagString(cmd, "config"),
			DryRun:     flagBool(cmd, "dryrun"),
			TwoWay:     flagBool(cmd, "twoway"),
			LogLevel:   level,
		}
		code, err := deps.RunMirror(cmd.Context(), o)
		return depsResult(log, code, err)
	}
}

// resolveLogLevel — приоритет: явный --debug > ENV LOG_LEVEL > info.
//
// ENV разбирается строго: мусорное значение лучше уронить запуск сразу,
// чем молча логировать не на том уровне.
func resolveLogLevel(cmd *cobra.Command) (slog.Level, error) {
	if cmd.Flags().Changed("debug") {
		debug, err := cmd.Flags().GetBool("debug")
		if err != nil {
			return slog.LevelInfo, err
		}
		if debug {
			return slog.LevelDebug, nil
		}
		// --debug=false — уважаем ENV/дефолт ниже.
	}
	if v, ok := os.LookupEnv("LOG_LEVEL"); ok && strings.TrimSpace(v) != "" {
		level, err := logging.ParseLevel(v)
		if err != nil {
			return slog.LevelInfo, fmt.Errorf("LOG_LEVEL: %w", err)
		}
		return level, nil
	}
	return slog.LevelInfo, nil
}

// envString — строковая ENV; пустое/пробельное значение считается незаданным.
func envString(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return def
}

// envBool — толерантный ENV-bool (true/yes/y/1/on/t, как ruby to_bool).
// Мусорное значение — ошибка запуска: для dryrun «молчаливый false» опасен
// (утилита начала бы реальные push).
func envBool(key string) (bool, error) {
	v, ok := os.LookupEnv(key)
	if !ok {
		return false, nil
	}
	b, err := config.ParseTolerantBool(v)
	if err != nil {
		return false, fmt.Errorf("%s: %w", key, err)
	}
	return b, nil
}

// flagString — значение строкового флага (ошибка невозможна для зарегистрированного флага).
func flagString(cmd *cobra.Command, name string) string {
	v, _ := cmd.Flags().GetString(name)
	return v
}

// flagBool — значение булева флага.
func flagBool(cmd *cobra.Command, name string) bool {
	v, _ := cmd.Flags().GetBool(name)
	return v
}
