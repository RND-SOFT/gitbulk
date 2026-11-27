// Command gitbulk — CLI для синхронизации Git-репозиториев.
//
// Тонкий main: разбор аргументов и коды возврата — в internal/cli;
// обход целей конфигурации — в internal/runner; здесь только сборка
// зависимостей и os.Exit.
package main

import (
	"os"

	"github.com/RnD-Soft/gitbulk/internal/cli"
	"github.com/RnD-Soft/gitbulk/internal/runner"
)

func main() {
	os.Exit(cli.Execute(os.Args[1:], cli.Deps{Run: runner.Run}))
}
