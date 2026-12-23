package skills

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/nnutter/evne/internal/gitfetch"
	"github.com/nnutter/evne/internal/lockfile"
	"github.com/nnutter/evne/internal/treehash"
	"github.com/nnutter/evne/internal/udiff"
)

// DiffOptions configures Diff behavior.
type DiffOptions struct {
	WithUpdate      bool
	MinAge          time.Duration
	MinAgeForSource func(source string) time.Duration
	Resolver        GitHubResolver
}

// Diff returns a unified diff between the expected contents of skill name and
// its current files on disk in paths.SkillsDir. When opts.WithUpdate is false,
// it compares against the locked commit; when true, it compares against the
// source's latest version.
func Diff(ctx context.Context, name string, paths Paths, opts DiffOptions) (string, error) {
	if err := validateSkillName(name); err != nil {
		return "", err
	}

	lock, err := lockfile.Read(paths.LockPath)
	if err != nil {
		return "", err
	}
	entry, ok := lock.Skills[name]
	if !ok {
		return "", fmt.Errorf("skill %q not found in lock file", name)
	}

	sk, unchanged, err := fetchDiffTarget(ctx, name, entry, paths.SkillsDir, opts)
	if err != nil {
		return "", err
	}
	if unchanged {
		return "", nil
	}

	actualFiles, err := readDiskFiles(filepath.Join(paths.SkillsDir, name))
	if err != nil {
		return "", err
	}

	return udiff.Render(skillFilesMap(sk.Files), actualFiles), nil
}

func fetchDiffTarget(
	ctx context.Context,
	name string,
	entry lockfile.Entry,
	skillsDir string,
	opts DiffOptions,
) (gitfetch.Skill, bool, error) {
	commit := entry.Commit
	if opts.WithUpdate {
		minAge := effectiveMinAge(entry.Source, opts.MinAge, opts.MinAgeForSource)
		res, err := resolveGitHubDelay(ctx, opts.Resolver, entry.SourceType, entry.Source, entry.Ref, minAge)
		if err != nil {
			return gitfetch.Skill{}, false, err
		}
		commit = res.Commit
	} else {
		reason, err := checkSkillOnDisk(skillsDir, name, entry)
		if err != nil {
			return gitfetch.Skill{}, false, err
		}
		if reason == "" {
			return gitfetch.Skill{}, true, nil
		}
	}

	sk, err := fetchSkillFromEntry(ctx, name, entry, commit)
	if err != nil {
		return gitfetch.Skill{}, false, err
	}

	if opts.WithUpdate {
		matches, err := diskMatchesFolderHash(filepath.Join(skillsDir, name), sk.FolderHash)
		if err != nil {
			return gitfetch.Skill{}, false, err
		}
		if matches {
			return gitfetch.Skill{}, true, nil
		}
	}
	return sk, false, nil
}

func diskMatchesFolderHash(dir, wantHash string) (bool, error) {
	if wantHash == "" {
		return false, nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("stat skill directory %q: %w", dir, err)
	}
	if !info.IsDir() {
		return false, nil
	}
	diskHash, err := treehash.HashDir(dir)
	if err != nil {
		return false, fmt.Errorf("hash skill directory %q: %w", dir, err)
	}
	return diskHash == wantHash, nil
}

func fetchSkillFromEntry(
	ctx context.Context,
	name string,
	entry lockfile.Entry,
	commit string,
) (gitfetch.Skill, error) {
	var skillPaths []string
	if entry.SkillPath != "" {
		skillPaths = []string{entry.SkillPath}
	}
	fetched, err := gitfetch.Fetch(ctx, gitfetch.FetchOptions{
		URL:        entry.SourceURL,
		Ref:        entry.Ref,
		Commit:     commit,
		SkillPaths: skillPaths,
	})
	if err != nil {
		return gitfetch.Skill{}, fmt.Errorf("fetch skill %q from %q: %w", name, entry.SourceURL, err)
	}

	sk, ok := matchFetchedSkill(name, entry, fetched)
	if !ok {
		return gitfetch.Skill{}, fmt.Errorf("skill %q not found in %q", name, entry.SourceURL)
	}
	return sk, nil
}

func skillFilesMap(files []gitfetch.SkillFile) map[string][]byte {
	out := make(map[string][]byte, len(files))
	for _, f := range files {
		out[f.RelPath] = f.Content
	}
	return out
}

func readDiskFiles(rootDir string) (map[string][]byte, error) {
	files := make(map[string][]byte)
	info, err := os.Stat(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return files, nil
		}
		return nil, fmt.Errorf("stat skill directory %q: %w", rootDir, err)
	}
	if !info.IsDir() {
		return files, nil
	}

	err = filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return err
		}
		content, err := readDiskEntry(path, d)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = content
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk skill directory %q: %w", rootDir, err)
	}
	return files, nil
}

func readDiskEntry(path string, d fs.DirEntry) ([]byte, error) {
	if d.Type()&os.ModeSymlink != 0 {
		target, err := os.Readlink(path)
		if err != nil {
			return nil, fmt.Errorf("read symlink %q: %w", path, err)
		}
		return []byte(target), nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // Path is walked inside the target skill directory.
	if err != nil {
		return nil, fmt.Errorf("read file %q: %w", path, err)
	}
	return data, nil
}
