package gitapi

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// schemeRe — протокол URL («https://», «ssh://», «file://»).
var schemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*://`)

// Этот файл — операции одностороннего режима (twoway=false): mirror-клон
// базового репозитория цели и отправка его веток и тегов в зеркала.
//
// Остальной пакет обслуживает интеграционный bare-репозиторий движка
// синхронизации (тип Repo). Односторонний режим проще: каталог цели в
// workdir — клон `git clone --mirror`, push выполняется по URL зеркала.
// Поэтому здесь не методы Repo, а свободные функции с каталогом в
// аргументах; ранер (runGit), окружение и формат ошибок — общие с пакетом.

// networkTimeout — сетевой дедлайн операции: если у ctx нет собственного
// дедлайна, добавляется timeout (d <= 0 — DefaultNetworkTimeout). Аналог
// Repo.netCtx для свободных функций.
func networkTimeout(ctx context.Context, d time.Duration) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return ctx, func() {}
	}
	if d <= 0 {
		d = DefaultNetworkTimeout
	}
	return context.WithTimeout(ctx, d)
}

// CloneMirror — `git clone --mirror <url> <dir>`. Родительские каталоги dir
// создаются при необходимости.
//
// Если dir уже существует и не пуст — ошибка: клонировать поверх полуклона,
// оставшегося после сбоя, нельзя, такой каталог разбирают вручную.
func CloneMirror(ctx context.Context, url, dir string, timeout time.Duration, log *slog.Logger) error {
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
	ctx, cancel := networkTimeout(ctx, timeout)
	defer cancel()
	if _, err := runGit(ctx, "", log, nil, "clone", "--mirror", url, dir); err != nil {
		return fmt.Errorf("git clone --mirror %s %s: %w", RedactSecrets(url), dir, err)
	}
	return nil
}

// MirrorFetch — обновление mirror-клона из origin:
// `git -C <dir> fetch --prune origin`.
//
// `git clone --mirror` сам настраивает origin с refspec +refs/*:refs/*,
// поэтому явный refspec не нужен: забираются ветки и теги, --prune удаляет
// локальные копии ссылок, пропавших на origin.
func MirrorFetch(ctx context.Context, dir string, timeout time.Duration, log *slog.Logger) error {
	if err := checkMirrorDir(dir); err != nil {
		return err
	}
	ctx, cancel := networkTimeout(ctx, timeout)
	defer cancel()
	if _, err := runGit(ctx, dir, log, nil, "fetch", "--prune", "origin"); err != nil {
		return fmt.Errorf("git -C %s fetch --prune origin: %w", dir, err)
	}
	return nil
}

// MirrorPushAll — `git -C <dir> push --all <url>`: все ветки клона в url.
//
// БЕЗ force: non-fast-forward, protected branch и прочие ограничения
// приёмной стороны — ошибка push; утилита их не обходит.
func MirrorPushAll(ctx context.Context, dir, url string, timeout time.Duration, log *slog.Logger) error {
	return mirrorPush(ctx, dir, url, timeout, log, "--all")
}

// MirrorPushTags — `git -C <dir> push --tags <url>`: теги клона в url.
//
// БЕЗ force: существующий на приёмной стороне тег с другим OID — отказ
// («already exists»), перезапись тегов запрещена. Отказ здесь — правильное
// поведение.
func MirrorPushTags(ctx context.Context, dir, url string, timeout time.Duration, log *slog.Logger) error {
	return mirrorPush(ctx, dir, url, timeout, log, "--tags")
}

// mirrorPush — общий ранер push mirror-клона по URL.
func mirrorPush(ctx context.Context, dir, url string, timeout time.Duration, log *slog.Logger, flag string) error {
	if err := checkMirrorURL(url); err != nil {
		return err
	}
	if err := checkMirrorDir(dir); err != nil {
		return err
	}
	ctx, cancel := networkTimeout(ctx, timeout)
	defer cancel()
	if _, err := runGit(ctx, dir, log, nil, "push", flag, url); err != nil {
		return fmt.Errorf("git -C %s push %s %s: %w", dir, flag, RedactSecrets(url), err)
	}
	return nil
}

