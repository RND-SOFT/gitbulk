package cli

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"
)

// Version — версия gitbulk. По умолчанию "dev"; переопределяется при сборке:
//
//	go build -ldflags "-X github.com/RnD-Soft/gitbulk/internal/cli.Version=1.2.3"
var Version = "dev"

// newVersionCommand — команда вывода версии (включая версию Go сборки).
func newVersionCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "version",
		Short:        "Версия gitbulk",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprintf(cmd.OutOrStdout(), "gitbulk %s\n%s\n", Version, runtime.Version())
			return nil
		},
	}
}
