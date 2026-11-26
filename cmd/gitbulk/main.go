// Command gitbulk — CLI для синхронизации Git-репозиториев.
//
// Тонкий main: разбор аргументов и коды возврата — в internal/cli;
// здесь только сборка зависимостей и os.Exit.
package main

import (
	"context"
	"errors"
	"os"

	"github.com/RnD-Soft/gitbulk/internal/cli"
)

func main() {
	deps := cli.Deps{
		RunMirror: runMirror,
		RunSync:   runSync,
	}
	os.Exit(cli.Execute(os.Args[1:], deps))
}

// TODO(Э4): заглушки вместо реальных реализаций — их позже подключит
// оркестратор: internal/mirror (legacy-зеркалирование) и internal/syncengine
// (режим спецификации). Пока возвращаем код 2 и понятную ошибку.

// runMirror выполняет legacy-режим зеркалирования (gitbulk.yml).
func runMirror(ctx context.Context, o cli.MirrorOptions) (int, error) {
	return 2, errors.New("legacy-режим mirror ещё не реализован (internal/mirror, этап Э4)")
}

// runSync выполняет режим синхронизации по спецификации (gitbulk.sync.yml).
func runSync(ctx context.Context, o cli.SyncOptions) (int, error) {
	return 2, errors.New("режим sync ещё не реализован (internal/syncengine, этап Э4)")
}
