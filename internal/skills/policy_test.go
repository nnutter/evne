package skills_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/githubmeta"
	"github.com/nnutter/evne/internal/lockfile"
	"github.com/nnutter/evne/internal/skills"
)

type stubResolver struct {
	res       githubmeta.Resolution
	err       error
	calls     int
	lastOwner string
	lastRepo  string
	lastRef   string
	lastAge   time.Duration
}

func (s *stubResolver) Resolve(_ context.Context, owner, repo, ref string, minAge time.Duration) (githubmeta.Resolution, error) {
	s.calls++
	s.lastOwner = owner
	s.lastRepo = repo
	s.lastRef = ref
	s.lastAge = minAge
	return s.res, s.err
}

func TestAddNonGitHubSourceRequiresApproval(t *testing.T) {
	t.Parallel()

	repoURL := createBareRepo(t, map[string]string{
		"skills/demo/SKILL.md": "---\nname: demo\n---\n# Demo\n",
	})
	paths := skills.Paths{
		SkillsDir: filepath.Join(t.TempDir(), ".agents", "skills"),
		LockPath:  filepath.Join(t.TempDir(), "state", ".skill-lock.json"),
	}

	// Fails closed when neither AllowNonGitHub nor ApproveNonGitHub is set.
	_, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{})
	require.ErrorContains(t, err, "non-GitHub")
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "demo"))

	// Declining approval prevents installation.
	_, err = skills.Add(t.Context(), repoURL, paths, skills.AddOptions{
		ApproveNonGitHub: func(req skills.NonGitHubSourceRequest) (bool, error) {
			assert.Equal(t, "install", req.Action)
			assert.Equal(t, repoURL, req.URL)
			return false, nil
		},
	})
	require.ErrorContains(t, err, "not approved")
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "demo"))

	// Accepting approval installs normally.
	installed, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{
		ApproveNonGitHub: func(_ skills.NonGitHubSourceRequest) (bool, error) {
			return true, nil
		},
	})
	require.NoError(t, err)
	require.Len(t, installed, 1)
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "demo", "SKILL.md"))
}

func TestAddGitHubDelayPropagatesError(t *testing.T) {
	t.Parallel()

	paths := skills.Paths{
		SkillsDir: filepath.Join(t.TempDir(), ".agents", "skills"),
		LockPath:  filepath.Join(t.TempDir(), "state", ".skill-lock.json"),
	}
	resolver := &stubResolver{
		err: &githubmeta.RepoTooNewError{
			Owner:  "evil",
			Repo:   "fresh-kit",
			Age:    2 * 24 * time.Hour,
			MinAge: 7 * 24 * time.Hour,
		},
	}

	_, err := skills.Add(t.Context(), "evil/fresh-kit", paths, skills.AddOptions{
		MinAge:   skills.DefaultMinAge,
		Resolver: resolver,
	})
	require.ErrorContains(t, err, "created 2d ago")
	assert.Equal(t, 1, resolver.calls)
	assert.Equal(t, "evil", resolver.lastOwner)
	assert.Equal(t, "fresh-kit", resolver.lastRepo)
	assert.Equal(t, skills.DefaultMinAge, resolver.lastAge)
}

