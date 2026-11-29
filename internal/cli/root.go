package cli

import (
	"io"

	"charm.land/log/v2"
	"github.com/spf13/cobra"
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
	return root
}

// NewLogger creates the standard application logger writing to w.
func NewLogger(w io.Writer) *log.Logger {
	return log.NewWithOptions(w, log.Options{
		ReportTimestamp: false,
	})
}
