package gitapi

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// staleLockAge — порог «старости» lock-файла ref (§25.6).
// Свежий lock: вероятно, работает другой процесс (§3.1) — это ошибка,
// синхронизацию продолжать нельзя. Старый lock: остаток убитой транзакции
// update-ref — удаляем и продолжаем.
//
// Порог заметно меньше типичного периода запуска (cron раз в час): после
// жёсткого падения (SIGKILL/OOM посреди update-ref --stdin) следующий
// плановый запуск должен зачистить остаток, а не отклониться второй раз.
const staleLockAge = 10 * time.Minute

// Health проверяет состояние репозитория после возможного аварийного
// завершения предыдущего запуска (§25.6) и приводит его в консистентное
// состояние.
//
//  1. `git rev-parse --git-dir` — репозиторий валиден;
//  2. рекурсивный скан lock-файлов (*.lock) в refs/heads/, refs/remotes/,
//     refs/sync/: старше staleLockAge — удалить (warn в лог), свежие —
//     ошибка со списком путей.
//
// Незавершённых merge в bare-репозитории НЕ БЫВАЕТ: merge-tree --write-tree
// работает только с объектами, никогда не трогает worktree/index (которых
// в bare-репозитории нет) — незавершённых merge-состояний он не создаёт.
// Теги (refs/tags) не сканируем: теги никогда не удаляются (§13.6),
// их lock-файлы не могут быть «остатком отменённой операции».
func (r *Repo) Health(ctx context.Context) error {
	if _, err := r.git(ctx, "rev-parse", "--git-dir"); err != nil {
		return fmt.Errorf("git health: репозиторий %s невалиден: %w", r.dir, err)
	}

	now := time.Now()
	var stale, fresh []string
	for _, root := range []string{"refs/heads", "refs/remotes", "refs/sync"} {
		base := filepath.Join(r.dir, filepath.FromSlash(root))
		if _, err := os.Stat(base); err != nil {
			// Каталога нет — нет и lock-файлов (например, refs/sync ещё не создан).
			continue
		}
		// Ошибки обхода отдельных записей некритичны — пропускаем их.
		_ = filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".lock") {
				return nil
			}
			info, ierr := d.Info()
			if ierr != nil || now.Sub(info.ModTime()) <= staleLockAge {
				fresh = append(fresh, path)
				return nil
			}
			stale = append(stale, path)
			return nil
		})
	}

	for _, p := range stale {
		r.log().Warn("gitbulk: удалён устаревший lock-файл (остаток убитой транзакции)", "path", p)
		if err := os.Remove(p); err != nil {
			return fmt.Errorf("git health: не удалось удалить устаревший lock-файл %s: %w", p, err)
		}
	}
	if len(fresh) > 0 {
		return fmt.Errorf("git health: свежие lock-файлы в %s — возможно, работает другой процесс: %s",
			r.dir, strings.Join(fresh, ", "))
	}
	return nil
}
