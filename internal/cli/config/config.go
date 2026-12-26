// Package config implements the "evne config" subcommand.
package config

import (
	"fmt"

	"github.com/spf13/cobra"

	coreconfig "github.com/nnutter/evne/internal/config"
)

// NewCommand builds the "config" subcommand and its children.
func NewCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Show or change evne settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(
		showCommand(),
		getCommand(),
		setCommand(),
		appendCommand(),
		removeCommand(),
	)
	return cmd
}

func showCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "Show all settings",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			path, err := coreconfig.DefaultPath()
			if err != nil {
				return err
			}
			settings, err := coreconfig.LoadSettings(path)
			if err != nil {
				return err
			}
			return coreconfig.EncodeSettings(cmd.OutOrStdout(), settings)
		},
	}
}

func getCommand() *cobra.Command {
	return &cobra.Command{
		Use:               "get <setting>",
		Short:             "Print a setting's value",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: completeConfigArgs(completionModeNone),
		RunE: func(cmd *cobra.Command, args []string) error {
			path, err := coreconfig.DefaultPath()
			if err != nil {
				return err
			}
			settings, err := coreconfig.ReadSettings(path)
			if err != nil {
				return err
			}
			values, err := coreconfig.Get(settings, args[0])
			if err != nil {
				return err
			}
			for _, value := range values {
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), value); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func setCommand() *cobra.Command {
	return &cobra.Command{
		Use:               "set <setting> <value>",
		Short:             "Set a setting's value",
		Args:              cobra.ExactArgs(2),
		ValidArgsFunction: completeConfigArgs(completionModeNone),
		RunE: changeSettings(func(settings *coreconfig.Settings, args []string) error {
			return coreconfig.Set(settings, args[0], args[1:])
		}),
	}
}

func appendCommand() *cobra.Command {
	return &cobra.Command{
		Use:               "append <setting> <value>...",
		Short:             "Append values to a list setting",
		Args:              cobra.MinimumNArgs(2),
		ValidArgsFunction: completeConfigArgs(completionModeNone),
		RunE: changeSettings(func(settings *coreconfig.Settings, args []string) error {
			return coreconfig.Append(settings, args[0], args[1:])
		}),
	}
}

func removeCommand() *cobra.Command {
	return &cobra.Command{
		Use:               "remove <setting> [value...]",
		Aliases:           []string{"rm"},
		Short:             "Reset a setting or remove list values",
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: completeConfigArgs(completionModeRemove),
		RunE: changeSettings(func(settings *coreconfig.Settings, args []string) error {
			return coreconfig.Remove(settings, args[0], args[1:])
		}),
	}
}

type changeFunc func(*coreconfig.Settings, []string) error

// changeSettings loads the settings, applies change, and saves the result.
func changeSettings(change changeFunc) func(*cobra.Command, []string) error {
	return func(_ *cobra.Command, args []string) error {
		path, err := coreconfig.DefaultPath()
		if err != nil {
			return err
		}
		settings, err := coreconfig.ReadSettings(path)
		if err != nil {
			return err
		}
		if err := change(&settings, args); err != nil {
			return err
		}
		return coreconfig.SaveSettings(path, settings)
	}
}
