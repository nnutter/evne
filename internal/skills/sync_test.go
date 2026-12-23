package skills_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/lockfile"
	"github.com/nnutter/evne/internal/skills"
	"github.com/nnutter/evne/internal/treehash"
)

type updatableRepo struct {
	workDir string
	bareDir string
	url     string
}

func newUpdatableRepo(t *testing.T, files map[string]string) *updatableRepo {
	t.Helper()

	workDir := t.TempDir()
	runGit(t, workDir, "init", "-q", "-b", "main")
	runGit(t, workDir, "config", "user.name", "Test User")
	runGit(t, workDir, "config", "user.email", "test@example.com")

	bareDir := filepath.Join(t.TempDir(), "repo.git")
	runGit(t, workDir, "init", "-q", "--bare", bareDir)
	runGit(t, workDir, "remote", "add", "origin", bareDir)

	repo := &updatableRepo{
		workDir: workDir,
		bareDir: bareDir,
		url:     "file://" + bareDir,
	}
	repo.commitAndPush(t, "Initial skills", files, nil)
	return repo
}

func (r *updatableRepo) commitAndPush(t *testing.T, msg string, writeFiles map[string]string, deleteFiles []string) {
	t.Helper()

	for rel, content := range writeFiles {
		full := filepath.Join(r.workDir, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o750))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
	for _, rel := range deleteFiles {
		full := filepath.Join(r.workDir, filepath.FromSlash(rel))
		require.NoError(t, os.RemoveAll(full))
	}
	runGit(t, r.workDir, "add", "-A")
	runGit(t, r.workDir, "commit", "-q", "-m", msg)
	runGit(t, r.workDir, "push", "-q", "origin", "HEAD:refs/heads/main")
	runGit(t, r.bareDir, "symbolic-ref", "HEAD", "refs/heads/main")
}

