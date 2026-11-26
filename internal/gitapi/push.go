package gitapi

import (
	"context"
	"fmt"
)

// Push отправляет коммит sha в ветку branch remote:
// `git push <remote> <sha>:refs/heads/<branch>`.
//
// ВСЕГДА без force (§3.3, §11.2): отказ (protected branch, non-fast-forward,
// сеть, права) — ошибка с хвостом stderr; классификацию «транспортная или
// нет» выполняет движок. Сервис не обходит ограничения удалённого репозитория.
func (r *Repo) Push(ctx context.Context, remote string, sha Hash, branch string) error {
	if err := r.checkRemoteName(remote); err != nil {
		return err
	}
	if !isHash(string(sha)) {
		return fmt.Errorf("gitbulk: некорректный хэш push %q", sha)
	}
	if !validBranchName(branch) {
		return fmt.Errorf("gitbulk: некорректное имя ветки push %q", branch)
	}
	ctx, cancel := r.netCtx(ctx)
	defer cancel()
	if _, err := r.git(ctx, "push", remote, string(sha)+":refs/heads/"+branch); err != nil {
		return fmt.Errorf("git push %s refs/heads/%s: %w", remote, branch, err)
	}
	return nil
}

// PushDelete удаляет ветку branch на remote (§10). Без force: отказ
// удаления (protected branch, denyDeletes) — обычная ошибка.
func (r *Repo) PushDelete(ctx context.Context, remote, branch string) error {
	if err := r.checkRemoteName(remote); err != nil {
		return err
	}
	if !validBranchName(branch) {
		return fmt.Errorf("gitbulk: некорректное имя ветки удаления %q", branch)
	}
	ctx, cancel := r.netCtx(ctx)
	defer cancel()
	if _, err := r.git(ctx, "push", remote, "--delete", "refs/heads/"+branch); err != nil {
		return fmt.Errorf("git push %s --delete refs/heads/%s: %w", remote, branch, err)
	}
	return nil
}

// PushTag отправляет локальный тег tag в remote (§13.3). Без force: тег с
// другим OID на remote — конфликт тегов, перезапись запрещена (§13.4).
func (r *Repo) PushTag(ctx context.Context, remote, tag string) error {
	if err := r.checkRemoteName(remote); err != nil {
		return err
	}
	if !validTagName(tag) {
		return fmt.Errorf("gitbulk: некорректное имя тега %q", tag)
	}
	ctx, cancel := r.netCtx(ctx)
	defer cancel()
	if _, err := r.git(ctx, "push", remote, "refs/tags/"+tag); err != nil {
		return fmt.Errorf("git push %s refs/tags/%s: %w", remote, tag, err)
	}
	return nil
}
