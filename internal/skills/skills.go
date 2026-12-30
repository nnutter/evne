// Package skills implements high-level skill installation and reconciliation
// operations independent of CLI wiring.
package skills

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nnutter/evne/internal/gitfetch"
	"github.com/nnutter/evne/internal/lockfile"
	"github.com/nnutter/evne/internal/source"
)

// Paths configures where skills and the lock file are stored.
type Paths struct {
	SkillsDir string
	LockPath  string
}

// DefaultPaths returns ~/.agents/skills and the default lock file path.
func DefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve user home directory: %w", err)
	}
	lockPath, err := lockfile.DefaultPath()
	if err != nil {
		return Paths{}, err
	}
	return Paths{
		SkillsDir: filepath.Join(home, ".agents", "skills"),
		LockPath:  lockPath,
	}, nil
}

// InstalledSkill summarizes one skill installed by Add.
type InstalledSkill struct {
	Name       string
	InstallDir string
	SkillPath  string
	FolderHash string
	Commit     string
}

// AddOptions configures Add behavior.
type AddOptions struct {
	Skills                      []string
	MinAge                      time.Duration
	MinAgeForSource             func(source string) time.Duration
	AllowNonGitHub              bool
	AllowExtraFiles             bool
	ExtraFilesExcludedForSource func(source string) bool
	ApproveNonGitHub            func(req NonGitHubSourceRequest) (bool, error)
	ApproveExtraFiles           func(req ExtraFilesRequest) (bool, error)
	Resolver                    GitHubResolver
	Now                         func() time.Time
}

// Add fetches all skills from rawSource, installs them into paths.SkillsDir,
// and updates paths.LockPath.
func Add(ctx context.Context, rawSource string, paths Paths, opts AddOptions) ([]InstalledSkill, error) {
	spec, err := source.Parse(rawSource)
	if err != nil {
		return nil, err
	}

	now := clockOrDefault(opts.Now)
	fetched, err := fetchForAdd(ctx, rawSource, spec, opts, now)
	if err != nil {
		return nil, err
	}

	lock, err := lockfile.Read(paths.LockPath)
	if err != nil {
		return nil, err
	}

	allowExtraFiles := extraFilesAllowedForSource(spec.Source, opts.AllowExtraFiles, opts.ExtraFilesExcludedForSource)
	installed := make([]InstalledSkill, 0, len(fetched))
	for _, sk := range fetched {
		approved, err := checkExtraFilesApproval(sk.Name, spec.Source, "install", ExtraFiles(sk.Files), allowExtraFiles, opts.ApproveExtraFiles)
		if err != nil {
			return nil, err
		}
		if !approved {
			continue
		}
		installDir, err := installSkill(paths.SkillsDir, sk)
		if err != nil {
			return nil, fmt.Errorf("install skill %q: %w", sk.Name, err)
		}

		lockfile.Upsert(&lock, sk.Name, lockfile.Entry{
			Source:          spec.Source,
			SourceType:      spec.Type,
			SourceURL:       spec.URL,
			Ref:             spec.Ref,
			Commit:          sk.Commit,
			SkillPath:       sk.SkillPath,
			SkillFolderHash: sk.FolderHash,
		}, now)

		installed = append(installed, InstalledSkill{
			Name:       sk.Name,
			InstallDir: installDir,
			SkillPath:  sk.SkillPath,
			FolderHash: sk.FolderHash,
			Commit:     sk.Commit,
		})
	}

	if len(installed) == 0 {
		return nil, nil
	}
	if err := lockfile.Write(paths.LockPath, lock); err != nil {
		return nil, err
	}
	return installed, nil
}

func selectFetchedSkills(fetched []gitfetch.Skill, requested []string) ([]gitfetch.Skill, error) {
	if len(requested) == 0 {
		return fetched, nil
	}

	wanted := make(map[string]struct{}, len(requested))
	for _, rawName := range requested {
		name := strings.TrimSpace(rawName)
		if err := validateSkillName(name); err != nil {
			return nil, err
		}
		wanted[name] = struct{}{}
	}

	selected := make([]gitfetch.Skill, 0, len(wanted))
	for _, sk := range fetched {
		if _, ok := wanted[sk.Name]; !ok {
			continue
		}
		selected = append(selected, sk)
		delete(wanted, sk.Name)
	}
	if len(wanted) > 0 {
		available := make([]string, 0, len(fetched))
		for _, sk := range fetched {
			available = append(available, sk.Name)
		}
		return nil, fmt.Errorf(
			"skill(s) not found: %s (available: %s)",
			strings.Join(slices.Sorted(maps.Keys(wanted)), ", "),
			strings.Join(available, ", "),
		)
	}
	return selected, nil
}