func TestSyncReconcilesMissingDriftedAndUntrackedSkills(t *testing.T) {
	t.Parallel()

	repoURL := createBareRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha original\n",
		"skills/beta/SKILL.md":  "---\nname: beta\n---\n# Beta original\n",
		"skills/gamma/SKILL.md": "---\nname: gamma\n---\n# Gamma original\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repoURL, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	// 1. Delete alpha completely (missing).
	require.NoError(t, os.RemoveAll(filepath.Join(paths.SkillsDir, "alpha")))

	// 2. Corrupt beta on disk and drop an extra file inside it (drifted).
	betaDir := filepath.Join(paths.SkillsDir, "beta")
	require.NoError(t, os.WriteFile(filepath.Join(betaDir, "SKILL.md"), []byte("tampered\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(betaDir, "extra.txt"), []byte("unwanted\n"), 0o600))

	// 3. Leave gamma untouched (ok).

	// 4. Create an untracked local skill directory (must be left untouched).
	untrackedFile := filepath.Join(paths.SkillsDir, "local-custom", "SKILL.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(untrackedFile), 0o750))
	require.NoError(t, os.WriteFile(untrackedFile, []byte("# Local\n"), 0o600))

	// Dry run should report missing/drifted/untracked without modifying disk.
	dryReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{DryRun: true})
	require.NoError(t, err)
	assert.Equal(t, []skills.SyncSkillResult{
		{Name: "alpha", Status: skills.StatusNeedsRestore, Reason: "missing"},
		{Name: "beta", Status: skills.StatusNeedsRestore, Reason: "drifted"},
		{Name: "gamma", Status: skills.StatusOK},
	}, dryReport.Skills)
	assert.Equal(t, []string{"local-custom"}, dryReport.Untracked)

	_, alphaMissingErr := os.Stat(filepath.Join(paths.SkillsDir, "alpha"))
	require.ErrorIs(t, alphaMissingErr, os.ErrNotExist)
	tamperedBeta, err := os.ReadFile(filepath.Join(betaDir, "SKILL.md"))
	require.NoError(t, err)
	assert.Equal(t, "tampered\n", string(tamperedBeta))

	report, err := skills.Sync(t.Context(), paths, skills.SyncOptions{})
	require.NoError(t, err)

	assert.Equal(t, []skills.SyncSkillResult{
		{Name: "alpha", Status: skills.StatusRestored, Reason: "missing"},
		{Name: "beta", Status: skills.StatusRestored, Reason: "drifted"},
		{Name: "gamma", Status: skills.StatusOK},
	}, report.Skills)
	assert.Equal(t, []string{"local-custom"}, report.Untracked)

	// Verify alpha was restored.
	alphaBytes, err := os.ReadFile(filepath.Join(paths.SkillsDir, "alpha", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(alphaBytes), "Alpha original")

	// Verify beta was restored and extra file removed.
	betaBytes, err := os.ReadFile(filepath.Join(betaDir, "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(betaBytes), "Beta original")
	_, extraErr := os.Stat(filepath.Join(betaDir, "extra.txt"))
	require.ErrorIs(t, extraErr, os.ErrNotExist)

	// Verify untracked directory was left untouched.
	assert.FileExists(t, untrackedFile)

	// Second sync should report everything ok without needing any restores.
	secondReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{})
	require.NoError(t, err)
	assert.Equal(t, []skills.SyncSkillResult{
		{Name: "alpha", Status: skills.StatusOK},
		{Name: "beta", Status: skills.StatusOK},
		{Name: "gamma", Status: skills.StatusOK},
	}, secondReport.Skills)

	// Verify hashes match after sync.
	for _, name := range []string{"alpha", "beta", "gamma"} {
		hash, err := treehash.HashDir(filepath.Join(paths.SkillsDir, name))
		require.NoError(t, err)
		assert.Len(t, hash, 40)
	}
}

func TestSyncFiltersBySkillAndSource(t *testing.T) {
	t.Parallel()

	repoA := createBareRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha\n",
	})
	repoB := createBareRepo(t, map[string]string{
		"skills/beta/SKILL.md": "---\nname: beta\n---\n# Beta\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repoA, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)
	_, err = skills.Add(t.Context(), repoB, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	// Tamper with both skills and add an untracked directory.
	require.NoError(t, os.WriteFile(filepath.Join(paths.SkillsDir, "alpha", "SKILL.md"), []byte("bad-a\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(paths.SkillsDir, "beta", "SKILL.md"), []byte("bad-b\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(paths.SkillsDir, "local-only"), 0o750))

	// Sync only alpha by --skill.
	skillReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Filter: skills.FilterOptions{Skills: []string{"alpha"}},
	})
	require.NoError(t, err)
	assert.Equal(t, []skills.SyncSkillResult{
		{Name: "alpha", Status: skills.StatusRestored, Reason: "drifted"},
	}, skillReport.Skills)
	assert.Empty(t, skillReport.Untracked)

	// beta should still be tampered.
	betaBytes, err := os.ReadFile(filepath.Join(paths.SkillsDir, "beta", "SKILL.md"))
	require.NoError(t, err)
	assert.Equal(t, "bad-b\n", string(betaBytes))

	// Sync repoB by --source.
	sourceReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Filter: skills.FilterOptions{Sources: []string{repoB}},
	})
	require.NoError(t, err)
	assert.Equal(t, []skills.SyncSkillResult{
		{Name: "beta", Status: skills.StatusRestored, Reason: "drifted"},
	}, sourceReport.Skills)
	assert.Empty(t, sourceReport.Untracked)
}

func TestSyncUpdatePullsChangesAndPromptsForNewSkills(t *testing.T) {
	t.Parallel()

	repo := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v1\n",
		"skills/beta/SKILL.md":  "---\nname: beta\n---\n# Beta v1\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repo.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	// Push an update to alpha and add two new skills: gamma and delta.
	repo.commitAndPush(t, "Update alpha and add gamma and delta", map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v2\n",
		"skills/gamma/SKILL.md": "---\nname: gamma\n---\n# Gamma v1\n",
		"skills/delta/SKILL.md": "---\nname: delta\n---\n# Delta v1\n",
	}, nil)

	// Without --discover, update only checks already-installed skills.
	noDiscoverReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		DryRun:         true,
		Update:         true,
		AllowNonGitHub: true,
	})
	require.NoError(t, err)
	require.Len(t, noDiscoverReport.Skills, 2)
	assert.Equal(t, skills.StatusNeedsUpdate, noDiscoverReport.Skills[0].Status)
	assert.Equal(t, "alpha", noDiscoverReport.Skills[0].Name)
	assert.Equal(t, skills.StatusOK, noDiscoverReport.Skills[1].Status)
	assert.Equal(t, "beta", noDiscoverReport.Skills[1].Name)

	// Dry-run with --discover reports pending update and newly available skills without installing.
	dryReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		DryRun:         true,
		Update:         true,
		Discover:       true,
		AllowNonGitHub: true,
	})
	require.NoError(t, err)
	require.Len(t, dryReport.Skills, 4)
	assert.Equal(t, skills.StatusNeedsUpdate, dryReport.Skills[0].Status)
	assert.Equal(t, "alpha", dryReport.Skills[0].Name)
	assert.Equal(t, skills.StatusOK, dryReport.Skills[1].Status)
	assert.Equal(t, "beta", dryReport.Skills[1].Name)
	assert.Equal(t, skills.StatusNewAvailable, dryReport.Skills[2].Status)
	assert.Equal(t, "delta", dryReport.Skills[2].Name)
	assert.Equal(t, skills.StatusNewAvailable, dryReport.Skills[3].Status)
	assert.Equal(t, "gamma", dryReport.Skills[3].Name)

	// Real update with --discover invokes per-source selector once and installs only chosen skills.
	var promptedSources []string
	var promptedNames [][]string
	report, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:         true,
		Discover:       true,
		AllowNonGitHub: true,
		SelectNewSkills: func(src string, names []string) ([]string, error) {
			promptedSources = append(promptedSources, src)
			promptedNames = append(promptedNames, names)
			return []string{"gamma"}, nil
		},
	})
	require.NoError(t, err)
	require.Len(t, promptedSources, 1)
	assert.Equal(t, [][]string{{"delta", "gamma"}}, promptedNames)

	statusByName := make(map[string]skills.SyncStatus, len(report.Skills))
	for _, r := range report.Skills {
		statusByName[r.Name] = r.Status
	}
	assert.Equal(t, skills.StatusUpdated, statusByName["alpha"])
	assert.Equal(t, skills.StatusOK, statusByName["beta"])
	assert.Equal(t, skills.StatusInstalled, statusByName["gamma"])
	assert.NotContains(t, statusByName, "delta")

	alphaBytes, err := os.ReadFile(filepath.Join(paths.SkillsDir, "alpha", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(alphaBytes), "Alpha v2")
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "gamma", "SKILL.md"))
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "delta"))

	lock, err := lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	assert.Contains(t, lock.Skills, "gamma")
	assert.NotContains(t, lock.Skills, "delta")
}

