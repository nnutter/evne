package cli_test

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/cli"
)

func TestRootHelp(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--help"})

	require.NoError(t, cmd.ExecuteContext(t.Context()))
	assert.Contains(t, stdout.String(), "Manage global agent skills")
	assert.Empty(t, stderr.String())
}

func TestRootVersion(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	cmd := cli.New("v0.1.0")
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs([]string{"--version"})

	require.NoError(t, cmd.ExecuteContext(t.Context()))
	assert.Contains(t, stdout.String(), "v0.1.0")
	assert.Empty(t, stderr.String())
}
