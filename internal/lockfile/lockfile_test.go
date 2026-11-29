package lockfile_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/lockfile"
)

func TestResolvePath(t *testing.T) {
	t.Parallel()

	type testCase struct {
		name         string
		xdgStateHome string
		homeDir      string
		want         string
	}

	cases := []testCase{
		{
			name:         "prefers XDG_STATE_HOME",
			xdgStateHome: "/custom/state",
			homeDir:      "/home/alice",
			want:         filepath.Join("/custom/state", "skills", ".skill-lock.json"),
		},
		{
			name:         "falls back to ~/.local/state",
			xdgStateHome: "",
			homeDir:      "/home/alice",
			want:         filepath.Join("/home/alice", ".local", "state", "skills", ".skill-lock.json"),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, lockfile.ResolvePath(tc.xdgStateHome, tc.homeDir))
		})
	}
}

func TestReadMissingReturnsEmptyV3(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "skills", ".skill-lock.json")
	got, err := lockfile.Read(path)
	require.NoError(t, err)
	assert.Equal(t, lockfile.CurrentVersion, got.Version)
	assert.Empty(t, got.Skills)
}

func TestRoundTripPreservesMetadataAndUnknownFields(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "skills", ".skill-lock.json")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o750))

	initial := `{
  "version": 3,
  "skills": {
    "timber": {
      "source": "nnutter/timber",
      "sourceType": "github",
      "sourceUrl": "https://github.com/nnutter/timber.git",
      "skillPath": "skills/timber/SKILL.md",
      "skillFolderHash": "1af93beea9ddbfd778da9f98de0c904a2d715358",
      "pluginName": "timber-plugin",
      "installedAt": "2026-11-02T07:33:38.005Z",
      "updatedAt": "2026-11-02T07:33:38.005Z",
      "futureField": "keep-me"
    }
  },
  "dismissed": {
    "findSkillsPrompt": true
  },
  "lastSelectedAgents": [
    "codex",
    "gemini-cli"
  ],
  "futureTopLevel": 42
}`
	require.NoError(t, os.WriteFile(path, []byte(initial), 0o600))

	f, err := lockfile.Read(path)
	require.NoError(t, err)

	now := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	lockfile.Upsert(&f, "deep-research", lockfile.Entry{
		Source:          "google-gemini/demolab",
		SourceType:      "github",
		SourceURL:       "https://github.com/google-gemini/demolab.git",
		SkillPath:       "skills/deep-research/SKILL.md",
		SkillFolderHash: "abcdef0123456789abcdef0123456789abcdef01",
	}, now)

	require.NoError(t, lockfile.Write(path, f))

	reloaded, err := lockfile.Read(path)
	require.NoError(t, err)
	assert.Equal(t, lockfile.CurrentVersion, reloaded.Version)
	assert.Contains(t, reloaded.Skills, "timber")
	assert.Contains(t, reloaded.Skills, "deep-research")
	assert.Equal(t, "timber-plugin", reloaded.Skills["timber"].PluginName)
	assert.Equal(t, []string{"codex", "gemini-cli"}, reloaded.LastSelectedAgents)
	assert.JSONEq(t, `{"findSkillsPrompt": true}`, string(reloaded.Dismissed))
	assert.Contains(t, reloaded.Unknown, "futureTopLevel")
	assert.Contains(t, reloaded.Skills["timber"].Unknown, "futureField")

	// Updating an existing skill preserves installedAt while advancing updatedAt.
	later := now.Add(time.Hour)
	lockfile.Upsert(&reloaded, "deep-research", lockfile.Entry{
		Source:          "google-gemini/demolab",
		SourceType:      "github",
		SourceURL:       "https://github.com/google-gemini/demolab.git",
		SkillPath:       "skills/deep-research/SKILL.md",
		SkillFolderHash: "1111111111111111111111111111111111111111",
	}, later)
	assert.Equal(t, "2026-11-29T10:00:00.000Z", reloaded.Skills["deep-research"].InstalledAt)
	assert.Equal(t, "2026-11-29T11:00:00.000Z", reloaded.Skills["deep-research"].UpdatedAt)
}
