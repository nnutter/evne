package skills

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nnutter/evne/internal/gitfetch"
)

// FileChangeKind identifies how a non-SKILL.md file changed.
type FileChangeKind string

const (
	// FileAdded indicates a non-SKILL.md file is being added.
	FileAdded FileChangeKind = "added"
	// FileModified indicates an existing non-SKILL.md file changed content, mode, or symlink target.
	FileModified FileChangeKind = "modified"
	// FileRemoved indicates an existing non-SKILL.md file is being removed.
	FileRemoved FileChangeKind = "removed"

	primarySkillFileName = "SKILL.md"
)

// ExtraFileChange describes a single non-SKILL.md file requiring approval.
type ExtraFileChange struct {
	RelPath       string
	Kind          FileChangeKind
	Size          int64
	Executable    bool
	IsSymlink     bool
	SymlinkTarget string
}

// ExtraFilesRequest describes non-SKILL.md file changes requiring explicit approval.
type ExtraFilesRequest struct {
	SkillName string
	Source    string
	Action    string
	Changes   []ExtraFileChange
}

// ExtraFiles returns all files other than a regular SKILL.md as FileAdded
// changes, sorted by RelPath.
func ExtraFiles(files []gitfetch.SkillFile) []ExtraFileChange {
	var changes []ExtraFileChange
	for _, f := range files {
		if isPrimarySkillFile(f.RelPath, f.IsSymlink) {
			continue
		}
		changes = append(changes, fileChange(f, FileAdded))
	}
	sortExtraFileChanges(changes)
	return changes
}

// DiffExtraFiles compares existing and next skill files, returning sorted
// changes for any non-primary file that was added, removed, or modified
// (content, executable bit, symlink kind, or symlink target).
func DiffExtraFiles(existing, next []gitfetch.SkillFile) []ExtraFileChange {
	oldMap := nonPrimaryFileMap(existing)
	newMap := nonPrimaryFileMap(next)

	var changes []ExtraFileChange
	for rel, newFile := range newMap {
		oldFile, ok := oldMap[rel]
		if !ok {
			changes = append(changes, fileChange(newFile, FileAdded))
			continue
		}
		if skillFileDiffers(oldFile, newFile) {
			changes = append(changes, fileChange(newFile, FileModified))
		}
	}
	for rel, oldFile := range oldMap {
		if _, ok := newMap[rel]; !ok {
			changes = append(changes, fileChange(oldFile, FileRemoved))
		}
	}
	sortExtraFileChanges(changes)
	return changes
}

func isPrimarySkillFile(relPath string, isSymlink bool) bool {
	if relPath != primarySkillFileName {
		return false
	}
	return !isSymlink
}

func nonPrimaryFileMap(files []gitfetch.SkillFile) map[string]gitfetch.SkillFile {
	out := make(map[string]gitfetch.SkillFile, len(files))
	for _, f := range files {
		if isPrimarySkillFile(f.RelPath, f.IsSymlink) {
			continue
		}
		out[f.RelPath] = f
	}
	return out
}

func skillFileDiffers(oldFile, newFile gitfetch.SkillFile) bool {
	if oldFile.IsSymlink != newFile.IsSymlink {
		return true
	}
	if !oldFile.IsSymlink {
		if isExecutableMode(oldFile.Mode) != isExecutableMode(newFile.Mode) {
			return true
		}
	}
	return !bytes.Equal(oldFile.Content, newFile.Content)
}

func isExecutableMode(mode os.FileMode) bool {
	return mode&0o111 != 0
}

func fileChange(f gitfetch.SkillFile, kind FileChangeKind) ExtraFileChange {
	ch := ExtraFileChange{
		RelPath:   f.RelPath,
		Kind:      kind,
		Size:      int64(len(f.Content)),
		IsSymlink: f.IsSymlink,
	}
	if f.IsSymlink {
		ch.SymlinkTarget = string(f.Content)
	} else {
		ch.Executable = isExecutableMode(f.Mode)
	}
	return ch
}

func sortExtraFileChanges(changes []ExtraFileChange) {
	slices.SortFunc(changes, func(a, b ExtraFileChange) int {
		return cmp.Compare(a.RelPath, b.RelPath)
	})
}

func formatExtraFileList(changes []ExtraFileChange) string {
	const maxListed = 5
	limit := min(len(changes), maxListed)
	names := make([]string, 0, limit)
	for i := range limit {
		names = append(names, changes[i].RelPath)
	}
	joined := strings.Join(names, ", ")
	if len(changes) > maxListed {
		return fmt.Sprintf("%s, and %d more", joined, len(changes)-maxListed)
	}
	return joined
}

func readDiskSkillFiles(rootDir string) ([]gitfetch.SkillFile, error) {
	info, err := os.Stat(rootDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("stat skill directory %q: %w", rootDir, err)
	}
	if !info.IsDir() {
		return nil, nil
	}

	var files []gitfetch.SkillFile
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
		f, err := readDiskSkillFile(rootDir, path, d)
		if err != nil {
			return err
		}
		files = append(files, f)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("walk skill directory %q: %w", rootDir, err)
	}
	return files, nil
}

func readDiskSkillFile(rootDir, fullPath string, d fs.DirEntry) (gitfetch.SkillFile, error) {
	rel, err := filepath.Rel(rootDir, fullPath)
	if err != nil {
		return gitfetch.SkillFile{}, err
	}
	relSlash := filepath.ToSlash(rel)
	if d.Type()&os.ModeSymlink != 0 {
		target, err := os.Readlink(fullPath)
		if err != nil {
			return gitfetch.SkillFile{}, fmt.Errorf("read symlink %q: %w", fullPath, err)
		}
		return gitfetch.SkillFile{
			RelPath:   relSlash,
			Content:   []byte(target),
			IsSymlink: true,
		}, nil
	}
	info, err := d.Info()
	if err != nil {
		return gitfetch.SkillFile{}, fmt.Errorf("stat file %q: %w", fullPath, err)
	}
	data, err := os.ReadFile(fullPath) //nolint:gosec // Path is walked inside the target skill directory.
	if err != nil {
		return gitfetch.SkillFile{}, fmt.Errorf("read file %q: %w", fullPath, err)
	}
	return gitfetch.SkillFile{
		RelPath: relSlash,
		Mode:    info.Mode().Perm(),
		Content: data,
	}, nil
}