// LocalPath — абсолютный путь, если url git трактует как локальный путь
// (не URL с протоколом и не scp-подобный «user@host:path»); иначе ok=false.
//
// git хранит локальный путь origin в абсолютной форме: `git clone ./src`
// записывает в remote.origin.url полный путь. Поэтому конфигурация с
// относительным путём должна сравниваться и применяться в той же форме —
// иначе путь каждый раз считался бы «изменённым», а записанный обратно
// относительный путь ломал бы обновление клона.
//
// Форма адреса определяется по правилам git для POSIX: «scheme://…» — URL;
// «:» раньше первого «/» — scp-подобный адрес; иначе — путь.
func LocalPath(url string) (string, bool) {
	if url == "" || schemeRe.MatchString(url) {
		return "", false
	}
	if i := strings.IndexAny(url, ":/"); i >= 0 && url[i] == ':' {
		return "", false
	}
	abs, err := filepath.Abs(url)
	if err != nil {
		return "", false
	}
	return filepath.Clean(abs), true
}

// SameRemote — два адреса указывают на один удалённый репозиторий.
//
// Для нелокальных адресов сравнение точное. Локальные пути считаются
// равными, если указывают на один каталог. git записывает origin абсолютным,
// но ненормализованным путём (сим-ссылки и «..» сохраняются), а конфигурация
// может задавать тот же репозиторий относительным путём или через сим-ссылку:
// обе стороны нормализуются (Clean + EvalSymlinks), чтобы расхождение форм
// не выглядело как смена адреса.
func SameRemote(a, b string) bool {
	if a == b {
		return true
	}
	pa, oka := LocalPath(a)
	pb, okb := LocalPath(b)
	if !oka || !okb {
		return false
	}
	ra, errA := filepath.EvalSymlinks(pa)
	rb, errB := filepath.EvalSymlinks(pb)
	if errA != nil || errB != nil {
		return false
	}
	return ra == rb
}

// CloneOriginURL — URL remote origin существующего клона. ok=false, если
// remote origin не настроен: каталог является git-репозиторием, но не
// клоном (например, интеграционным репозиторием движка).
func CloneOriginURL(ctx context.Context, dir string, log *slog.Logger) (url string, ok bool, err error) {
	if err := checkMirrorDir(dir); err != nil {
		return "", false, err
	}
	out, err := runGit(ctx, dir, log, nil, "config", "--get", "remote.origin.url")
	if err != nil {
		if code, notFound := exitCodeOf(err); notFound && code == 1 {
			return "", false, nil // remote.origin.url не задан
		}
		return "", false, fmt.Errorf("git config --get remote.origin.url: %w", err)
	}
	url = strings.TrimSpace(out)
	return url, url != "", nil
}

// SetCloneOrigin — `git -C <dir> remote set-url origin <url>`: клон
// обновляется с текущего адреса базового репозитория, если адрес в
// конфигурации изменился.
func SetCloneOrigin(ctx context.Context, dir, url string, log *slog.Logger) error {
	if err := checkMirrorURL(url); err != nil {
		return err
	}
	if err := checkMirrorDir(dir); err != nil {
		return err
	}
	if _, err := runGit(ctx, dir, log, nil, "remote", "set-url", "origin", url); err != nil {
		return fmt.Errorf("git remote set-url origin %s: %w", RedactSecrets(url), err)
	}
	return nil
}

// IsGitRepository — проверка, что dir — git-репозиторий
// (`git -C <dir> rev-parse --git-dir`). Односторонний режим выбирает по ней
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
		return fmt.Errorf("gitbulk: некорректный URL зеркалирования %q", RedactSecrets(url))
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
