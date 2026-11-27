package cli

import (
	"errors"
	"log/slog"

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

Выполняется ОДИН цикл синхронизации, после чего утилита завершается
с соответствующим кодом возврата. Периодический запуск — извне
(например, системным cron'ом) и остаётся вне ответственности утилиты.`,
		Example: `  gitbulk sync                                      # один цикл по ./gitbulk.sync.yml
  gitbulk sync --config /etc/gitbulk/gitbulk.sync.yml
  GITBULK_SYNC_CONFIG=/etc/gitbulk/gitbulk.sync.yml gitbulk sync`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			level, err := resolveLogLevel(cmd)
			if err != nil {
				return cliUsageError(err)
			}
			if deps.RunSync == nil {
				return cliUsageError(errors.New("зависимость RunSync не настроена"))
			}

			o := SyncOptions{
				ConfigPath: flagString(cmd, "config"),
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
	cmd.Flags().Bool("debug", false,
		"подробное логирование (ENV: LOG_LEVEL=debug)")

	setEnvHelp(cmd, envHelpSync)
	return cmd
}
