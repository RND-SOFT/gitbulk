// Package version — версия и метаданные сборки gitbulk.
//
// Версия приложения читается из файла VERSION через go:embed на этапе
// компиляции (гайд guides/VERSIONING.md): бинарник всегда знает свою
// версию, флаги линковщика для неё не используются. VERSION —
// build-метаданные, а не конфигурация: рантайм-параметры через env
// не заменяются.
//
// Метаданные сборки (GitCommit, BuildTime, GoVersion) внедряются через
// -ldflags -X при сборке (Makefile/Taskfile); без них — значение по
// умолчанию "unknown".
package version

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var versionFile string

var (
	// Version — из файла VERSION, встраивается при компиляции.
	Version = parseVersion(versionFile)

	GitCommit = "unknown" // переопределяется ldflags
	BuildTime = "unknown" // UTC RFC3339, переопределяется ldflags
	GoVersion = "unknown" // версия инструментария, переопределяется ldflags
)

// parseVersion: TrimSpace; пустое значение → fallback "dev".
func parseVersion(v string) string {
	s := strings.TrimSpace(v)
	if s == "" {
		return "dev"
	}
	return s
}

// Геттеры (инкапсуляция, точка расширения):
func GetVersion() string   { return Version }
func GetGitCommit() string { return GitCommit }
func GetBuildTime() string { return BuildTime }
func GetGoVersion() string { return GoVersion }
