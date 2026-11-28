// Package cli — командный интерфейс gitbulk на базе cobra.
//
// Соглашения:
//   - Execute возвращает код возврата процесса; main лишь вызывает os.Exit;
//   - приоритет источника значений: явный флаг (pflag .Changed) >
//     переменная окружения > значение по умолчанию;
//   - SilenceUsage и SilenceErrors включены: cobra не должен печатать usage
//     на бизнес-ошибках (простыня использования только мешает диагностике);
//     все ошибки CLI печатает сам через лог (время — в MSK).
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"syscall"

	"github.com/RnD-Soft/gitbulk/internal/logging"
	"github.com/RnD-Soft/gitbulk/internal/runner"
)

// Коды возврата. 2 зарезервирован за ошибками использования —
// как принято в GNU-утилитах (distinct от кода «выполнение не удалось»).
const (
	exitCodeOK       = 0
	exitCodeRunError = 1
	exitCodeUsage    = 2
)

// Точки вывода — переменные, чтобы тесты могли подменить потоки.
var (
	Stdout io.Writer = os.Stdout
	Stderr io.Writer = os.Stderr
)

// Deps — внешние зависимости CLI. Реализация Run (internal/runner)
// подключается в main.
type Deps struct {
	Run func(ctx context.Context, o runner.Options) (int, error)
}

// codedError — ошибка с кодом возврата. RunE заворачивает в неё результат
// Deps-функции, чтобы Execute вернул точный код, а не общее «выполнение не удалось».
type codedError struct {
	code int
	err  error
}

func (e *codedError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return fmt.Sprintf("код возврата %d", e.code)
}

func (e *codedError) Unwrap() error { return e.err }

// cliUsageError — ошибка использования (код 2): ENV, аргументы, окружение.
func cliUsageError(err error) error {
	return &codedError{code: exitCodeUsage, err: err}
}

// depsResult — результат Deps-функции: код возврата сохраняется для
// os.Exit. Ошибку здесь НЕ логируем: реализация Run сама логирует все свои
// ошибки с контекстом (цель, remote, конфиг) — второй generic-лог её бы
// продублировал. Ошибке без кода присваивается 1.
func depsResult(code int, err error) error {
	if err != nil && code <= 0 {
		code = exitCodeRunError
	}
	if code == exitCodeOK {
		return nil
	}
	return &codedError{code: code, err: err}
}

// hasNoColorFlag — предпросмотр аргументов до разбора cobra: собственные
// сообщения CLI (например, ошибка разбора командной строки) тоже
// подчиняются --no-color, хотя сам флаг разбирается позже.
func hasNoColorFlag(args []string) bool {
	return slices.Contains(args, "--no-color")
}

// Execute разбирает аргументы и выполняет команду. Возвращает код возврата:
// 0 — успех; 1 — ошибка выполнения; 2 — ошибка использования
// (неизвестная команда/флаг, мусорный ENV).
//
// Контекст создаётся через signal.NotifyContext (SIGINT/SIGTERM) и передаётся
// в Deps-функцию. Graceful-остановка текущей цели — ответственность
// реализации Run; CLI лишь даёт механизм отмены.
func Execute(args []string, deps Deps) int {
	log := logging.New("info", Stderr, hasNoColorFlag(args)) // лог для сообщений самого CLI

	root, err := newRootCommand(deps)
	if err != nil {
		log.Error("Ошибка запуска", slog.Any("error", err))
		return exitCodeUsage
	}
	root.SetOut(Stdout)
	root.SetErr(Stderr)
	root.SetArgs(args)

	// SIGINT/SIGTERM → отмена контекста; реализация Run обязана завершать
	// текущую цель по отмене, не прерывая git-операции на полпути.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	err = root.ExecuteContext(ctx)
	if err == nil {
		return exitCodeOK
	}

	var ce *codedError
	if errors.As(err, &ce) {
		return ce.code // результат Deps-функции или ошибка использования
	}

	// Остальное — ошибки разбора командной строки (неизвестная команда/флаг).
	// SilenceErrors включён, поэтому печатаем сами и подсказываем справку.
	log.Error("Ошибка командной строки", slog.Any("error", err))
	log.Info("Подсказка: выполните «gitbulk help» для справки.")
	return exitCodeUsage
}
