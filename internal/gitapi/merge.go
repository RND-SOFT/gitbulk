package gitapi

import (
	"context"
	"fmt"
	"strings"
)

// MergeBase — ближайший общий предок коммитов a и b.
//
// ok=false — общей базы нет (несвязанные истории, §25.4). Это НЕ ошибка:
// exit 1 merge-base — штатный ответ «нет общего предка», решение об отсечении
// таких веток принимает движок, а не git-слой.
func (r *Repo) MergeBase(ctx context.Context, a, b Hash) (Hash, bool, error) {
	if !isHash(string(a)) || !isHash(string(b)) {
		return "", false, fmt.Errorf("gitbulk: некорректные хэши merge-base %q %q", a, b)
	}
	out, err := r.git(ctx, "merge-base", string(a), string(b))
	if err != nil {
		if code, ok := exitCodeOf(err); ok && code == 1 {
			return "", false, nil
		}
		return "", false, fmt.Errorf("git merge-base %s %s: %w", a, b, err)
	}
	base := firstLine(out)
	if !isHash(base) {
		return "", false, fmt.Errorf("git merge-base %s %s: неожиданный вывод %q", a, b, out)
	}
	return Hash(base), true, nil
}

// IsAncestor сообщает, является ли a предком b (exit 0 → true, 1 → false,
// прочее — ошибка).
func (r *Repo) IsAncestor(ctx context.Context, a, b Hash) (bool, error) {
	if !isHash(string(a)) || !isHash(string(b)) {
		return false, fmt.Errorf("gitbulk: некорректные хэши is-ancestor %q %q", a, b)
	}
	_, err := r.git(ctx, "merge-base", "--is-ancestor", string(a), string(b))
	if err == nil {
		return true, nil
	}
	if code, ok := exitCodeOf(err); ok && code == 1 {
		return false, nil
	}
	return false, fmt.Errorf("git merge-base --is-ancestor %s %s: %w", a, b, err)
}

// MergeTree выполняет слияние ours + theirs через `git merge-tree --write-tree`.
//
// Plumbing-команда: не нужен worktree/index — работает в bare-репозитории
// и НЕ создаёт незавершённых merge-состояний (важно для §25.6).
//
// Коды выхода:
//   - 0 — чистое слияние: первая строка stdout = OID результирующего дерева;
//   - 1 — конфликт: первая строка stdout = «best effort» дерево (НЕ используем),
//     остальной вывод сохраняем в ConflictInfo для диагностики;
//   - прочее — ошибка. Несвязанные истории — тоже ошибка (git 128, «refusing
//     to merge unrelated histories»): --allow-unrelated-histories сознательно
//     НЕ передаём (§25.4), несвязанные ветки движок отсекает через MergeBase.
//
// Особенность: exit 1 возвращается и при «несливаемых» аргументах (например,
// отсутствующий объект) — тогда stdout ПУСТОЙ, а диагностика в stderr.
// Такой случай классифицируем как ошибку, а не конфликт.
func (r *Repo) MergeTree(ctx context.Context, ours, theirs Hash) (MergeResult, error) {
	if !isHash(string(ours)) || !isHash(string(theirs)) {
		return MergeResult{}, fmt.Errorf("gitbulk: некорректные хэши merge-tree %q %q", ours, theirs)
	}
	out, err := r.git(ctx, "merge-tree", "--write-tree", string(ours), string(theirs))
	if err == nil {
		tree := firstLine(out)
		if !isHash(tree) {
			return MergeResult{}, fmt.Errorf("git merge-tree %s %s: неожиданный вывод %q", ours, theirs, out)
		}
		return MergeResult{Tree: Hash(tree), Clean: true}, nil
	}
	if code, ok := exitCodeOf(err); ok && code == 1 {
		if strings.TrimSpace(out) == "" {
			// exit 1 с пустым stdout — не конфликт, а ошибка git (§9.3: настоящий
			// конфликт всегда сопровождается выводом информации о нём).
			return MergeResult{}, fmt.Errorf("git merge-tree %s %s: %w", ours, theirs, err)
		}
		// Конфликт: «best effort» дерево из первой строки не используем,
		// остальной вывод — диагностика конфликтов (список конфликтных файлов).
		return MergeResult{Clean: false, ConflictInfo: strings.TrimSpace(outputAfterFirstLine(out))}, nil
	}
	return MergeResult{}, fmt.Errorf("git merge-tree %s %s: %w", ours, theirs, err)
}

// commitIdentityEnv — идентичность служебных коммитов gitbulk (merge-коммиты).
var commitIdentityEnv = []string{
	"GIT_AUTHOR_NAME=gitbulk",
	"GIT_AUTHOR_EMAIL=gitbulk@localhost",
	"GIT_COMMITTER_NAME=gitbulk",
	"GIT_COMMITTER_EMAIL=gitbulk@localhost",
}

// CommitTree создаёт коммит с деревом tree, родителями parents (в порядке
// следования) и сообщением msg — для merge-коммитов движка (§9).
//
// Идентичность фиксирована (gitbulk), даты НЕ фиксируются — текущие:
// датирование управляется через GIT_AUTHOR_DATE/GIT_COMMITTER_DATE
// окружения (используется тестами; env передаётся поверх os.Environ()).
func (r *Repo) CommitTree(ctx context.Context, tree Hash, parents []Hash, msg string) (Hash, error) {
	if !isHash(string(tree)) {
		return "", fmt.Errorf("gitbulk: некорректный хэш дерева %q", tree)
	}
	args := make([]string, 0, 3+2*len(parents))
	args = append(args, "commit-tree", string(tree))
	for _, p := range parents {
		if !isHash(string(p)) {
			return "", fmt.Errorf("gitbulk: некорректный родитель %q", p)
		}
		args = append(args, "-p", string(p))
	}
	args = append(args, "-m", msg)

	out, err := r.gitEnv(ctx, commitIdentityEnv, args...)
	if err != nil {
		return "", fmt.Errorf("git commit-tree: %w", err)
	}
	h := firstLine(out)
	if !isHash(h) {
		return "", fmt.Errorf("git commit-tree: неожиданный вывод %q", out)
	}
	return Hash(h), nil
}

// firstLine — первая строка вывода (OID дерева/коммита), обрезанная от
// trailing-пробелов и CR.
func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s
}

// outputAfterFirstLine — вывод после первой строки (диагностика конфликтов
// merge-tree: первая строка — «best effort» дерево, остальное — конфликты).
func outputAfterFirstLine(s string) string {
	i := strings.IndexByte(s, '\n')
	if i < 0 || i == len(s)-1 {
		return ""
	}
	return s[i+1:]
}
