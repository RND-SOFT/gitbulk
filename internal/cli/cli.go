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
	"syscall"
	"time"

	"github.com/RnD-Soft/gitbulk/internal/logging"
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

// MirrorOptions — параметры legacy-режима зеркалирования (gitbulk.yml).
type MirrorOptions struct {
	ConfigPath string
	DryRun     bool
	TwoWay     bool
	LogLevel   slog.Level
}

// SyncOptions — параметры режима синхронизации (gitbulk.sync.yml).
//
// Interval: >0 — цикл с фиксированным интервалом; 0 — интервал берётся
// из schedule конфигурации; нигде не задан — выполняется один цикл.
type SyncOptions struct {
	ConfigPath string
	Interval   time.Duration
	LogLevel   slog.Level
}

// Deps — внешние зависимости CLI. Реализации RunMirror (internal/mirror)
// и RunSync (internal/syncengine) подключаются на следующих этапах.
type Deps struct {
	RunMirror func(ctx context.Context, o MirrorOptions) (int, error)
	RunSync   func(ctx context.Context, o SyncOptions) (int, error)
}

// codedError — ошибка с кодом возврата. RunE заворачивает в неё результат
// Deps-функций, чтобы Execute вернул точный код, а не общее «выполнение не удалось».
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
// os.Exit. Ошибку здесь НЕ логируем: реализации RunMirror/RunSync сами
// логируют все свои ошибки с контекстом (фаза, remote, конфиг) — второй
// generic-лог её бы продублировал. Ошибке без кода присваивается 1.
func depsResult(_ *slog.Logger, code int, err error) error {
	if err != nil {
		if code <= 0 {
			code = exitCodeRunError
		}
	}
	if code == exitCodeOK {
		return nil
	}
	return &codedError{code: code, err: err}
}

// Execute разбирает аргументы и выполняет команду. Возвращает код возврата:
// 0 — успех; 1 — ошибка выполнения; 2 — ошибка использования
// (неизвестная команда/флаг, мусорный ENV).
//
// Контекст создаётся через signal.NotifyContext (SIGINT/SIGTERM) и передаётся
// в Deps-функции. Интервальные циклы и graceful-остановка текущей операции —
// ответственность реализаций RunMirror/RunSync; CLI лишь даёт механизм отмены.
func Execute(args []string, deps Deps) int {
	log := logging.New("info", Stderr) // лог для сообщений самого CLI

	root, err := newRootCommand(deps, log)
	if err != nil {
		log.Error("Ошибка запуска", slog.Any("error", err))
		return exitCodeUsage
	}
	root.SetOut(Stdout)
	root.SetErr(Stderr)
	root.SetArgs(args)

	// SIGINT/SIGTERM → отмена контекста; реализация RunSync обязана
	// завершать текущий цикл по отмене, не прерывая git-операции на полпути.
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