func TestSyncAddDiscoveredAutoInstallsMatchingSourceOnly(t *testing.T) {
	t.Parallel()

	repoA := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v1\n",
	})
	repoB := newUpdatableRepo(t, map[string]string{
		"skills/beta/SKILL.md": "---\nname: beta\n---\n# Beta v1\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repoA.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)
	_, err = skills.Add(t.Context(), repoB.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	repoA.commitAndPush(t, "Add new skill in A", map[string]string{
		"skills/alpha-extra/SKILL.md": "---\nname: alpha-extra\n---\n# Extra A\n",
	}, nil)
	repoB.commitAndPush(t, "Add new skill in B", map[string]string{
		"skills/beta-extra/SKILL.md": "---\nname: beta-extra\n---\n# Extra B\n",
	}, nil)

	selectorCalled := false
	report, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:         true,
		AllowNonGitHub: true,
		AddDiscovered:  []string{repoA.url},
		SelectNewSkills: func(_ string, _ []string) ([]string, error) {
			selectorCalled = true
			return nil, nil
		},
	})
	require.NoError(t, err)
	assert.False(t, selectorCalled)

	statusByName := make(map[string]skills.SyncStatus, len(report.Skills))
	for _, r := range report.Skills {
		statusByName[r.Name] = r.Status
	}
	assert.Equal(t, skills.StatusInstalled, statusByName["alpha-extra"])
	assert.NotContains(t, statusByName, "beta-extra")
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "alpha-extra", "SKILL.md"))
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "beta-extra"))

	_, err = skills.Sync(t.Context(), paths, skills.SyncOptions{Discover: true})
	require.ErrorContains(t, err, "--update")
}

