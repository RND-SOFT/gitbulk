package gitapi

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// openIsolated открывает репозиторий в чистом окружении — для внутренних
// тестов, не использующих gittest (внешний тест-пакет gitapi_test импортирует
// gittest, который импортирует gitapi, поэтому здесь gittest недоступен).
func openIsolated(t *testing.T) *Repo {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := filepath.Join(t.TempDir(), "srv.git")
	r, err := Open(dir)
	if err != nil {
		t.Fatalf("Open(%s): %v", dir, err)
	}
	return r
}

func TestSetLoggerNilKeepsDefault(t *testing.T) {
	r := openIsolated(t)
	r.SetLogger(nil)
	if r.log() == nil {
		t.Fatal("логгер не должен становиться nil")
	}
}

func TestSetNetworkTimeout(t *testing.T) {
	r := openIsolated(t)
	r.SetNetworkTimeout(0) // неположительное → значение по умолчанию
	if r.networkTimeout != DefaultNetworkTimeout {
		t.Fatalf("networkTimeout = %v, ожидалось %v", r.networkTimeout, DefaultNetworkTimeout)
	}
	r.SetNetworkTimeout(42 * time.Second)
	if r.networkTimeout != 42*time.Second {
		t.Fatalf("networkTimeout = %v", r.networkTimeout)
	}
}

func TestValidRefAndHash(t *testing.T) {
	// валидные полные refs
	for _, ref := range []string{
		"refs/heads/main", "refs/heads/feature/x", "refs/tags/v1.0",
		"refs/remotes/up/heads/main", "refs/sync/baseline/up/heads/dev",
	} {
		if !validRef(ref) {
			t.Errorf("validRef(%q) = false, ожидалось true", ref)
		}
	}
	// невалидные
	for _, ref := range []string{
		"", "heads/main", "refs/", "refs/heads/", "refs/heads/a..b",
		"refs/heads/a b", "refs/heads/-x", "refs/heads/.hidden",
		"refs/heads/x.lock", "refs/heads/a//b", "refs/heads/x.",
	} {
		if validRef(ref) {
			t.Errorf("validRef(%q) = true, ожидалось false", ref)
		}
	}

	// хэши: 40 hex (SHA-1) и 64 hex (SHA-256)
	if !isHash("0123456789abcdef0123456789abcdef01234567") {
		t.Error("isHash(40 hex) = false")
	}
	if !isHash("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef") {
		t.Error("isHash(64 hex) = false")
	}
	for _, bad := range []string{
		"", "zzz", strings.ToUpper("0123456789abcdef0123456789abcdef01234567"), // заглавные — нет
		"0123456789abcdef0123456789abcdef0123456",   // 39
		"0123456789abcdef0123456789abcdef012345678", // 41
	} {
		if isHash(bad) {
			t.Errorf("isHash(%q) = true, ожидалось false", bad)
		}
	}
}

func TestValidRemoteName(t *testing.T) {
	for _, name := range []string{"r1", "1x", "github-com", "a.b_c-d", "x9", "Remote1"} {
		if !validRemoteName(name) {
			t.Errorf("validRemoteName(%q) = false, ожидалось true", name)
		}
	}
	for _, name := range []string{
		"", "-x", "a/b", "a..b", "x.lock", "heads", "a b", "привет", "a\tb",
	} {
		if validRemoteName(name) {
			t.Errorf("validRemoteName(%q) = true, ожидалось false", name)
		}
	}
}

// TestRedactSecrets — userinfo URL маскируется в логах/ошибках (ревью В3):
// секрет из адреса вида «https://user:token@example.com/...» не должен утекать.
func TestRedactSecrets(t *testing.T) {
	cases := map[string]string{
		"https://user:token@example.com/org/repo.git": "https://***@example.com/org/repo.git",
		"https://token@example.com/org/repo.git":      "https://***@example.com/org/repo.git",
		"ssh://git:pass@gitlab.com:2222/org/repo.git": "ssh://***@gitlab.com:2222/org/repo.git",
		// пароль содержит «@» — маскируется всё до последнего «@» адреса
		"https://user:p" + "@" + "ss@example.com/o/r.git": "https://***@example.com/o/r.git",
		// scp-подобная форма: «git@» — имя пользователя, не секрет.
		"git@example.com:org/repo.git":                       "git@example.com:org/repo.git",
		"https://example.com/org/repo.git":                   "https://example.com/org/repo.git",
		"https://example.com/org/repo@v1.git":                "https://example.com/org/repo@v1.git", // «@» в пути — не userinfo
		"git push https://user:pass@h/x.git refs/heads/main": "git push https://***@h/x.git refs/heads/main",
	}
	for in, want := range cases {
		if got := RedactSecrets(in); got != want {
			t.Errorf("RedactSecrets(%q) = %q, ожидалось %q", in, got, want)
		}
	}
}
