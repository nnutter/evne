package skills

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/nnutter/evne/internal/lockfile"
)

// Remove deletes each named skill from paths.SkillsDir and removes its entry
// from paths.LockPath. It returns an error if a named skill is neither present
// in the lock file nor on disk.
func Remove(names []string, paths Paths) ([]string, error) {
	uniqueNames, err := dedupeAndValidateNames(names)
	if err != nil {
		return nil, err
	}

	lock, err := lockfile.Read(paths.LockPath)
	if err != nil {
		return nil, err
	}

	removed := make([]string, 0, len(uniqueNames))
	lockChanged := false

	for _, name := range uniqueNames {
		deletedFromLock, err := removeOne(name, paths.SkillsDir, &lock)
		if err != nil {
			return nil, err
		}
		if deletedFromLock {
			lockChanged = true
		}
		removed = append(removed, name)
	}

	if lockChanged {
		if err := lockfile.Write(paths.LockPath, lock); err != nil {
			return nil, err
		}
	}
	return removed, nil
}

func dedupeAndValidateNames(names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, errors.New("at least one skill name is required")
	}
	seen := make(map[string]struct{}, len(names))
	unique := make([]string, 0, len(names))
	for _, name := range names {
		if err := validateSkillName(name); err != nil {
			return nil, err
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		unique = append(unique, name)
	}
	return unique, nil
}

func removeOne(name, skillsDir string, lock *lockfile.File) (bool, error) {
	_, inLock := lock.Skills[name]
	dir := filepath.Join(skillsDir, name)
	onDisk, err := pathExists(dir)
	if err != nil {
		return false, err
	}
	if !inLock {
		if !onDisk {
			return false, fmt.Errorf("skill %q is not installed", name)
		}
	}

	if onDisk {
		if err := os.RemoveAll(dir); err != nil {
			return false, fmt.Errorf("remove skill directory %q: %w", dir, err)
		}
	}
	if inLock {
		delete(lock.Skills, name)
		return true, nil
	}
	return false, nil
}

func pathExists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, fmt.Errorf("stat %q: %w", path, err)
}
