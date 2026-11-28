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
	"github.com/RnD-Soft/gitbulk/internal/runner"
)

// defaultConfig — источник конфигурации по умолчанию.
const defaultConfig = "./gitbulk.yml"

// envHelp — переменные окружения команды (печатается в конце справки).
const envHelp = `  GITBULK_CONFIG   путь к gitbulk.yml (по умолчанию ./gitbulk.yml) или конфигурация в виде JSON
  GITBULK_DRYRUN   dry run (true/yes/y/1/on/t): ничего не отправлять в remote
  LOG_LEVEL        уровень логирования: debug, info, warn, error (сильнее log_level из конфигурации)
  GITBULK_REPOS    выставляется утилитой: абсолютный путь workdir — для внешних скриптов и хуков`

// setEnvHelp — записывает текст ENV-переменных в аннотацию команды;
// справка печатает его в конце usage-блока.
func setEnvHelp(cmd *cobra.Command, text string) {
	if cmd.Annotations == nil {
		cmd.Annotations = map[string]string{}
	}
	cmd.Annotations[envHelpKey] = text
}

// newRootCommand собирает корневую команду. У gitbulk единственный режим
// работы: обход целей конфигурации (список repositories, даже если там один
// элемент); подкоманды — только служебные version и help, флаг --version
// печатает ту же строку версии и завершает запуск.
func newRootCommand(deps Deps) (*cobra.Command, error) {
	dryrun, err := envBool("GITBULK_DRYRUN")
	if err != nil {
		return nil, err
	}

	root := &cobra.Command{
		Use:   "gitbulk",
		Short: "Синхронизация нескольких Git-репозиториев",
		Long: `gitbulk — утилита синхронизации нескольких Git-репозиториев.

Конфигурация (gitbulk.yml) задаёт список целей repositories. Для каждой
цели в workdir создаётся интеграционный репозиторий и выполняется ОДИН
цикл, после чего утилита завершается. Периодический запуск — извне (cron).

Режим цели задаётся в конфигурации полем twoway (по умолчанию true):
  true  — git и mirrors равноправны: изменения объединяются, ветки и теги
          синхронизируются, удаления распространяются, ведётся baseline;
  false — git базовый: его ветки и теги доставляются в mirrors.

Коды возврата: 0 — все цели обработаны; 1 — есть цели с ошибками;
2 — ошибка использования, конфигурации или окружения.`,
		Example: `  gitbulk                                     # один цикл по ./gitbulk.yml
  gitbulk --config /etc/gitbulk/gitbulk.yml
  gitbulk --dryrun                             # ничего не отправлять в remote
  GITBULK_CONFIG='{"repositories": [{"git": "git@br.rnds.pro:ruby/lusnoc.git"}]}' gitbulk`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// Флаг --version (формат guides/VERSIONING.md §7): вывод версии
			// не требует ни конфигурации, ни обхода целей — до проверки Run.
			if flagBool(cmd, "version") {
				fmt.Fprintln(cmd.OutOrStdout(), VersionLine())
				return nil
			}
			if deps.Run == nil {
				return cliUsageError(errors.New("зависимость Run не настроена"))
			}
			level, explicit, err := resolveLogLevel(cmd)
			if err != nil {
				return cliUsageError(err)
			}
			code, err := deps.Run(cmd.Context(), runner.Options{
				Config:           flagString(cmd, "config"),
				DryRun:           flagBool(cmd, "dryrun"),
				LogLevel:         level,
				LogLevelExplicit: explicit,
				NoColor:          flagBool(cmd, "no-color"),
			})
			return depsResult(code, err)
		},
		// SilenceUsage/SilenceErrors: usage печатаем только сами (см. Execute),
		// бизнес-ошибки не должны сопровождаться простынёй использования.
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	// Встроенную команду completion отключаем: она шумит в русской справке
	// и не несёт пользы для конечного пользователя утилиты.
	root.CompletionOptions.DisableDefaultCmd = true
	root.SetHelpCommand(newHelpCommand())

	// Приоритет «флаг > ENV > дефолт»: дефолт флага берётся из ENV при
	// регистрации, явный флаг всегда перекрывает дефолт.
	root.Flags().String("config", envString("GITBULK_CONFIG", defaultConfig),
		"путь к gitbulk.yml или JSON-конфигурация (ENV: GITBULK_CONFIG)")
	root.Flags().Bool("dryrun", dryrun,
		"dry run: ничего не отправлять в remote (ENV: GITBULK_DRYRUN)")
	root.Flags().Bool("debug", false,
		"подробное логирование (ENV: LOG_LEVEL=debug)")
	root.Flags().Bool("version", false,
		"напечатать версию gitbulk и завершиться")
	root.Flags().Bool("no-color", false,
		"отключить цвет логов")
	root.Flags().BoolP("help", "h", false, "справка по gitbulk")
	setEnvHelp(root, envHelp)

	root.AddCommand(newVersionCommand())
	applyTemplates(root)
	return root, nil
}

// resolveLogLevel — приоритет: явный --debug > ENV LOG_LEVEL > не задан
// (explicit=false: уровень берётся из log_level конфигурации, а при его
// отсутствии — info).
//
// ENV разбирается строго: мусорное значение лучше уронить запуск сразу,
// чем молча логировать не на том уровне.
func resolveLogLevel(cmd *cobra.Command) (level slog.Level, explicit bool, err error) {
	if cmd.Flags().Changed("debug") {
		debug, err := cmd.Flags().GetBool("debug")
		if err != nil {
			return slog.LevelInfo, false, err
		}
		if debug {
			return slog.LevelDebug, true, nil
		}
		// --debug=false — уважаем ENV ниже.
	}
	if v, ok := os.LookupEnv("LOG_LEVEL"); ok && strings.TrimSpace(v) != "" {
		level, err := logging.ParseLevel(v)
		if err != nil {
			return slog.LevelInfo, false, fmt.Errorf("LOG_LEVEL: %w", err)
		}
		return level, true, nil
	}
	return slog.LevelInfo, false, nil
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

// envBool — толерантный ENV-bool (true/yes/y/1/on/t).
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
