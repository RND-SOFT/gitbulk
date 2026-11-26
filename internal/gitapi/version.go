package gitapi

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
)

// Минимальная требуемая версия git: `merge-tree --write-tree` появился в 2.38.
const (
	requiredGitMajor = 2
	requiredGitMinor = 38
)

// CheckGitVersion проверяет, что установленный git поддерживает нужные
// команды (merge-tree --write-tree).
func CheckGitVersion() error {
	out, err := runGit(context.Background(), "", slog.Default(), nil, "version")
	if err != nil {
		return fmt.Errorf("проверка версии git: %w", err)
	}
	major, minor, perr := parseGitVersion(strings.TrimSpace(out))
	if perr != nil {
		return fmt.Errorf("проверка версии git: %v (вывод: %q)", perr, strings.TrimSpace(out))
	}
	if versionTooOld(major, minor) {
		return fmt.Errorf("требуется git ≥ %d.%d (merge-tree --write-tree), обнаружена версия %d.%d",
			requiredGitMajor, requiredGitMinor, major, minor)
	}
	return nil
}

// versionTooOld — версия ниже минимально требуемой.
func versionTooOld(major, minor int) bool {
	return major < requiredGitMajor ||
		(major == requiredGitMajor && minor < requiredGitMinor)
}

// parseGitVersion разбирает вывод `git version`:
// «git version 2.47.3», «git version 2.47.3.windows.1»,
// «git version 2.39 (Apple Git-150)». Суффиксы не влияют на major.minor.
func parseGitVersion(s string) (major, minor int, err error) {
	const prefix = "git version "
	if !strings.HasPrefix(s, prefix) {
		return 0, 0, fmt.Errorf("неожиданный формат вывода")
	}
	rest := strings.TrimPrefix(s, prefix)
	tok := rest
	if i := strings.IndexByte(rest, ' '); i >= 0 {
		tok = rest[:i] // отрезаем «(Apple Git-…)» и прочие суффиксы
	}
	parts := strings.Split(tok, ".")
	if len(parts) < 2 {
		return 0, 0, fmt.Errorf("не удалось разобрать номер версии %q", tok)
	}
	if major, err = strconv.Atoi(parts[0]); err != nil {
		return 0, 0, fmt.Errorf("не удалось разобрать major в %q", tok)
	}
	if minor, err = strconv.Atoi(parts[1]); err != nil {
		return 0, 0, fmt.Errorf("не удалось разобрать minor в %q", tok)
	}
	return major, minor, nil
}
