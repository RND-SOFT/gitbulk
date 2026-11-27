// Command gitbulk — CLI для синхронизации Git-репозиториев.
//
// Тонкий main: разбор аргументов и коды возврата — в internal/cli;
// здесь только сборка зависимостей и os.Exit.
package main

import (
	"context"
	"log/slog"
	"os"

	"github.com/RnD-Soft/gitbulk/internal/cli"
	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/mirror"
	"github.com/RnD-Soft/gitbulk/internal/syncengine"
)

func main() {
	deps := cli.Deps{
		RunMirror: runMirror,
		RunSync:   runSync,
	}
	os.Exit(cli.Execute(os.Args[1:], deps))
}

// runMirror выполняет legacy-режим зеркалирования (gitbulk.yml).
func runMirror(ctx context.Context, o cli.MirrorOptions) (int, error) {
	return mirror.Run(ctx, o.ConfigPath, o, syncRunner)
}

// syncRunner — движок спецификации для twoway-записей legacy-конфига:
// источник и зеркала записи собираются в один config.SyncConfig
// и обрабатываются как N равноправных remote.
func syncRunner(ctx context.Context, cfg *config.SyncConfig, log *slog.Logger) (int, error) {
	report, err := syncengine.RunCycle(ctx, cfg, log)
	if err != nil {
		// Критическая ошибка цикла (§15.4) — FAILED.
		return 2, err
	}
	return report.ExitCode(), nil
}

// runSync выполняет режим синхронизации по спецификации (gitbulk.sync.yml):
// один цикл и выход; периодический запуск — снаружи (cron).
func runSync(ctx context.Context, o cli.SyncOptions) (int, error) {
	return syncengine.Run(ctx, o.ConfigPath, syncengine.Options{
		LogLevel: o.LogLevel,
	})
}
