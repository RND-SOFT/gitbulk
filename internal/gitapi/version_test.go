package gitapi

import (
	"strings"
	"testing"
)

func TestCheckGitVersion(t *testing.T) {
	if err := CheckGitVersion(); err != nil {
		t.Fatalf("CheckGitVersion(): %v", err)
	}
}

func TestCheckGitVersionGitNotFound(t *testing.T) {
	t.Setenv("PATH", "")
	err := CheckGitVersion()
	if err == nil {
		t.Fatal("ожидалась ошибка: git не найден в PATH")
	}
	if !strings.Contains(err.Error(), "не найден") {
		t.Fatalf("ошибка должна сообщать об отсутствии git: %v", err)
	}
}

func TestParseGitVersion(t *testing.T) {
	cases := []struct {
		in    string
		major int
		minor int
		ok    bool
	}{
		{"git version 2.47.3", 2, 47, true},
		{"git version 2.38", 2, 38, true},
		{"git version 2.37.9", 2, 37, true},
		// Windows-сборки добавляют суффикс после патча
		{"git version 2.47.3.windows.1", 2, 47, true},
		// Apple-сборки: версия + скобочный суффикс
		{"git version 2.39 (Apple Git-150)", 2, 39, true},
		{"git version 3.1.0", 3, 1, true},
		{"git version 1.7.10", 1, 7, true},
		{"git version 2.47.3\n", 2, 47, true},
		{"git version", 0, 0, false},
		{"git version 2", 0, 0, false},
		{"git version x.y", 0, 0, false},
		{"случайный вывод", 0, 0, false},
	}
	for _, c := range cases {
		major, minor, err := parseGitVersion(c.in)
		if c.ok {
			if err != nil {
				t.Errorf("parseGitVersion(%q): неожиданная ошибка: %v", c.in, err)
				continue
			}
			if major != c.major || minor != c.minor {
				t.Errorf("parseGitVersion(%q) = %d.%d, ожидалось %d.%d",
					c.in, major, minor, c.major, c.minor)
			}
			continue
		}
		if err == nil {
			t.Errorf("parseGitVersion(%q): ожидалась ошибка, получено %d.%d", c.in, major, minor)
		}
	}
}

func TestVersionTooOld(t *testing.T) {
	cases := []struct {
		major, minor int
		tooOld       bool
	}{
		{2, 38, false},
		{2, 39, false},
		{2, 47, false},
		{3, 0, false},
		{2, 37, true},
		{2, 0, true},
		{1, 99, true},
	}
	for _, c := range cases {
		if got := versionTooOld(c.major, c.minor); got != c.tooOld {
			t.Errorf("versionTooOld(%d.%d) = %v, ожидалось %v", c.major, c.minor, got, c.tooOld)
		}
	}
}
