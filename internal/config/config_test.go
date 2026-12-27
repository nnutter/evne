package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/config"
	"github.com/nnutter/evne/internal/githubmeta"
)

func TestResolvePath(t *testing.T) {
	t.Parallel()

	assert.Equal(
		t,
		filepath.Join("/custom/xdg", "evne", "config.toml"),
		config.ResolvePath("/custom/xdg", "/home/alice"),
	)
	assert.Equal(
		t,
		filepath.Join("/home/alice", ".config", "evne", "config.toml"),
		config.ResolvePath("", "/home/alice"),
	)
}

func TestLoadMissingFileReturnsDefault(t *testing.T) {
	t.Parallel()

	cfg, err := config.Load(filepath.Join(t.TempDir(), "missing.toml"))
	require.NoError(t, err)
	assert.Equal(t, githubmeta.DefaultMinAge, cfg.DefaultMinAge())
	assert.Equal(t, githubmeta.DefaultMinAge, cfg.MinAgeForSource("owner/repo"))
}

func TestLoadSettingsExcludesAndSourcesPrecedence(t *testing.T) {
	t.Parallel()

	content := `
[settings]
minimum_release_age = "10d"
minimum_release_age_excludes = [
  "github.com/trusted-org/*",
  "exact-excluded/repo",
]
extra_files_excludes = [
  "github.com/trusted-org/*",
  "exact-extra/repo",
]

[sources]
"github.com/nnutter/*" = { minimum_release_age = "0" }
"github.com/nnutter/untrusted-fork" = { minimum_release_age = "14d" }
"github.com/trusted-org/slow-repo" = { minimum_release_age = "5d" }
"vercel-labs/agent-skills" = { minimum_release_age = "3d" }
"github.com/empty-override/*" = {}
`
	path := writeConfigFile(t, content)
	cfg, err := config.Load(path)
	require.NoError(t, err)

	assert.Equal(t, 10*24*time.Hour, cfg.DefaultMinAge())
	// Exact [sources] override beats owner wildcard.
	assert.Equal(t, 14*24*time.Hour, cfg.MinAgeForSource("nnutter/untrusted-fork"))
	// Owner wildcard in [sources] applies case-insensitively and across host forms.
	assert.Equal(t, time.Duration(0), cfg.MinAgeForSource("NNutter/Skills"))
	assert.Equal(t, time.Duration(0), cfg.MinAgeForSource("www.github.com/NNutter/Skills.git"))
	// Exact [sources] override beats owner exclude.
	assert.Equal(t, 5*24*time.Hour, cfg.MinAgeForSource("trusted-org/slow-repo"))
	// Owner wildcard exclude applies to other repos under the owner.
	assert.Equal(t, time.Duration(0), cfg.MinAgeForSource("trusted-org/fast-repo"))
	// Exact exclude applies.
	assert.Equal(t, time.Duration(0), cfg.MinAgeForSource("exact-excluded/repo"))
	// Shorthand exact override applies.
	assert.Equal(t, 3*24*time.Hour, cfg.MinAgeForSource("github.com/vercel-labs/agent-skills"))
	// Empty [sources] table does not override to zero.
	assert.Equal(t, 10*24*time.Hour, cfg.MinAgeForSource("empty-override/demo"))
	// Unmatched source uses global setting.
	assert.Equal(t, 10*24*time.Hour, cfg.MinAgeForSource("other/skills"))
	// Unparseable source falls back to global default.
	assert.Equal(t, 10*24*time.Hour, cfg.MinAgeForSource("invalid"))

	// Extra-file exclusions apply to matching exact and owner-wildcard sources.
	assert.True(t, cfg.ExtraFilesExcludedForSource("trusted-org/slow-repo"))
	assert.True(t, cfg.ExtraFilesExcludedForSource("www.github.com/Trusted-Org/Other.git"))
	assert.True(t, cfg.ExtraFilesExcludedForSource("exact-extra/repo"))
	assert.False(t, cfg.ExtraFilesExcludedForSource("nnutter/untrusted-fork"))
	assert.False(t, cfg.ExtraFilesExcludedForSource("invalid"))
}

func TestLoadExplicitZeroGlobalDefault(t *testing.T) {
	t.Parallel()

	path := writeConfigFile(t, "[settings]\nminimum_release_age = \"0\"\n")
	cfg, err := config.Load(path)
	require.NoError(t, err)
	assert.Equal(t, time.Duration(0), cfg.MinAgeForSource("any/repo"))
	assert.Equal(t, time.Duration(0), cfg.DefaultMinAge())
}