func checkExtraFilesApproval(
	skillName, sourceLabel, action string,
	changes []ExtraFileChange,
	allow bool,
	approveFn func(req ExtraFilesRequest) (bool, error),
) (bool, error) {
	if len(changes) == 0 {
		return true, nil
	}
	if allow {
		return true, nil
	}
	if approveFn == nil {
		return false, fmt.Errorf(
			"skill %q contains non-SKILL.md changes (%s); pass --allow-extra-files to approve",
			skillName,
			formatExtraFileList(changes),
		)
	}
	return approveFn(ExtraFilesRequest{
		SkillName: skillName,
		Source:    sourceLabel,
		Action:    action,
		Changes:   changes,
	})
}

func fetchForAdd(ctx context.Context, rawSource string, spec source.Spec, opts AddOptions, now time.Time) ([]gitfetch.Skill, error) {
	approved, err := approveNonGitHubSource(spec.Type, opts.AllowNonGitHub, opts.ApproveNonGitHub, NonGitHubSourceRequest{
		Source: spec.Source,
		URL:    spec.URL,
		Action: "install",
	})
	if err != nil {
		return nil, err
	}
	if !approved {
		return nil, fmt.Errorf("installation of non-GitHub source %q not approved", spec.Source)
	}

	minAge := effectiveMinAge(spec.Source, opts.MinAge, opts.MinAgeForSource)
	res, err := resolveGitHubDelay(ctx, opts.Resolver, spec.Type, spec.Source, spec.Ref, minAge)
	if err != nil {
		return nil, err
	}

	fetched, err := gitfetch.Fetch(ctx, gitfetch.FetchOptions{
		URL:     spec.URL,
		Ref:     spec.Ref,
		Commit:  res.Commit,
		Subpath: spec.Subpath,
	})
	if err != nil {
		return nil, fmt.Errorf("fetch skills from %q: %w", rawSource, err)
	}
	if len(fetched) == 0 {
		if res.Delayed {
			return nil, fmt.Errorf(
				"no skills found in %q at commit %s (%s); pass --min-age 0 to override",
				rawSource,
				shortCommit(res.Commit),
				formatDelayedReason(res, minAge, now),
			)
		}
		return nil, fmt.Errorf("no skills found in %q", rawSource)
	}
	fetched, err = selectFetchedSkills(fetched, opts.Skills)
	if err != nil {
		return nil, fmt.Errorf("select skills from %q: %w", rawSource, err)
	}
	return fetched, nil
}

func installSkill(skillsDir string, sk gitfetch.Skill) (string, error) {
	if err := validateSkillName(sk.Name); err != nil {
		return "", err
	}
	if err := os.MkdirAll(skillsDir, 0o750); err != nil {
		return "", fmt.Errorf("create skills directory %q: %w", skillsDir, err)
	}

	stageDir, err := os.MkdirTemp(skillsDir, ".evne-stage-*")
	if err != nil {
		return "", fmt.Errorf("create staging directory: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()

	for _, f := range sk.Files {
		if err := writeSkillFile(stageDir, f); err != nil {
			return "", err
		}
	}

	destDir := filepath.Join(skillsDir, sk.Name)
	if err := os.RemoveAll(destDir); err != nil {
		return "", fmt.Errorf("remove existing skill directory %q: %w", destDir, err)
	}
	if err := os.Rename(stageDir, destDir); err != nil {
		return "", fmt.Errorf("move staged skill into %q: %w", destDir, err)
	}
	cleanup = false
	return destDir, nil
}

func validateSkillName(name string) error {
	if name == "" {
		return errors.New("skill name cannot be empty")
	}
	if isInvalidSkillName(name) {
		return fmt.Errorf("invalid skill name %q", name)
	}
	return nil
}

func isInvalidSkillName(name string) bool {
	switch name {
	case ".", "..":
		return true
	}
	if strings.ContainsRune(name, '/') {
		return true
	}
	return strings.ContainsRune(name, '\\')
}

func writeSkillFile(rootDir string, f gitfetch.SkillFile) error {
	rel := filepath.FromSlash(f.RelPath)
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("skill file path %q escapes skill directory", f.RelPath)
	}
	fullPath := filepath.Join(rootDir, rel)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o750); err != nil {
		return fmt.Errorf("create parent directory for %q: %w", f.RelPath, err)
	}
	if f.IsSymlink {
		if err := os.Symlink(string(f.Content), fullPath); err != nil {
			return fmt.Errorf("create symlink %q: %w", f.RelPath, err)
		}
		return nil
	}
	if err := os.WriteFile(fullPath, f.Content, f.Mode); err != nil {
		return fmt.Errorf("write file %q: %w", f.RelPath, err)
	}
	return nil
}
