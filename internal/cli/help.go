package cli

import (
	"github.com/spf13/cobra"
)

// envHelpKey — ключ аннотации cobra, под которой команда хранит
// описание своих ENV-переменных (печатается в конце справки).
const envHelpKey = "gitbulk/env-help"

const envHelpMirror = `  GITBULK_CONFIG   путь к gitbulk.yml (по умолчанию ./gitbulk.yml)
  GITBULK_DRYRUN   dry run (толерантный bool: true/yes/y/1/on/t)
  GITBULK_TWOWAY   экспериментальный двусторонний режим
  LOG_LEVEL        уровень логирования: debug, info, warn, error`

const envHelpSync = `  GITBULK_SYNC_CONFIG  путь к gitbulk.sync.yml (по умолчанию ./gitbulk.sync.yml)
  LOG_LEVEL            уровень логирования: debug, info, warn, error`

// usageTemplate — русскоязычный usage: без ANSI-пестроты, флаги выровнены
// средствами pflag (FlagUsages), в конце — ENV-переменные команды.
//
// Используются стандартные шаблонные функции cobra (rpad,
// trimTrailingWhitespaces, gt, eq) и встроенная index для чтения аннотации.
const usageTemplate = `ИСПОЛЬЗОВАНИЕ:{{if .Runnable}}
  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{.CommandPath}} <команда> [флаги]{{end}}{{if gt (len .Aliases) 0}}

АЛИАСЫ:
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

ПРИМЕРЫ:
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}

КОМАНДЫ:{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

ФЛАГИ:
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

ОБЩИЕ ФЛАГИ:
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{with index .Annotations "gitbulk/env-help"}}

ПЕРЕМЕННЫЕ ОКРУЖЕНИЯ:
{{.}}{{end}}{{if .HasAvailableSubCommands}}

СПРАВКА: «gitbulk help <команда>» или «gitbulk <команда> --help».{{end}}
`

// helpTemplate — краткий заголовок (Long/Short) + usage-блок.
const helpTemplate = `{{with (or .Long .Short)}}{{. | trimTrailingWhitespaces}}

{{end}}{{if or .Runnable .HasSubCommands}}{{.UsageString}}{{end}}`

// applyTemplates ставит шаблоны на корень: cobra наследует usage/help-шаблоны
// родителя, поэтому все подкоманды печатаются одинаково.
func applyTemplates(root *cobra.Command) {
	root.SetUsageTemplate(usageTemplate)
	root.SetHelpTemplate(helpTemplate)
}

// newHelpCommand — команда «gitbulk help [команда]».
// Повторяет встроенную cobra-логику, но с русскими текстами.
func newHelpCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "help [команда]",
		Short: "Справка по команде",
		Long: `Справка по командам gitbulk.

Без аргументов печатает общую справку; «gitbulk help sync» — справку по sync.`,
		Run: func(cmd *cobra.Command, args []string) {
			target, _, err := cmd.Root().Find(args)
			if target == nil || err != nil {
				cmd.Printf("Неизвестная тема справки: %v\n", args)
				_ = cmd.Root().Usage()
				return
			}
			target.InitDefaultHelpFlag()
			if err := target.Help(); err != nil {
				cmd.PrintErrln("Ошибка вывода справки:", err)
			}
		},
	}
}
