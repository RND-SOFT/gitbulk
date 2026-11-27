package cli

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/RnD-Soft/gitbulk/internal/version"
)

// mskZone — фиксированная зона MSK (UTC+3): время сборки всегда показываем
// в MSK, независимо от локали машины (правило проекта: отображение — в MSK).
var mskZone = time.FixedZone("MSK", 3*60*60)

// VersionLine — строка версии для вывода пользователю (формат гайда
// guides/VERSIONING.md §7):
//
//	gitbulk version 0.1.0 (commit abc1234, built 2026-11-27T18:30 MSK)
//
// Правила устойчивости: коммит длиннее 7 символов усекается до 7 (короче
// или unknown — как есть); неинтерпретируемое время сборки (unknown, пустое,
// мусор) выводится как есть, без суффикса зоны.
func VersionLine() string {
	return fmt.Sprintf("gitbulk version %s (commit %s, built %s)",
		version.GetVersion(),
		shortCommit(version.GetGitCommit()),
		buildTimeMSK(version.GetBuildTime()),
	)
}

// shortCommit — коммит не длиннее 7 символов; короткие значения
// (включая unknown) возвращаются как есть.
func shortCommit(c string) string {
	if len(c) > 7 {
		return c[:7]
	}
	return c
}

// buildTimeMSK — время сборки: RFC3339 → «2006-01-02T15:04 MSK»
// (конвертация в MSK обязательна). Неинтерпретируемое значение
// (unknown, пустое, мусор) — выводится как есть, без суффикса зоны.
func buildTimeMSK(v string) string {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return v
	}
	return t.In(mskZone).Format("2006-01-02T15:04 MSK")
}

// newVersionCommand — команда вывода версии: версия из embedded файла
// VERSION плюс метаданные сборки (коммит, время), внедрённые ldflags.
func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "version",
		Short:        "Версия gitbulk",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintln(cmd.OutOrStdout(), VersionLine())
			return nil
		},
	}
}