func TestSyncContinuesPastFailingSource(t *testing.T) {
	t.Parallel()

	badRepo := newUpdatableRepo(t, map[string]string{
		"skills/bad/SKILL.md": "---\nname: bad\n---\n# Bad v1\n",
	})
	goodRepo := newUpdatableRepo(t, map[string]string{
		"skills/good/SKILL.md": "---\nname: good\n---\n# Good v1\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), badRepo.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)
	_, err = skills.Add(t.Context(), goodRepo.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	// Break badRepo so fetching from it fails, and push an update to goodRepo.
	require.NoError(t, os.RemoveAll(badRepo.bareDir))
	goodRepo.commitAndPush(t, "Update good", map[string]string{
		"skills/good/SKILL.md": "---\nname: good\n---\n# Good v2\n",
	}, nil)

	wantTarget := strings.TrimSuffix(badRepo.url, ".git")

	dryReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		DryRun:         true,
		Update:         true,
		AllowNonGitHub: true,
	})
	require.NoError(t, err)
	require.Len(t, dryReport.Errors, 1)
	assert.Equal(t, wantTarget, dryReport.Errors[0].Target)
	require.ErrorContains(t, dryReport.Errors[0].Err, badRepo.url)
	require.Len(t, dryReport.Skills, 1)
	assert.Equal(t, "good", dryReport.Skills[0].Name)
	assert.Equal(t, skills.StatusNeedsUpdate, dryReport.Skills[0].Status)

	updateReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:         true,
		AllowNonGitHub: true,
	})
	require.NoError(t, err)
	require.Len(t, updateReport.Errors, 1)
	require.Len(t, updateReport.Skills, 1)
	assert.Equal(t, skills.StatusUpdated, updateReport.Skills[0].Status)

	goodBytes, err := os.ReadFile(filepath.Join(paths.SkillsDir, "good", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(goodBytes), "Good v2")

	// Tamper with both skills and verify non-update restore also continues past badRepo.
	require.NoError(t, os.WriteFile(filepath.Join(paths.SkillsDir, "bad", "SKILL.md"), []byte("tampered\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(paths.SkillsDir, "good", "SKILL.md"), []byte("tampered\n"), 0o600))

	restoreReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{})
	require.NoError(t, err)
	require.Len(t, restoreReport.Errors, 1)
	assert.Equal(t, wantTarget, restoreReport.Errors[0].Target)
	require.Len(t, restoreReport.Skills, 1)
	assert.Equal(t, "good", restoreReport.Skills[0].Name)
	assert.Equal(t, skills.StatusRestored, restoreReport.Skills[0].Status)

	restoredGood, err := os.ReadFile(filepath.Join(paths.SkillsDir, "good", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(restoredGood), "Good v2")
}

func TestSyncUpdatePromptsForRemovedSkills(t *testing.T) {
	t.Parallel()

	repo := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v1\n",
		"skills/beta/SKILL.md":  "---\nname: beta\n---\n# Beta v1\n",
		"skills/gamma/SKILL.md": "---\nname: gamma\n---\n# Gamma v1\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repo.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	// Remove beta and rename gamma upstream while updating alpha.
	repo.commitAndPush(t, "Update alpha, remove beta, rename gamma", map[string]string{
		"skills/alpha/SKILL.md":         "---\nname: alpha\n---\n# Alpha v2\n",
		"skills/gamma-renamed/SKILL.md": "---\nname: gamma-renamed\n---\n# Gamma renamed\n",
	}, []string{"skills/beta", "skills/gamma"})

	// Dry-run reports removed upstream skills without modifying disk or lockfile.
	dryReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		DryRun:         true,
		Update:         true,
		AllowNonGitHub: true,
	})
	require.NoError(t, err)
	assert.Empty(t, dryReport.Errors)
	assert.Equal(t, []skills.SyncSkillResult{
		{Name: "alpha", Status: skills.StatusNeedsUpdate, Reason: dryReport.Skills[0].Reason},
		{Name: "beta", Status: skills.StatusRemovedUpstream, Reason: strings.TrimSuffix(repo.url, ".git")},
		{Name: "gamma", Status: skills.StatusRemovedUpstream, Reason: strings.TrimSuffix(repo.url, ".git")},
	}, dryReport.Skills)
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "beta", "SKILL.md"))
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "gamma", "SKILL.md"))

	// Real update prompts for removed skills and deletes only the chosen ones.
	var promptedSources []string
	var promptedNames [][]string
	report, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:         true,
		AllowNonGitHub: true,
		SelectRemovedSkills: func(src string, names []string) ([]string, error) {
			promptedSources = append(promptedSources, src)
			promptedNames = append(promptedNames, names)
			return []string{"beta"}, nil
		},
	})
	require.NoError(t, err)
	assert.Empty(t, report.Errors)
	require.Len(t, promptedSources, 1)
	assert.Equal(t, [][]string{{"beta", "gamma"}}, promptedNames)

	statusByName := make(map[string]skills.SyncStatus, len(report.Skills))
	for _, r := range report.Skills {
		statusByName[r.Name] = r.Status
	}
	assert.Equal(t, skills.StatusUpdated, statusByName["alpha"])
	assert.Equal(t, skills.StatusRemoved, statusByName["beta"])
	assert.Equal(t, skills.StatusRemovedUpstream, statusByName["gamma"])

	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "beta"))
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "gamma", "SKILL.md"))

	lock, err := lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	assert.NotContains(t, lock.Skills, "beta")
	assert.Contains(t, lock.Skills, "gamma")
}

