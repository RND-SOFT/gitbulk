package gitapi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// Этот файл — операции legacy-режима зеркалирования (gitbulk.yml),
// воспроизводящие поведение ruby-версии gitbulk.
//
// Остальной пакет обслуживает единый интеграционный bare-репозиторий
// движка синхронизации (тип Repo). Legacy-режим устроен иначе: на каждую
// запись конфигурации — собственный клон `git clone --mirror` в workdir
// и push по URL. Поэтому здесь не методы Repo, а свободные функции с
// каталогом в аргументах; ранер (runGit), окружение и формат ошибок —
// общие с пакетом.

// withNetworkTimeout — сетевой дедлайн свободных операций зеркалирования:
// если у ctx нет собственного дедлайна, добавляется DefaultNetworkTimeout
// (аналог Repo.netCtx, но без экземпляра репозитория).
func withNetworkTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, DefaultNetworkTimeout)
}

// CloneMirror — `git clone --mirror <url> <dir>` (ruby: git clone --mirror
// #{git} #{name}). Родительские каталоги dir создаются при необходимости:
// имя записи конфигурации может содержать «/» (вложенные группы).
//
// Если dir уже существует и не пуст — ошибка: клонировать поверх полуклона,
// оставшегося после сбоя, нельзя, такой каталог разбирают вручную.
func CloneMirror(ctx context.Context, url, dir string, log *slog.Logger) error {
	if err := checkMirrorURL(url); err != nil {
		return err
	}
	if err := checkMirrorDir(dir); err != nil {
		return err
	}
	if err := ensureCloneTargetEmpty(dir); err != nil {
		return err
	}
	// git создаёт только сам каталог назначения — родителей создаём сами.
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return fmt.Errorf("git clone --mirror: не удалось создать каталог %s: %w", filepath.Dir(dir), err)
	}
	ctx, cancel := withNetworkTimeout(ctx)
	defer cancel()
	if _, err := runGit(ctx, "", log, nil, "clone", "--mirror", url, dir); err != nil {
		return fmt.Errorf("git clone --mirror %s %s: %w", url, dir, err)
	}
	return nil
}

// MirrorFetch — обновление mirror-клона из origin:
// `git -C <dir> fetch --prune origin` (ruby: git fetch --prune).
//
// `git clone --mirror` сам настраивает origin с refspec +refs/*:refs/*,
// поэтому явный refspec не нужен: забираются ветки и теги, --prune удаляет
// локальные копии ссылок, пропавших на origin.
func MirrorFetch(ctx context.Context, dir string, log *slog.Logger) error {
	if err := checkMirrorDir(dir); err != nil {
		return err
	}
	ctx, cancel := withNetworkTimeout(ctx)
	defer cancel()
	if _, err := runGit(ctx, dir, log, nil, "fetch", "--prune", "origin"); err != nil {
		return fmt.Errorf("git -C %s fetch --prune origin: %w", dir, err)
	}
	return nil
}

// MirrorPushAll — `git -C <dir> push --all <url>`: все ветки клона в url
// (ruby simple_sync: git push --all #{mirror}).
//
// БЕЗ force: non-fast-forward, protected branch и прочие ограничения
// приёмной стороны — ошибка push; утилита их не обходит.
func MirrorPushAll(ctx context.Context, dir, url string, log *slog.Logger) error {
	return mirrorPush(ctx, dir, url, log, "--all")
}

// MirrorPushTags — `git -C <dir> push --tags <url>`: теги клона в url.
//
// БЕЗ force: существующий на приёмной стороне тег с другим OID — отказ
// («already exists»), перезапись тегов запрещена (конфликт тегов —
// см. FetchTag). Отказ здесь — правильное поведение.
//
// Отличие от ruby: в simple-режиме ruby теги не пушл вовсе; зеркало
// без тегов бессмысленно, поэтому теги доставляются.
func MirrorPushTags(ctx context.Context, dir, url string, log *slog.Logger) error {
	return mirrorPush(ctx, dir, url, log, "--tags")
}

// mirrorPush — общий ранер push mirror-клона по URL.
func mirrorPush(ctx context.Context, dir, url string, log *slog.Logger, flag string) error {
	if err := checkMirrorURL(url); err != nil {
		return err
	}
	if err := checkMirrorDir(dir); err != nil {
		return err
	}
	ctx, cancel := withNetworkTimeout(ctx)
	defer cancel()
	if _, err := runGit(ctx, dir, log, nil, "push", flag, url); err != nil {
		return fmt.Errorf("git -C %s push %s %s: %w", dir, flag, url, err)
	}
	return nil
}

// IsGitRepository — проверка, что dir — git-репозиторий
// (`git -C <dir> rev-parse --git-dir`). Legacy-режим выбирает по ней
// fetch существующего клона или clone нового. Любая ошибка git — false.
func IsGitRepository(ctx context.Context, dir string, log *slog.Logger) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	_, err := runGit(ctx, dir, log, nil, "rev-parse", "--git-dir")
	return err == nil
}

// checkMirrorURL — защита URL (как validRemoteURL в remote.go): не опция
// (не начинается с «-») и без пробелов/управляющих символов.
func checkMirrorURL(url string) error {
	if !validRemoteURL(url) {
		return fmt.Errorf("gitbulk: некорректный URL зеркалирования %q", url)
	}
	return nil
}

// checkMirrorDir — каталог непуст и не начинается с «-»: dir передаётся
// git-командам аргументом (clone) — ведущий «-» был бы разобран как флаг;
// пустое значение в exec.Dir означало бы текущий каталог процесса.
func checkMirrorDir(dir string) error {
	if strings.TrimSpace(dir) == "" || strings.HasPrefix(strings.TrimSpace(dir), "-") {
		return fmt.Errorf("gitbulk: некорректный каталог mirror-клона %q", dir)
	}
	return nil
}

// ensureCloneTargetEmpty — цель clone отсутствует или пуста.
func ensureCloneTargetEmpty(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("git clone --mirror: не удалось прочитать каталог %s: %w", dir, err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("git clone --mirror %s: каталог уже существует и не пуст", dir)
	}
	return nil
}
