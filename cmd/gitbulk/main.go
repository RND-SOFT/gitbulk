// Command gitbulk — CLI для синхронизации Git-репозиториев.
//
// Тонкий main: разбор аргументов и коды возврата — в internal/cli;
// здесь только сборка зависимостей и os.Exit.
package main

import (
	"context"
	"errors"
	"log/slog"
	"os"

	"github.com/RnD-Soft/gitbulk/internal/cli"
	"github.com/RnD-Soft/gitbulk/internal/config"
	"github.com/RnD-Soft/gitbulk/internal/mirror"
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

// TODO(Э4): syncRunner — заглушка движка для twoway-записей legacy-конфига.
// Реальный движок пишет параллельный агент в internal/syncengine; импортировать
// его здесь нельзя (модуль в разработке) — реальный движок подключит
// оркестратор на следующем этапе. Пока twoway-записи получают честный отказ:
// запись помечается ошибкой, остальные записи обрабатываются дальше.
func syncRunner(_ context.Context, _ *config.SyncConfig, _ *slog.Logger) (int, error) {
	return 2, errors.New("движок sync в разработке (internal/syncengine, этап Э4)")
}

// runSync выполняет режим синхронизации по спецификации (gitbulk.sync.yml).
// TODO(Э4): заглушка, реальную реализацию (internal/syncengine) подключит
// оркестратор.
func runSync(ctx context.Context, o cli.SyncOptions) (int, error) {
	return 2, errors.New("режим sync ещё не реализован (internal/syncengine, этап Э4)")
}
