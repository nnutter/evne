package skills

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/nnutter/evne/internal/lockfile"
)

// PruneOptions configures Prune behavior.
type PruneOptions struct {
	SelectSkills func(names []string) ([]string, error)
}

// PruneReport summarizes a Prune run.
type PruneReport struct {
	Untracked []string
	Pruned    []string
}

// Prune finds skills on disk in paths.SkillsDir that are not recorded in
// paths.LockPath, passes them to opts.SelectSkills for review, and deletes the
// selected untracked entries from disk without modifying the lock file.
func Prune(paths Paths, opts PruneOptions) (PruneReport, error) {
	lock, err := lockfile.Read(paths.LockPath)
	if err != nil {
		return PruneReport{}, err
	}

	untracked, err := findUntrackedDirs(paths.SkillsDir, lock.Skills)
	if err != nil {
		return PruneReport{}, err
	}
	if len(untracked) == 0 {
		return PruneReport{}, nil
	}
	if opts.SelectSkills == nil {
		return PruneReport{Untracked: untracked}, nil
	}

	selected, err := opts.SelectSkills(slices.Clone(untracked))
	if err != nil {
		return PruneReport{}, err
	}
	if len(selected) == 0 {
		return PruneReport{Untracked: untracked}, nil
	}

	var pruned []string
	for _, name := range untracked {
		if !slices.Contains(selected, name) {
			continue
		}
		dir := filepath.Join(paths.SkillsDir, name)
		if err := os.RemoveAll(dir); err != nil {
			return PruneReport{Untracked: untracked, Pruned: pruned}, fmt.Errorf("remove untracked skill %q: %w", name, err)
		}
		pruned = append(pruned, name)
	}
	return PruneReport{
		Untracked: untracked,
		Pruned:    pruned,
	}, nil
}