func TestSyncUpdateMinAgePolicyBlocksReportDelayedStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		resolverErr error
		wantErrors  int
		wantReason  string
	}{
		{
			name: "repo too new",
			resolverErr: &githubmeta.RepoTooNewError{
				Owner:  "good",
				Repo:   "skills",
				Age:    2 * 24 * time.Hour,
				MinAge: 7 * 24 * time.Hour,
			},
			wantReason: "created 2d ago",
		},
		{
			name: "no eligible commit",
			resolverErr: &githubmeta.NoEligibleCommitError{
				Owner:  "good",
				Repo:   "skills",
				Ref:    "refs/heads/main",
				MinAge: 7 * 24 * time.Hour,
			},
			wantReason: "no eligible commit",
		},
		{
			name: "activity page limit",
			resolverErr: &githubmeta.ActivityPageLimitError{
				Owner:  "good",
				Repo:   "skills",
				Ref:    "refs/heads/main",
				Pages:  10,
				MinAge: 7 * 24 * time.Hour,
			},
			wantReason: "exceeded 10 activity pages",
		},
		{
			name: "release page limit",
			resolverErr: &githubmeta.ReleasePageLimitError{
				Owner:  "good",
				Repo:   "skills",
				Pages:  10,
				MinAge: 7 * 24 * time.Hour,
			},
			wantReason: "exceeded 10 release pages",
		},
		{
			name:        "resolver failure",
			resolverErr: errors.New("github API returned 500"),
			wantErrors:  1,
			wantReason:  "github API returned 500",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			baseDir := t.TempDir()
			paths := skills.Paths{
				SkillsDir: filepath.Join(baseDir, "skills"),
				LockPath:  filepath.Join(baseDir, "lock", ".skill-lock.json"),
			}
			require.NoError(t, lockfile.Write(paths.LockPath, lockfile.File{
				Version: lockfile.CurrentVersion,
				Skills: map[string]lockfile.Entry{
					"alpha": {
						Source:     "good/skills",
						SourceType: "github",
						SourceURL:  "https://github.com/good/skills.git",
						Ref:        "refs/heads/main",
					},
				},
			}))

			resolver := &stubResolver{err: tc.resolverErr}
			report, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
				Update:   true,
				MinAge:   skills.DefaultMinAge,
				Resolver: resolver,
			})
			require.NoError(t, err)
			assert.Equal(t, 1, resolver.calls)
			if tc.wantErrors > 0 {
				require.Len(t, report.Errors, tc.wantErrors)
				assert.ErrorContains(t, report.Errors[0].Err, tc.wantReason)
				return
			}
			assert.Empty(t, report.Errors)
			require.Len(t, report.Skills, 1)
			assert.Equal(t, skills.StatusDelayed, report.Skills[0].Status)
			assert.Contains(t, report.Skills[0].Reason, tc.wantReason)
			assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "alpha"))
		})
	}
}

func TestSyncUpdateGitHubDelayReportsDelayedStatus(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	repo := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v1\n",
	})
	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}
	_, err := skills.Add(t.Context(), repo.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	lock, err := lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	v1Entry := lock.Skills["alpha"]
	v1Commit := v1Entry.Commit

	// Push v2, but simulate GitHub delay pinning back to v1Commit.
	repo.commitAndPush(t, "Alpha v2", map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v2\n",
	}, nil)

	// Re-label the locked entry as a GitHub source pointing at our local bare repo.
	v1Entry.SourceType = "github"
	v1Entry.Source = "good/skills"
	lock.Skills["alpha"] = v1Entry
	require.NoError(t, lockfile.Write(paths.LockPath, lock))

	resolver := &stubResolver{
		res: githubmeta.Resolution{
			Commit:         v1Commit,
			LatestCommit:   "abcdef1234567890abcdef1234567890abcdef12",
			LatestPushedAt: now.Add(-2 * 24 * time.Hour),
			Delayed:        true,
		},
	}

	report, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:   true,
		MinAge:   skills.DefaultMinAge,
		Resolver: resolver,
		Now:      func() time.Time { return now },
	})
	require.NoError(t, err)
	assert.Empty(t, report.Errors)
	require.Len(t, report.Skills, 1)
	assert.Equal(t, skills.StatusDelayed, report.Skills[0].Status)
	assert.Contains(t, report.Skills[0].Reason, "abcdef1")
	assert.Contains(t, report.Skills[0].Reason, "2d ago")

	// Disk remains on v1.
	got, err := os.ReadFile(filepath.Join(paths.SkillsDir, "alpha", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(got), "Alpha v1")
}

