package gitapi

import (
	"context"
	"fmt"
	"strings"
)

// lsRemote выполняет `git ls-remote <flags> <remote> <patterns…>` и разбирает
// вывод. Ключ результата — ПОЛНОЕ имя ref (refs/heads/…, refs/tags/…).
func (r *Repo) lsRemote(ctx context.Context, remote string, flags, patterns []string) (map[string]Hash, error) {
	if err := r.checkRemoteName(remote); err != nil {
		return nil, err
	}
	args := make([]string, 0, 2+len(flags)+len(patterns))
	args = append(args, "ls-remote")
	args = append(args, flags...)
	args = append(args, remote)
	args = append(args, patterns...)
	out, err := r.git(ctx, args...)
	if err != nil {
		return nil, fmt.Errorf("git ls-remote %s: %w", remote, err)
	}
	return parseLsRemote(out), nil
}

// parseLsRemote разбирает вывод ls-remote: строки «<oid>\t<ref>».
//
// Строки с суффиксом «^{}» ОТБРАСЫВАЮТСЯ: для annotated-тега ls-remote выдаёт
// ДВЕ строки — <tag-oid> refs/tags/v1 и <commit-oid> refs/tags/v1^{} (peeled).
// OID тега — непиленный objectname (ревью K3; согласовано с Tags()).
func parseLsRemote(out string) map[string]Hash {
	m := make(map[string]Hash)
	for _, line := range strings.Split(out, "\n") {
		oid, ref, ok := splitRefLine(line)
		if !ok {
			continue
		}
		if strings.HasSuffix(ref, "^{}") {
			continue
		}
		m[ref] = Hash(oid)
	}
	return m
}

// LsRemoteHeads возвращает свежие ветки remote: refs/heads/* → короткое имя.
func (r *Repo) LsRemoteHeads(ctx context.Context, remote string) (map[string]Hash, error) {
	ctx, cancel := r.netCtx(ctx)
	defer cancel()
	full, err := r.lsRemote(ctx, remote, []string{"--heads"}, nil)
	if err != nil {
		return nil, err
	}
	res := make(map[string]Hash, len(full))
	for ref, oid := range full {
		res[strings.TrimPrefix(ref, "refs/heads/")] = oid
	}
	return res, nil
}

// LsRemoteBranch возвращает актуальный OID одной ветки remote — свежие данные
// перед push (§11.1: между fetch и push ветка могла измениться).
// Отсутствие ветки — не ошибка: («», false, nil).
func (r *Repo) LsRemoteBranch(ctx context.Context, remote, branch string) (Hash, bool, error) {
	if !validBranchName(branch) {
		return "", false, fmt.Errorf("gitbulk: некорректное имя ветки %q", branch)
	}
	ctx, cancel := r.netCtx(ctx)
	defer cancel()
	m, err := r.lsRemote(ctx, remote, nil, []string{"refs/heads/" + branch})
	if err != nil {
		return "", false, err
	}
	oid, ok := m["refs/heads/"+branch]
	return oid, ok, nil
}

// LsRemoteTags возвращает свежие теги remote: refs/tags/* → имя тега,
// OID тега БЕЗ peel (см. parseLsRemote).
func (r *Repo) LsRemoteTags(ctx context.Context, remote string) (map[string]Hash, error) {
	ctx, cancel := r.netCtx(ctx)
	defer cancel()
	full, err := r.lsRemote(ctx, remote, []string{"--tags"}, nil)
	if err != nil {
		return nil, err
	}
	res := make(map[string]Hash, len(full))
	for ref, oid := range full {
		name := strings.TrimPrefix(ref, "refs/tags/")
		if name == "" || name == ref {
			continue
		}
		res[name] = oid
	}
	return res, nil
}
