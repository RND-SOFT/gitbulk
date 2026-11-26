package cli

import (
	"errors"
	"log/slog"
	"time"

	"github.com/spf13/cobra"
)

// newSyncCommand — подкоманда режима синхронизации по спецификации.
func newSyncCommand(deps Deps, log *slog.Logger) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sync",
		Short: "Синхронизация по спецификации (gitbulk.sync.yml)",
		Long: `Режим синхронизации по спецификации (PROJECT.md, §17).

Конфигурация gitbulk.sync.yml задаёт постоянный локальный репозиторий
(точку интеграции) и произвольное число равноправных удалённых
репозиториев.

Без --interval и без schedule в конфигурации выполняется один цикл
синхронизации; иначе циклы повторяются с заданным интервалом.
Внешний запуск по cron'у остаётся вне ответственности утилиты.`,
		Example: `  gitbulk sync                                      # один цикл по ./gitbulk.sync.yml
  gitbulk sync --config /etc/gitbulk/gitbulk.sync.yml
  gitbulk sync --interval 1h                        # цикл каждый час
  GITBULK_SYNC_CONFIG=/etc/gitbulk/gitbulk.sync.yml gitbulk sync`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			level, err := resolveLogLevel(cmd)
			if err != nil {
				return cliUsageError(err)
			}
			if deps.RunSync == nil {
				return cliUsageError(errors.New("зависимость RunSync не настроена"))
			}

			// --interval: >0 — цикл с интервалом; 0 — взять schedule из конфига;
			// нигде не задан — один цикл. Отрицательное значение — ошибка использования.
			var interval time.Duration
			if cmd.Flags().Changed("interval") {
				interval, err = cmd.Flags().GetDuration("interval")
				if err != nil {
					return cliUsageError(err)
				}
				if interval < 0 {
					return cliUsageError(errors.New("--interval: отрицательный период не допускается (пример: --interval 30m)"))
				}
			}

			o := SyncOptions{
				ConfigPath: flagString(cmd, "config"),
				Interval:   interval,
				LogLevel:   level,
			}
			code, err := deps.RunSync(cmd.Context(), o)
			return depsResult(log, code, err)
		},
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	cmd.Flags().String("config", envString("GITBULK_SYNC_CONFIG", defaultSyncConfig),
		"путь к конфигурации gitbulk.sync.yml (ENV: GITBULK_SYNC_CONFIG)")
	cmd.Flags().Duration("interval", 0,
		"период циклов синхронизации; 0 — взять schedule из конфигурации, нигде не задан — один цикл")
	cmd.Flags().Bool("debug", false,
		"подробное логирование (ENV: LOG_LEVEL=debug)")

	setEnvHelp(cmd, envHelpSync)
	return cmd
}
