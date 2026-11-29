// Package lockfile reads and writes the v3 .skill-lock.json file shared with
// the skills CLI.
package lockfile

import (
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	// CurrentVersion is the schema version expected for .skill-lock.json.
	CurrentVersion = 3

	fileName      = ".skill-lock.json"
	isoMillisTime = "2006-01-02T15:04:05.000Z"
)

// File represents the top-level .skill-lock.json structure.
type File struct {
	Version            int                       `json:"version"`
	Skills             map[string]Entry          `json:"skills"`
	Dismissed          jsontext.Value            `json:"dismissed,omitzero"`
	LastSelectedAgents []string                  `json:"lastSelectedAgents,omitzero"`
	Unknown            map[string]jsontext.Value `json:",embed"`
}

// Entry represents a single installed skill record in .skill-lock.json.
type Entry struct {
	Source          string                    `json:"source"`
	SourceType      string                    `json:"sourceType"`
	SourceURL       string                    `json:"sourceUrl"`
	Ref             string                    `json:"ref,omitzero"`
	Commit          string                    `json:"commit,omitzero"`
	SkillPath       string                    `json:"skillPath,omitzero"`
	SkillName       string                    `json:"skillName,omitzero"`
	SkillFolderHash string                    `json:"skillFolderHash"`
	InstalledAt     string                    `json:"installedAt"`
	UpdatedAt       string                    `json:"updatedAt"`
	PluginName      string                    `json:"pluginName,omitzero"`
	SourceBaseURL   string                    `json:"sourceBaseUrl,omitzero"`
	WellKnownDigest string                    `json:"wellKnownDigest,omitzero"`
	InstallMode     string                    `json:"installMode,omitzero"`
	Unknown         map[string]jsontext.Value `json:",embed"`
}

// DefaultPath returns the lock file path under $XDG_STATE_HOME/skills/.skill-lock.json,
// falling back to ~/.local/state/skills/.skill-lock.json when XDG_STATE_HOME is unset.
func DefaultPath() (string, error) {
	if xdg := os.Getenv("XDG_STATE_HOME"); xdg != "" {
		return ResolvePath(xdg, ""), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return ResolvePath("", home), nil
}

// ResolvePath computes the lock file path from explicit XDG_STATE_HOME and home
// directory values.
func ResolvePath(xdgStateHome, homeDir string) string {
	if xdgStateHome != "" {
		return filepath.Join(xdgStateHome, "skills", fileName)
	}
	return filepath.Join(homeDir, ".local", "state", "skills", fileName)
}

// NewEmpty returns an initialized empty v3 lock file.
func NewEmpty() File {
	return File{
		Version: CurrentVersion,
		Skills:  make(map[string]Entry),
	}
}

// Read loads and parses the lock file at path. If the file does not exist or has
// a schema version older than CurrentVersion, an empty v3 lock file is returned.
func Read(path string) (File, error) {
	data, err := os.ReadFile(path) //nolint:gosec // Lock file path is configured by user environment or caller.
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return NewEmpty(), nil
		}
		return File{}, fmt.Errorf("read lock file %q: %w", path, err)
	}

	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return File{}, fmt.Errorf("parse lock file %q: %w", path, err)
	}
	if f.Version < CurrentVersion {
		return NewEmpty(), nil
	}
	if f.Skills == nil {
		f.Skills = make(map[string]Entry)
	}
	return f, nil
}

// Write atomically writes f to path, creating parent directories as needed.
func Write(path string, f File) error {
	if f.Version == 0 {
		f.Version = CurrentVersion
	}
	if f.Skills == nil {
		f.Skills = make(map[string]Entry)
	}

	data, err := json.Marshal(&f, json.Deterministic(true), jsontext.WithIndent("  "))
	if err != nil {
		return fmt.Errorf("marshal lock file: %w", err)
	}
	data = append(data, '\n')

	target := resolveSymlinkTarget(path)
	if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
		return fmt.Errorf("create lock file directory %q: %w", filepath.Dir(target), err)
	}
	return writeAtomic(target, data)
}

func writeAtomic(target string, data []byte) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".skill-lock-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary lock file in %q: %w", dir, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if err := writeAndClose(tmp, data); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("replace lock file %q: %w", target, err)
	}
	cleanup = false
	return nil
}

func writeAndClose(f *os.File, data []byte) error {
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write temporary lock file: %w", err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("sync temporary lock file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close temporary lock file: %w", err)
	}
	return nil
}

// Upsert inserts or updates a skill entry in f, preserving its original
// InstalledAt timestamp when the skill already exists.
func Upsert(f *File, name string, entry Entry, now time.Time) {
	if f.Skills == nil {
		f.Skills = make(map[string]Entry)
	}
	ts := now.UTC().Format(isoMillisTime)
	entry.InstalledAt = ts
	if existing, ok := f.Skills[name]; ok {
		if existing.InstalledAt != "" {
			entry.InstalledAt = existing.InstalledAt
		}
	}
	entry.UpdatedAt = ts
	f.Skills[name] = entry
}

func resolveSymlinkTarget(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path
	}
	return resolved
}
