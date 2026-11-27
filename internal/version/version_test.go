package version

import (
	"strings"
	"testing"
)

// TestVersionNotEmpty — версия из файла VERSION непустая (fallback "dev"
// обязателен, пустая строка недопустима).
func TestVersionNotEmpty(t *testing.T) {
	if Version == "" {
		t.Fatal("Version пустая: ожидалось значение из VERSION или fallback «dev»")
	}
	if Version != parseVersion(versionFile) {
		t.Errorf("Version = %q, из файла VERSION парсится %q", Version, parseVersion(versionFile))
	}
}

// TestParseVersion — табличный тест парсера файла VERSION.
func TestParseVersion(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain", in: "0.1.0", want: "0.1.0"},
		{name: "перевод строки", in: "0.1.11.0.0\n", want: "0.1.11.0.0"},
		{name: "пробелы по краям", in: "  1.2.3 \n", want: "1.2.3"},
		{name: "пустой файл", in: "", want: "dev"},
		{name: "одни пробелы", in: "   \n\t", want: "dev"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseVersion(tc.in); got != tc.want {
				t.Errorf("parseVersion(%q) = %q, ожидалось %q", tc.in, got, tc.want)
			}
		})
	}
}

// TestDefaultsNotEmpty — метаданные сборки без ldflags имеют непустые
// дефолты (unknown), строка версии никогда не паникует при выводе.
func TestDefaultsNotEmpty(t *testing.T) {
	for name, v := range map[string]string{
		"GitCommit": GitCommit,
		"BuildTime": BuildTime,
		"GoVersion": GoVersion,
	} {
		if strings.TrimSpace(v) == "" {
			t.Errorf("%s пустой: ожидался дефолт «unknown»", name)
		}
	}
}

// TestGetters — геттеры возвращают переменные пакета.
func TestGetters(t *testing.T) {
	if GetVersion() != Version {
		t.Errorf("GetVersion() = %q, ожидалось %q", GetVersion(), Version)
	}
	if GetGitCommit() != GitCommit {
		t.Errorf("GetGitCommit() = %q, ожидалось %q", GetGitCommit(), GitCommit)
	}
	if GetBuildTime() != BuildTime {
		t.Errorf("GetBuildTime() = %q, ожидалось %q", GetBuildTime(), BuildTime)
	}
	if GetGoVersion() != GoVersion {
		t.Errorf("GetGoVersion() = %q, ожидалось %q", GetGoVersion(), GoVersion)
	}
}