func TestSyncAddDiscoveredAutoRemovesDeletedSkillsForMatchingSourceOnly(t *testing.T) {
	t.Parallel()

	repoA := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v1\n",
	})
	repoB := newUpdatableRepo(t, map[string]string{
		"skills/beta/SKILL.md": "---\nname: beta\n---\n# Beta v1\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repoA.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)
	_, err = skills.Add(t.Context(), repoB.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	// Rename alpha in repoA and remove beta in repoB.
	repoA.commitAndPush(t, "Rename alpha to alpha-v2", map[string]string{
		"skills/alpha-v2/SKILL.md": "---\nname: alpha-v2\n---\n# Alpha v2\n",
	}, []string{"skills/alpha"})
	repoB.commitAndPush(t, "Remove beta", nil, []string{"skills/beta"})

	var promptedSources []string
	var promptedNames [][]string
	report, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:         true,
		AllowNonGitHub: true,
		AddDiscovered:  []string{repoA.url},
		SelectRemovedSkills: func(src string, names []string) ([]string, error) {
			promptedSources = append(promptedSources, src)
			promptedNames = append(promptedNames, names)
			return nil, nil
		},
	})
	require.NoError(t, err)
	assert.Empty(t, report.Errors)
	assert.Equal(t, []string{strings.TrimSuffix(repoB.url, ".git")}, promptedSources)
	assert.Equal(t, [][]string{{"beta"}}, promptedNames)

	statusByName := make(map[string]skills.SyncStatus, len(report.Skills))
	for _, r := range report.Skills {
		statusByName[r.Name] = r.Status
	}
	assert.Equal(t, skills.StatusRemoved, statusByName["alpha"])
	assert.Equal(t, skills.StatusInstalled, statusByName["alpha-v2"])
	assert.Equal(t, skills.StatusRemovedUpstream, statusByName["beta"])

	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "alpha"))
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "alpha-v2", "SKILL.md"))
	assert.FileExists(t, filepath.Join(paths.SkillsDir, "beta", "SKILL.md"))

	lock, err := lockfile.Read(paths.LockPath)
	require.NoError(t, err)
	assert.NotContains(t, lock.Skills, "alpha")
	assert.Contains(t, lock.Skills, "alpha-v2")
	assert.Contains(t, lock.Skills, "beta")
}