func TestLoadRejectsInvalidConfigs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{
			name:    "invalid toml syntax",
			content: "[settings\nminimum_release_age = \"7d\"\n",
			wantErr: "parse config",
		},
		{
			name:    "unknown top-level key",
			content: "[unknown]\nfoo = \"bar\"\n",
			wantErr: "parse config",
		},
		{
			name:    "unknown settings key",
			content: "[settings]\nmin_age = \"7d\"\n",
			wantErr: "parse config",
		},
		{
			name:    "unknown source key",
			content: "[sources]\n\"nnutter/*\" = { min_age = \"0\" }\n",
			wantErr: "parse config",
		},
		{
			name:    "negative global duration",
			content: "[settings]\nminimum_release_age = \"-1d\"\n",
			wantErr: "cannot be negative",
		},
		{
			name:    "invalid source duration",
			content: "[sources]\n\"nnutter/*\" = { minimum_release_age = \"soon\" }\n",
			wantErr: "invalid duration",
		},
		{
			name:    "wildcard owner rejected",
			content: "[settings]\nminimum_release_age_excludes = [\"*/*\"]\n",
			wantErr: "invalid owner",
		},
		{
			name:    "invalid extra files exclude pattern",
			content: "[settings]\nextra_files_excludes = [\"*/*\"]\n",
			wantErr: "settings.extra_files_excludes",
		},
		{
			name:    "wildcard owner with host rejected",
			content: "[sources]\n\"github.com/*/*\" = { minimum_release_age = \"0\" }\n",
			wantErr: "invalid owner",
		},
		{
			name:    "single segment rejected",
			content: "[sources]\n\"*\" = { minimum_release_age = \"0\" }\n",
			wantErr: "expected owner/repo",
		},
		{
			name:    "too many segments rejected",
			content: "[sources]\n\"github.com/a/b/c\" = { minimum_release_age = \"0\" }\n",
			wantErr: "expected owner/repo",
		},
		{
			name:    "host without repo rejected",
			content: "[sources]\n\"github.com/nnutter\" = { minimum_release_age = \"0\" }\n",
			wantErr: "after host",
		},
		{
			name:    "duplicate normalized source keys rejected",
			content: "[sources]\n\"nnutter/*\" = { minimum_release_age = \"0\" }\n\"github.com/nnutter/*\" = { minimum_release_age = \"7d\" }\n",
			wantErr: "duplicates normalized key",
		},
	}
	for _, tc := range tests {
		path := writeConfigFile(t, tc.content)
		_, err := config.Load(path)
		require.ErrorContains(t, err, tc.wantErr, "case=%s", tc.name)
	}
}

func TestSettingsRoundTripAndListOperations(t *testing.T) {
	t.Parallel()

	missing := filepath.Join(t.TempDir(), "config.toml")
	settings, err := config.ReadSettings(missing)
	require.NoError(t, err)
	_, statErr := os.Stat(missing)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	values, err := config.Get(settings, "minimum_release_age")
	require.NoError(t, err)
	assert.Equal(t, []string{"7d"}, values)

	require.NoError(t, config.Set(&settings, "minimum_release_age", []string{" 24h "}))
	require.NoError(t, config.Append(&settings, "minimum_release_age_excludes", []string{
		"trusted-org/*",
		"exact-excluded/repo",
		"github.com/trusted-org/*",
	}))
	values, err = config.Get(settings, "minimum_release_age_excludes")
	require.NoError(t, err)
	assert.Equal(t, []string{"github.com/exact-excluded/repo", "github.com/trusted-org/*"}, values)

	require.NoError(t, config.Append(&settings, "extra_files_excludes", []string{
		"trusted-org/*",
		"exact-extra/repo",
	}))
	values, err = config.Get(settings, "extra_files_excludes")
	require.NoError(t, err)
	assert.Equal(t, []string{"github.com/exact-extra/repo", "github.com/trusted-org/*"}, values)

	require.NoError(t, config.Remove(&settings, "minimum_release_age_excludes", []string{"TRUSTED-ORG/*"}))
	values, err = config.Get(settings, "minimum_release_age_excludes")
	require.NoError(t, err)
	assert.Equal(t, []string{"github.com/exact-excluded/repo"}, values)

	path := filepath.Join(t.TempDir(), "evne", "config.toml")
	require.NoError(t, config.SaveSettings(path, settings))
	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	readBack, err := config.ReadSettings(path)
	require.NoError(t, err)
	values, err = config.Get(readBack, "minimum_release_age")
	require.NoError(t, err)
	assert.Equal(t, []string{"24h"}, values)
	values, err = config.Get(readBack, "minimum_release_age_excludes")
	require.NoError(t, err)
	assert.Equal(t, []string{"github.com/exact-excluded/repo"}, values)
	values, err = config.Get(readBack, "extra_files_excludes")
	require.NoError(t, err)
	assert.Equal(t, []string{"github.com/exact-extra/repo", "github.com/trusted-org/*"}, values)

	runtimeCfg, err := config.Load(path)
	require.NoError(t, err)
	assert.Equal(t, 24*time.Hour, runtimeCfg.DefaultMinAge())

	require.NoError(t, config.Remove(&readBack, "minimum_release_age", nil))
	values, err = config.Get(readBack, "minimum_release_age")
	require.NoError(t, err)
	assert.Equal(t, []string{"7d"}, values)
	require.NoError(t, config.Remove(&readBack, "minimum_release_age_excludes", nil))
	values, err = config.Get(readBack, "minimum_release_age_excludes")
	require.NoError(t, err)
	assert.Empty(t, values)
}

func TestLoadSettingsCreatesDefaultFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "nested", "config.toml")
	settings, err := config.LoadSettings(path)
	require.NoError(t, err)
	values, err := config.Get(settings, "minimum_release_age")
	require.NoError(t, err)
	assert.Equal(t, []string{"7d"}, values)

	info, err := os.Stat(path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	runtimeCfg, err := config.Load(path)
	require.NoError(t, err)
	assert.Equal(t, githubmeta.DefaultMinAge, runtimeCfg.DefaultMinAge())
}

func TestSettingsPreservesSourceOverridesWhenEditing(t *testing.T) {
	t.Parallel()

	path := writeConfigFile(t, `[settings]
minimum_release_age = "10d"

[sources]
"github.com/nnutter/*" = { minimum_release_age = "0" }
`)
	settings, err := config.ReadSettings(path)
	require.NoError(t, err)
	require.NoError(t, config.Set(&settings, "minimum_release_age", []string{"5d"}))
	require.NoError(t, config.SaveSettings(path, settings))

	cfg, err := config.Load(path)
	require.NoError(t, err)
	assert.Equal(t, 5*24*time.Hour, cfg.DefaultMinAge())
	assert.Equal(t, time.Duration(0), cfg.MinAgeForSource("nnutter/demo"))
}

func TestSettingsRejectInvalidChanges(t *testing.T) {
	t.Parallel()

	settings, err := config.ReadSettings(filepath.Join(t.TempDir(), "missing.toml"))
	require.NoError(t, err)
	tests := []struct {
		name    string
		change  func() error
		wantErr string
	}{
		{
			name:    "unknown setting",
			change:  func() error { return config.Set(&settings, "future_setting", []string{"true"}) },
			wantErr: "unknown config setting",
		},
		{
			name:    "invalid duration",
			change:  func() error { return config.Set(&settings, "minimum_release_age", []string{"soon"}) },
			wantErr: "invalid duration",
		},
		{
			name:    "negative duration",
			change:  func() error { return config.Set(&settings, "minimum_release_age", []string{"-1d"}) },
			wantErr: "cannot be negative",
		},
		{
			name:    "duration wrong value count",
			change:  func() error { return config.Set(&settings, "minimum_release_age", []string{"1d", "2d"}) },
			wantErr: "takes one value",
		},
		{
			name:    "invalid exclude pattern",
			change:  func() error { return config.Set(&settings, "minimum_release_age_excludes", []string{"*/*"}) },
			wantErr: "invalid owner",
		},
		{
			name:    "append duration",
			change:  func() error { return config.Append(&settings, "minimum_release_age", []string{"1d"}) },
			wantErr: "only list settings",
		},
		{
			name:    "remove duration with value",
			change:  func() error { return config.Remove(&settings, "minimum_release_age", []string{"1d"}) },
			wantErr: "takes no value",
		},
	}
	for _, tc := range tests {
		err := tc.change()
		require.ErrorContains(t, err, tc.wantErr, "case=%s", tc.name)
	}

	values, err := config.Get(settings, "minimum_release_age")
	require.NoError(t, err)
	assert.Equal(t, []string{"7d"}, values)
	values, err = config.Get(settings, "minimum_release_age_excludes")
	require.NoError(t, err)
	assert.Empty(t, values)
}

func TestSettingsFailClosedOnInvalidExistingFile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{
			name:    "invalid toml",
			content: "[settings\nminimum_release_age = \"7d\"\n",
			wantErr: "parse config",
		},
		{
			name:    "unknown key",
			content: "[unknown]\nfoo = 1\n",
			wantErr: "parse config",
		},
		{
			name:    "invalid duration",
			content: "[settings]\nminimum_release_age = \"soon\"\n",
			wantErr: "invalid duration",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := writeConfigFile(t, tc.content)
			_, err := config.ReadSettings(path)
			require.ErrorContains(t, err, tc.wantErr)
			_, err = config.LoadSettings(path)
			require.ErrorContains(t, err, tc.wantErr)
			after, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, tc.content, string(after))
		})
	}
}

func writeConfigFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}
