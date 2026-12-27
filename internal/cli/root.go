package cli

import (
	"io"

	"charm.land/log/v2"
	"github.com/spf13/cobra"

	"github.com/nnutter/evne/internal/cli/add"
	"github.com/nnutter/evne/internal/cli/config"
	"github.com/nnutter/evne/internal/cli/diff"
	"github.com/nnutter/evne/internal/cli/list"
	"github.com/nnutter/evne/internal/cli/prune"
	"github.com/nnutter/evne/internal/cli/remove"
	"github.com/nnutter/evne/internal/cli/sync"
)

// New builds the root evne command.
func New(version string) *cobra.Command {
	root := &cobra.Command{
		Use:           "evne",
		Short:         "Manage global agent skills",
		Version:       version,
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			log.SetDefault(NewLogger(cmd.ErrOrStderr()))
		},
	}
	root.AddCommand(add.NewCommand())
	root.AddCommand(config.NewCommand())
	root.AddCommand(diff.NewCommand())
	root.AddCommand(list.NewCommand())
	root.AddCommand(prune.NewCommand())
	root.AddCommand(remove.NewCommand())
	root.AddCommand(sync.NewCommand())
	return root
}

// NewLogger creates the standard application logger writing to w.
func NewLogger(w io.Writer) *log.Logger {
	return log.NewWithOptions(w, log.Options{
		ReportTimestamp: false,
	})
}