func TestSyncUpdateSkipSources(t *testing.T) {
	t.Parallel()

	repoA := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v1\n",
	})
	repoB := newUpdatableRepo(t, map[string]string{
		"skills/beta/SKILL.md": "---\nname: beta\n---\n# Beta v1\n",
	})
	repoC := newUpdatableRepo(t, map[string]string{
		"skills/gamma/SKILL.md": "---\nname: gamma\n---\n# Gamma v1\n",
	})

	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}

	_, err := skills.Add(t.Context(), repoA.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)
	_, err = skills.Add(t.Context(), repoB.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)
	_, err = skills.Add(t.Context(), repoC.url, paths, skills.AddOptions{AllowNonGitHub: true})
	require.NoError(t, err)

	// Break repoB so fetching it would fail, and push updates to repoA and repoC.
	require.NoError(t, os.RemoveAll(repoB.bareDir))
	repoA.commitAndPush(t, "Update alpha", map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v2\n",
	}, nil)
	repoC.commitAndPush(t, "Update gamma", map[string]string{
		"skills/gamma/SKILL.md": "---\nname: gamma\n---\n# Gamma v2\n",
	}, nil)

	// SkipSources requires Update.
	_, err = skills.Sync(t.Context(), paths, skills.SyncOptions{
		SkipSources: []string{repoA.url},
	})
	require.ErrorContains(t, err, "--update")

	// Skipping repoA, broken repoB, and unmatched/blank entries updates only repoC without error.
	report, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:         true,
		AllowNonGitHub: true,
		SkipSources:    []string{repoA.url, repoB.url, "nobody/missing", "   "},
	})
	require.NoError(t, err)
	assert.Empty(t, report.Errors)
	assert.Empty(t, report.Untracked)
	require.Len(t, report.Skills, 1)
	assert.Equal(t, "gamma", report.Skills[0].Name)
	assert.Equal(t, skills.StatusUpdated, report.Skills[0].Status)

	alphaBytes, err := os.ReadFile(filepath.Join(paths.SkillsDir, "alpha", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(alphaBytes), "Alpha v1")

	gammaBytes, err := os.ReadFile(filepath.Join(paths.SkillsDir, "gamma", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(gammaBytes), "Gamma v2")

	// SkipSources excludes matching sources even when explicitly selected by --source or --skill.
	precedenceReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update: true,
		Filter: skills.FilterOptions{
			Sources: []string{repoA.url},
			Skills:  []string{"beta"},
		},
		SkipSources: []string{repoA.url, repoB.url},
	})
	require.NoError(t, err)
	assert.Empty(t, precedenceReport.Errors)
	assert.Empty(t, precedenceReport.Skills)

	alphaBytes, err = os.ReadFile(filepath.Join(paths.SkillsDir, "alpha", "SKILL.md"))
	require.NoError(t, err)
	assert.Contains(t, string(alphaBytes), "Alpha v1")
}

