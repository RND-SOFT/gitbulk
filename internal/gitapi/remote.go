package gitapi

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// remoteNameRe — допустимые имена remote. Имя становится частью путей
// refs/remotes/<name>/… и refs/sync/baseline/<name>/…, поэтому «/» запрещён
// (иначе пространства refs «сливаются»), как и прочие спецсимволы.
var remoteNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// validRemoteName — защитная валидация имени remote (§4.1: имена приходят
// из конфигурации; отсекаем всё, что ломает пути refs или парсинг аргументов).
func validRemoteName(name string) bool {
	if !remoteNameRe.MatchString(name) {
		return false
	}
	// Дополнительно: «..» (обход каталогов), суффикс «.lock» (конфликт
	// с lock-файлами) и «heads» (спец-имя в refs/remotes/<name>/heads).
	return !strings.Contains(name, "..") && !strings.HasSuffix(name, ".lock") && name != "heads"
}

// checkRemoteName — обёртка валидации для методов с remote-аргументом.
func (r *Repo) checkRemoteName(name string) error {
	if !validRemoteName(name) {
		return fmt.Errorf("gitbulk: некорректное имя remote %q", name)
	}
	return nil
}

// validRemoteURL — минимальная защита от значений, которые git мог бы
// принять за опции (например, начинающихся с «-»).
func validRemoteURL(url string) bool {
	return url != "" && !strings.HasPrefix(url, "-") && !strings.ContainsAny(url, " \t\n\r\x00")
}

// EnsureRemote настраивает remote name → url.
//
// `git remote add` выполняется только при отсутствии remote, но конфиг
// перезаписывается ВСЕГДА: `git remote add` создаёт refspec по умолчанию
// «+refs/heads/*:refs/remotes/<name>/*» — без явной перезаписи останется
// «двойной» корень без /heads, и fetch поведёт себя не так, как ожидает
// движок (ревью B4).
func (r *Repo) EnsureRemote(name, url string) error {
	if err := r.checkRemoteName(name); err != nil {
		return err
	}
	if !validRemoteURL(url) {
		return fmt.Errorf("gitbulk: некорректный URL remote %s: %q", name, RedactSecrets(url))
	}
	ctx := context.Background()

	out, err := r.git(ctx, "remote")
	if err != nil {
		return fmt.Errorf("git remote: %w", err)
	}
	if !slices.Contains(strings.Fields(out), name) {
		if _, err := r.git(ctx, "remote", "add", name, url); err != nil {
			return fmt.Errorf("git remote add %s: %w", name, err)
		}
	}

	// URL мог измениться в конфигурации между запусками — перезаписываем.
	if _, err := r.git(ctx, "config", "--replace-all", "remote."+name+".url", url); err != nil {
		return fmt.Errorf("git config remote.%s.url: %w", name, err)
	}
	// «+» обязателен: без него переписанная на remote история (rebase после
	// push) выглядит для fetch как ошибка вместо штатного обновления
	// remote-tracking ref (§8.2 MODIFIED, а не сбой).
	if _, err := r.git(ctx, "config", "--replace-all", "remote."+name+".fetch",
		"+refs/heads/*:refs/remotes/"+name+"/heads/*"); err != nil {
		return fmt.Errorf("git config remote.%s.fetch: %w", name, err)
	}
	// Запрет авто-follow тегов: теги попадают в refs/tags ТОЛЬКО явно
	// (FetchTag), иначе fetch затаскивает случайные теги в общее
	// пространство (§4.4, §13.1).
	if _, err := r.git(ctx, "config", "--replace-all", "remote."+name+".tagopt", "--no-tags"); err != nil {
		return fmt.Errorf("git config remote.%s.tagopt: %w", name, err)
	}
	return nil
}

// Fetch получает все ветки remote по настроенному refspec.
//
// `--prune` чистит ТОЛЬКО refs/remotes/<remote>/heads/* — область действия
// refspec: локальные ветки, baseline refs/sync/… и теги не затрагиваются (§6).
// `--no-tags` — двойная страховка от авто-follow тегов (вдобавок к tagopt).
func (r *Repo) Fetch(ctx context.Context, remote string) error {
	if err := r.checkRemoteName(remote); err != nil {
		return err
	}
	ctx, cancel := r.netCtx(ctx)
	defer cancel()
	if _, err := r.git(ctx, "fetch", "--prune", "--no-tags", remote); err != nil {
		return fmt.Errorf("git fetch %s: %w", remote, err)
	}
	return nil
}

// FetchTag получает конкретный тег в refs/tags/<tag>.
//
// Специально БЕЗ force: если локальный тег уже существует с другим OID,
// git отклонит обновление («would clobber existing tag»), и вызывающая
// сторона трактует это как конфликт тегов (§13.4) — перезапись запрещена.
func (r *Repo) FetchTag(ctx context.Context, remote, tag string) error {
	if err := r.checkRemoteName(remote); err != nil {
		return err
	}
	if !validTagName(tag) {
		return fmt.Errorf("gitbulk: некорректное имя тега %q", tag)
	}
	ctx, cancel := r.netCtx(ctx)
	defer cancel()
	if _, err := r.git(ctx, "fetch", "--no-tags", remote,
		"refs/tags/"+tag+":refs/tags/"+tag); err != nil {
		return fmt.Errorf("git fetch %s tag %s: %w", remote, tag, err)
	}
	return nil
}
