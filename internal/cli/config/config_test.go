package config_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/cli"
)

func TestConfigShowUsesXDGConfigHome(t *testing.T) {
	configHome := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", configHome)
	configPath := filepath.Join(configHome, "evne", "config.toml")
	_, statErr := os.Stat(configPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	stdout, err := runCLI(t, "config", "show")
	require.NoError(t, err)
	assert.Contains(t, stdout, "[settings]")
	assert.Contains(t, stdout, "minimum_release_age")
	assert.Contains(t, stdout, "7d")

	contents, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.Equal(t, stdout, string(contents))
}

func TestConfigSetGetAppendRemoveAndRmAlias(t *testing.T) {
	configHome := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", configHome)

	stdout, err := runCLI(t, "config", "set", "minimum_release_age", "14d")
	require.NoError(t, err)
	assert.Empty(t, stdout)

	stdout, err = runCLI(t, "config", "get", "minimum_release_age")
	require.NoError(t, err)
	assert.Equal(t, "14d\n", stdout)

	stdout, err = runCLI(t, "config", "append", "minimum_release_age_excludes", "trusted-org/*", "exact/repo")
	require.NoError(t, err)
	assert.Empty(t, stdout)
	stdout, err = runCLI(t, "config", "get", "minimum_release_age_excludes")
	require.NoError(t, err)
	assert.Equal(t, "github.com/exact/repo\ngithub.com/trusted-org/*\n", stdout)

	stdout, err = runCLI(t, "config", "rm", "minimum_release_age_excludes", "TRUSTED-ORG/*")
	require.NoError(t, err)
	assert.Empty(t, stdout)
	stdout, err = runCLI(t, "config", "get", "minimum_release_age_excludes")
	require.NoError(t, err)
	assert.Equal(t, "github.com/exact/repo\n", stdout)

	_, err = runCLI(t, "config", "remove", "minimum_release_age_excludes")
	require.NoError(t, err)
	stdout, err = runCLI(t, "config", "get", "minimum_release_age_excludes")
	require.NoError(t, err)
	assert.Empty(t, stdout)

	_, err = runCLI(t, "config", "remove", "minimum_release_age")
	require.NoError(t, err)
	stdout, err = runCLI(t, "config", "get", "minimum_release_age")
	require.NoError(t, err)
	assert.Equal(t, "7d\n", stdout)
}

func TestConfigHelpAndGetDoNotCreateFile(t *testing.T) {
	configHome := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", configHome)
	configPath := filepath.Join(configHome, "evne", "config.toml")

	stdout, err := runCLI(t, "config")
	require.NoError(t, err)
	assert.Contains(t, stdout, "show")
	assert.Contains(t, stdout, "append")
	assert.Contains(t, stdout, "get")
	_, statErr := os.Stat(configPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	stdout, err = runCLI(t, "config", "get", "minimum_release_age")
	require.NoError(t, err)
	assert.Equal(t, "7d\n", stdout)
	_, statErr = os.Stat(configPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestConfigRejectsInvalidChangesAndInvalidFile(t *testing.T) {
	configHome := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", configHome)
	configPath := filepath.Join(configHome, "evne", "config.toml")
	require.NoError(t, os.MkdirAll(filepath.Dir(configPath), 0o750))
	original := "[settings]\nminimum_release_age = \"10d\"\n"
	require.NoError(t, os.WriteFile(configPath, []byte(original), 0o600))

	tests := []struct {
		name    string
		args    []string
		wantErr string
	}{
		{
			name:    "unknown setting",
			args:    []string{"config", "set", "future_setting", "true"},
			wantErr: "unknown config setting",
		},
		{
			name:    "invalid duration",
			args:    []string{"config", "set", "minimum_release_age", "soon"},
			wantErr: "invalid duration",
		},
		{
			name:    "append duration",
			args:    []string{"config", "append", "minimum_release_age", "1d"},
			wantErr: "only list settings",
		},
		{
			name:    "remove duration with value",
			args:    []string{"config", "remove", "minimum_release_age", "1d"},
			wantErr: "takes no value",
		},
		{
			name:    "invalid exclude pattern",
			args:    []string{"config", "set", "minimum_release_age_excludes", "*/*"},
			wantErr: "invalid owner",
		},
	}
	for _, tc := range tests {
		_, err := runCLI(t, tc.args...)
		require.ErrorContains(t, err, tc.wantErr, "case=%s", tc.name)
	}
	after, err := os.ReadFile(configPath)
	require.NoError(t, err)
	assert.Equal(t, original, string(after))

	require.NoError(t, os.WriteFile(configPath, []byte("[settings\n"), 0o600))
	_, err = runCLI(t, "config", "set", "minimum_release_age", "0")
	require.ErrorContains(t, err, "parse config")
	after, err = os.ReadFile(configPath)
	require.NoError(t, err)
	assert.Equal(t, "[settings\n", string(after))
}

func runCLI(t *testing.T, args ...string) (string, error) {
	t.Helper()

	var stdout bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetOut(&stdout)
	cmd.SetErr(new(bytes.Buffer))
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return stdout.String(), err
}