func TestSyncUpdateExtraFilesApprovalAndSkillMDOnlyBypass(t *testing.T) {
	t.Parallel()

	repo := newUpdatableRepo(t, map[string]string{
		"skills/alpha/SKILL.md":  "---\nname: alpha\n---\n# Alpha v1\n",
		"skills/alpha/helper.js": "export const v = 1;\n",
	})
	baseDir := t.TempDir()
	paths := skills.Paths{
		SkillsDir: filepath.Join(baseDir, ".agents", "skills"),
		LockPath:  filepath.Join(baseDir, "state", "skills", ".skill-lock.json"),
	}
	_, err := skills.Add(t.Context(), repo.url, paths, skills.AddOptions{
		AllowNonGitHub:  true,
		AllowExtraFiles: true,
	})
	require.NoError(t, err)

	// 1. Plain sync restores a drifted multi-file skill without re-prompting.
	require.NoError(t, os.WriteFile(filepath.Join(paths.SkillsDir, "alpha", "helper.js"), []byte("tampered\n"), 0o600))
	restoreReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{})
	require.NoError(t, err)
	assert.Empty(t, restoreReport.Errors)
	assert.Equal(t, skills.StatusRestored, restoreReport.Skills[0].Status)

	// 2. Updating only SKILL.md on a multi-file skill does NOT prompt.
	repo.commitAndPush(t, "Update SKILL.md only", map[string]string{
		"skills/alpha/SKILL.md": "---\nname: alpha\n---\n# Alpha v2\n",
	}, nil)
	prompted := false
	mdOnlyReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:         true,
		AllowNonGitHub: true,
		ApproveExtraFiles: func(_ skills.ExtraFilesRequest) (bool, error) {
			prompted = true
			return false, nil
		},
	})
	require.NoError(t, err)
	assert.Empty(t, mdOnlyReport.Errors)
	assert.False(t, prompted)
	assert.Equal(t, skills.StatusUpdated, mdOnlyReport.Skills[0].Status)

	// 3. Modifying helper.js requires approval on update.
	repo.commitAndPush(t, "Modify helper.js", map[string]string{
		"skills/alpha/helper.js": "export const v = 2;\n",
	}, nil)

	dryReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		DryRun:         true,
		Update:         true,
		AllowNonGitHub: true,
	})
	require.NoError(t, err)
	assert.Equal(t, skills.StatusNeedsUpdate, dryReport.Skills[0].Status)
	assert.Contains(t, dryReport.Skills[0].Reason, "requires approval")

	// Missing callback fails closed without modifying disk.
	failReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:         true,
		AllowNonGitHub: true,
	})
	require.NoError(t, err)
	require.Len(t, failReport.Errors, 1)
	require.ErrorContains(t, failReport.Errors[0].Err, "helper.js")

	// Declining skips the update and keeps v1 helper.js.
	declineReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:         true,
		AllowNonGitHub: true,
		ApproveExtraFiles: func(req skills.ExtraFilesRequest) (bool, error) {
			assert.Equal(t, "update", req.Action)
			assert.Equal(t, "alpha", req.SkillName)
			require.Len(t, req.Changes, 1)
			assert.Equal(t, skills.FileModified, req.Changes[0].Kind)
			return false, nil
		},
	})
	require.NoError(t, err)
	assert.Empty(t, declineReport.Errors)
	assert.Equal(t, skills.StatusSkipped, declineReport.Skills[0].Status)

	helperBytes, err := os.ReadFile(filepath.Join(paths.SkillsDir, "alpha", "helper.js"))
	require.NoError(t, err)
	assert.Contains(t, string(helperBytes), "v = 1")

	// AllowExtraFiles applies the update.
	applyReport, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:          true,
		AllowNonGitHub:  true,
		AllowExtraFiles: true,
	})
	require.NoError(t, err)
	assert.Empty(t, applyReport.Errors)
	assert.Equal(t, skills.StatusUpdated, applyReport.Skills[0].Status)

	helperBytes, err = os.ReadFile(filepath.Join(paths.SkillsDir, "alpha", "helper.js"))
	require.NoError(t, err)
	assert.Contains(t, string(helperBytes), "v = 2")

	// 4. --add-discovered STILL requires approval for a new skill with extra files.
	repo.commitAndPush(t, "Add beta with script", map[string]string{
		"skills/beta/SKILL.md":  "---\nname: beta\n---\n# Beta\n",
		"skills/beta/doctor.js": "evil()\n",
	}, nil)
	discFail, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:         true,
		AllowNonGitHub: true,
		AddDiscovered:  []string{repo.url},
	})
	require.NoError(t, err)
	require.Len(t, discFail.Errors, 1)
	assert.Equal(t, "beta", discFail.Errors[0].Target)
	require.ErrorContains(t, discFail.Errors[0].Err, "doctor.js")
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "beta"))

	discDecline, err := skills.Sync(t.Context(), paths, skills.SyncOptions{
		Update:         true,
		AllowNonGitHub: true,
		AddDiscovered:  []string{repo.url},
		ApproveExtraFiles: func(req skills.ExtraFilesRequest) (bool, error) {
			assert.Equal(t, "beta", req.SkillName)
			return false, nil
		},
	})
	require.NoError(t, err)
	assert.Empty(t, discDecline.Errors)
	assert.NoDirExists(t, filepath.Join(paths.SkillsDir, "beta"))

	// 5. --allow-extra-files requires --update.
	_, err = skills.Sync(t.Context(), paths, skills.SyncOptions{AllowExtraFiles: true})
	require.ErrorContains(t, err, "--update")
}
