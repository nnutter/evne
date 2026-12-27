package config

import (
	"strings"

	"github.com/spf13/cobra"

	coreconfig "github.com/nnutter/evne/internal/config"
)

type completionMode int

const (
	completionModeNone completionMode = iota
	completionModeRemove
)

// completeConfigArgs completes setting names, then the value that suits the
// selected setting and command.
func completeConfigArgs(mode completionMode) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(_ *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) == 0 {
			return completeSettingNames(toComplete), cobra.ShellCompDirectiveNoFileComp
		}
		if mode == completionModeRemove {
			return completeRemovableValues(args, toComplete)
		}
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
}

func completeSettingNames(toComplete string) []string {
	candidates := make([]string, 0, len(coreconfig.Keys()))
	for _, key := range coreconfig.Keys() {
		candidates = append(candidates, key.Name+"\t"+key.Description)
	}
	path, err := coreconfig.DefaultPath()
	if err != nil {
		return filterPrefixed(candidates, toComplete)
	}
	settings, err := coreconfig.ReadSettings(path)
	if err != nil {
		return filterPrefixed(candidates, toComplete)
	}
	for _, pattern := range coreconfig.SourcePatterns(settings) {
		candidates = append(candidates, "sources."+pattern+"\tMinimum release age override for "+pattern)
	}
	return filterPrefixed(candidates, toComplete)
}

func completeRemovableValues(args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	key, err := coreconfig.LookupKey(args[0])
	if err != nil {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	if key.Kind != coreconfig.KindList {
		return nil, cobra.ShellCompDirectiveNoFileComp
	}
	path, err := coreconfig.DefaultPath()
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	settings, err := coreconfig.ReadSettings(path)
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	if len(args) > 1 {
		if err := coreconfig.Remove(&settings, args[0], args[1:]); err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
	}
	values, err := coreconfig.Get(settings, args[0])
	if err != nil {
		return nil, cobra.ShellCompDirectiveError
	}
	return filterPrefixed(values, toComplete), cobra.ShellCompDirectiveNoFileComp
}

func filterPrefixed(candidates []string, prefix string) []string {
	matches := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if strings.HasPrefix(candidate, prefix) {
			matches = append(matches, candidate)
		}
	}
	return matches
}