func TestSyncUpdateGitHubDelayInstallsOlderEligibleCommit(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	repo := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v1\n",
	})
	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}
	_, err := skills.Add(t.Context(), repo.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	// Push v2 (eligible) and v3 (too new).
	repo.commitAndPush(t, "Alpha v2", map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v2\n",
	}, nil)
	v2Commit := gitRevParse(t, repo.workDir, "HEAD")

	repo.commitAndPush(t, "Alpha v3", map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v3\n",
	}, nil)
	v3Commit := gitRevParse(t, repo.workDir, "HEAD")

	lock, err := lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	entry := lock.Skills["alpha"]
	entry.SourceType = "github"
	entry.Source = "good/skills"
	lock.Skills["alpha"] = entry
	require.NoError(t, lockfile.Write(paths.LockPath, lock))

	resolver := &stubResolver{
		res: githubmeta.Resolution{
			Commit:         v2Commit,
			LatestCommit:   v3Commit,
			LatestPushedAt: now.Add(-1 * 24 * time.Hour),
			Delayed:        true,
		},
	}

	report, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:   true,
		MinAge:   skills.DefaultMinAge,
		Resolver: resolver,
		Now:      func() time.Time { return now },
	})
	require.NoError(t, err)
	assert.Empty(t, report.Errors)
	require.Len(t, report.Skills, 1)
	assert.Equal(t, skills.StatusUpdated, report.Skills[0].Status)
	assert.Contains(t, report.Skills[0].Reason, "delayed")

	got, err := os.ReadFile(filepath.Join(paths.SkillsDir, "alpha", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(got), "Alpha v2")
}

func TestSyncNonGitHubApprovalAndRestoreSkipsPolicy(t *testing.T) {
	t.Parallel()

	repo := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v1\n",
	})
	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}
	_, err := skills.Add(t.Context(), repo.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	// Restore without --update skips non-GitHub approval and min-age delay.
	skillFile := filepath.Join(paths.SkillsDir, "alpha", "SKILL.md")
	require.NoError(t, os.WriteFile(skillFile, []byte("drifted\n"), 0o600))
	restoreReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{})
	require.NoError(t, err)
	assert.Empty(t, restoreReport.Errors)
	assert.Equal(t, skills.StatusRestored, restoreReport.Skills[0].Status)

	// Dry-run update on non-GitHub without AllowNonGitHub reports skipped.
	dryReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{DryRun: true, Update: true})
	require.NoError(t, err)
	assert.Equal(t, skills.StatusSkipped, dryReport.Skills[0].Status)

	// Declining interactive approval skips the update.
	repo.commitAndPush(t, "Alpha v2", map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v2\n",
	}, nil)
	declineReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update: true,
		ApproveNonGitHub: func(_ skills.NonGitHubSourceRequest) (bool, error) {
			return false, nil
		},
	})
	require.NoError(t, err)
	assert.Empty(t, declineReport.Errors)
	assert.Equal(t, skills.StatusSkipped, declineReport.Skills[0].Status)

	// Missing callback fails closed in syncErrors.
	failReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{Update: true})
	require.NoError(t, err)
	require.Len(t, failReport.Errors, 1)
	require.ErrorContains(t, failReport.Errors[0].Err, "non-GitHub")

	// --min-age and --allow-non-github require --update.
	_, err = skills.Sync(t.Context(), paths, skills.SyncOptions{MinAge: skills.DefaultMinAge})
	require.ErrorContains(t, err, "--update")
	_, err = skills.Sync(t.Context(), paths, skills.SyncOptions{AllowNonGitHub: true})
	require.ErrorContains(t, err, "--update")
}

func TestDiffWithUpdateAppliesGitHubDelay(t *testing.T) {
	t.Parallel()

	repo := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# v1\n",
	})
	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}
	_, err := skills.Add(t.Context(), repo.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	lock, err := lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	v1Commit := lock.Skills["alpha"].Commit

	repo.commitAndPush(t, "Alpha v2", map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# v2\n",
	}, nil)

	entry := lock.Skills["alpha"]
	entry.SourceType = "github"
	entry.Source = "good/skills"
	lock.Skills["alpha"] = entry
	require.NoError(t, lockfile.Write(paths.LockPath, lock))

	resolver := &stubResolver{
		res: githubmeta.Resolution{
			Commit:  v1Commit,
			Delayed: true,
		},
	}

	diffText, err := skills.Diff(t.Context(), "alpha", paths, skills.DiffOptions{
		WithUpdate: true,
		MinAge:     skills.DefaultMinAge,
		Resolver:   resolver,
	})
	require.NoError(t, err)
	assert.Empty(t, diffText)
	assert.Equal(t, 1, resolver.calls)
}

func TestPerSourceMinAgeAcrossAddSyncAndDiff(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	ownRepo := newUpdatableRepo(t, map[string]string{
		"skills/own/SKILL.md": "---\nname: own\n---\n# Own v1\n",
	})
	thirdPartyRepo := newUpdatableRepo(t, map[string]string{
		"skills/third/SKILL.md": "---\nname: third\n---\n# Third v1\n",
	})
	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}
	_, err := skills.Add(t.Context(), ownRepo.url, paths, skills.AddOptions{
		AllowNonGitHub: true,
		MinAgeForSource: func(_ string) time.Duration {
			return 0
		},
	})
	require.NoError(t, err)
	_, err = skills.Add(t.Context(), thirdPartyRepo.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	lock, err := lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	ownEntry := lock.Skills["own"]
	ownEntry.SourceType = "github"
	ownEntry.Source = "nnutter/skills"
	lock.Skills["own"] = ownEntry

	thirdEntry := lock.Skills["third"]
	thirdV1Commit := thirdEntry.Commit
	thirdEntry.SourceType = "github"
	thirdEntry.Source = "thirdparty/skills"
	lock.Skills["third"] = thirdEntry
	require.NoError(t, lockfile.Write(paths.LockPath, lock))

	ownRepo.commitAndPush(t, "Own v2", map[string]string{
		"skills/own/SKILL.md": "---\nname: own\n---\n# Own v2\n",
	}, nil)
	thirdPartyRepo.commitAndPush(t, "Third v2", map[string]string{
		"skills/third/SKILL.md": "---\nname: third\n---\n# Third v2\n",
	}, nil)

	resolver := &stubResolver{
		res: githubmeta.Resolution{
			Commit:         thirdV1Commit,
			LatestCommit:   "fedcba9876543210fedcba9876543210fedcba98",
			LatestPushedAt: now.Add(-1 * 24 * time.Hour),
			Delayed:        true,
		},
	}
	minAgeFn := func(src string) time.Duration {
		if src == "nnutter/skills" {
			return 0
		}
		return 3 * 24 * time.Hour
	}

	// Sync updates own immediately without calling resolver, while holding back third for 3d.
	report, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:          true,
		MinAgeForSource: minAgeFn,
		Resolver:        resolver,
		Now:             func() time.Time { return now },
	})
	require.NoError(t, err)
	assert.Empty(t, report.Errors)
	assert.Equal(t, 1, resolver.calls)
	assert.Equal(t, "thirdparty", resolver.lastOwner)
	assert.Equal(t, 3*24*time.Hour, resolver.lastAge)
	assert.Equal(t, []skills.SyncSkillResult{
		{Name: "own", Status: skills.StatusUpdated, Reason: report.Skills[0].Reason},
		{Name: "third", Status: skills.StatusDelayed, Reason: "newer commit fedcba9 pushed 1d ago; waiting for 3d"},
	}, report.Skills)

	// Diff with update honors MinAgeForSource.
	diffText, err := skills.Diff(t.Context(), "third", paths, skills.DiffOptions{
		WithUpdate:      true,
		MinAgeForSource: minAgeFn,
		Resolver:        resolver,
	})
	require.NoError(t, err)
	assert.Empty(t, diffText)
	assert.Equal(t, 2, resolver.calls)

	// Sync rejects MinAgeForSource without Update.
	_, err = skills.Sync(t.Context(), paths, skills.SyncOptions{MinAgeForSource: minAgeFn})
	require.ErrorContains(t, err, "--update")
}

func gitRevParse(t *testing.T, dir, ref string) string {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", "rev-parse", ref)
	cmd.Dir = dir
	cmd.Env = sanitizedGitEnv(t)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git rev-parse %s failed: %s", ref, string(out))
	return strings.TrimSpace(string(out))
}
