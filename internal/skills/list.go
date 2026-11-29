package skills

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"

	"github.com/nnutter/evne/internal/gitfetch"
	"github.com/nnutter/evne/internal/lockfile"
	"github.com/nnutter/evne/internal/udiff"
)

const (
	// UpdateUpToDate indicates the locked skill matches the source's latest content.
	UpdateUpToDate = "up to date"
	// UpdateAvailable indicates the source has newer content for the skill.
	UpdateAvailable = "update available"
	// UpdateRemovedUpstream indicates the skill is no longer present in the source.
	UpdateRemovedUpstream = "removed upstream"
)

// ListOptions configures List behavior.
type ListOptions struct {
	Filter        FilterOptions
	Check         bool
	CheckDetailed bool
}

// SkillInfo describes a skill's sync status, lock metadata, and optional
// upstream update information for listing.
type SkillInfo struct {
	Name         string
	Status       string
	Commit       string
	Source       string
	UpdateStatus string
	LatestCommit string
	Delta        *udiff.DeltaSummary
}

// List inspects selected locked skills in paths.LockPath and, when unscoped,
// any untracked directories in paths.SkillsDir. When opts.Check or
// opts.CheckDetailed is set, List also queries each source for updates.
func List(ctx context.Context, paths Paths, opts ListOptions) ([]SkillInfo, error) {
	lock, err := lockfile.Read(paths.LockPath)
	if err != nil {
		return nil, err
	}

	selected, err := FilterLocked(lock.Skills, opts.Filter)
	if err != nil {
		return nil, err
	}

	itemsByName, err := inspectLockedSkills(paths.SkillsDir, selected)
	if err != nil {
		return nil, err
	}

	if wantsUpdateCheck(opts) {
		if err := populateUpdateChecks(ctx, paths.SkillsDir, selected, itemsByName, opts.CheckDetailed); err != nil {
			return nil, err
		}
	}

	items := make([]SkillInfo, 0, len(itemsByName))
	for _, name := range slices.Sorted(maps.Keys(itemsByName)) {
		items = append(items, itemsByName[name])
	}

	if !opts.Filter.IsScoped() {
		items, err = appendUntrackedItems(paths.SkillsDir, lock.Skills, items)
		if err != nil {
			return nil, err
		}
	}

	slices.SortFunc(items, func(a, b SkillInfo) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return items, nil
}

func inspectLockedSkills(skillsDir string, selected map[string]lockfile.Entry) (map[string]SkillInfo, error) {
	itemsByName := make(map[string]SkillInfo, len(selected))
	for _, name := range slices.Sorted(maps.Keys(selected)) {
		entry := selected[name]
		reason, err := checkSkillOnDisk(skillsDir, name, entry)
		if err != nil {
			return nil, err
		}
		itemsByName[name] = SkillInfo{
			Name:   name,
			Status: cmp.Or(reason, string(StatusOK)),
			Commit: entry.Commit,
			Source: entry.Source,
		}
	}
	return itemsByName, nil
}

func appendUntrackedItems(
	skillsDir string,
	locked map[string]lockfile.Entry,
	items []SkillInfo,
) ([]SkillInfo, error) {
	untracked, err := findUntrackedDirs(skillsDir, locked)
	if err != nil {
		return nil, err
	}
	for _, name := range untracked {
		items = append(items, SkillInfo{
			Name:   name,
			Status: "untracked",
		})
	}
	return items, nil
}

func wantsUpdateCheck(opts ListOptions) bool {
	if opts.Check {
		return true
	}
	return opts.CheckDetailed
}

func populateUpdateChecks(
	ctx context.Context,
	skillsDir string,
	selected map[string]lockfile.Entry,
	itemsByName map[string]SkillInfo,
	detailed bool,
) error {
	targets := make([]restoreTarget, 0, len(selected))
	for _, name := range slices.Sorted(maps.Keys(selected)) {
		targets = append(targets, restoreTarget{
			name:  name,
			entry: selected[name],
		})
	}
	for _, batch := range groupUpdateTargets(targets) {
		if err := checkBatchUpdates(ctx, skillsDir, batch, itemsByName, detailed); err != nil {
			return err
		}
	}
	return nil
}

func checkBatchUpdates(
	ctx context.Context,
	skillsDir string,
	batch restoreGroupBatch,
	itemsByName map[string]SkillInfo,
	detailed bool,
) error {
	skillPaths := collectExplicitSkillPaths(batch.targets)
	fetched, err := gitfetch.Fetch(ctx, gitfetch.FetchOptions{
		URL:        batch.key.url,
		Ref:        batch.key.ref,
		SkillPaths: skillPaths,
	})
	if err != nil {
		return fmt.Errorf("check updates from %q: %w", batch.key.url, err)
	}

	for _, target := range batch.targets {
		info := itemsByName[target.name]
		sk, ok := matchFetchedSkill(target.name, target.entry, fetched)
		if !ok {
			info.UpdateStatus = UpdateRemovedUpstream
			itemsByName[target.name] = info
			continue
		}
		info.LatestCommit = sk.Commit
		if sk.FolderHash == target.entry.SkillFolderHash {
			info.UpdateStatus = UpdateUpToDate
			itemsByName[target.name] = info
			continue
		}
		info.UpdateStatus = UpdateAvailable
		if detailed {
			delta, err := computeUpstreamDelta(ctx, skillsDir, target, info.Status, sk)
			if err != nil {
				return err
			}
			info.Delta = &delta
		}
		itemsByName[target.name] = info
	}
	return nil
}

func computeUpstreamDelta(
	ctx context.Context,
	skillsDir string,
	target restoreTarget,
	diskStatus string,
	latest gitfetch.Skill,
) (udiff.DeltaSummary, error) {
	var oldFiles map[string][]byte
	if diskStatus == string(StatusOK) {
		files, err := readDiskFiles(filepath.Join(skillsDir, target.name))
		if err != nil {
			return udiff.DeltaSummary{}, err
		}
		oldFiles = files
	} else {
		lockedSkill, err := fetchSkillFromEntry(ctx, target.name, target.entry, target.entry.Commit)
		if err != nil {
			return udiff.DeltaSummary{}, err
		}
		oldFiles = skillFilesMap(lockedSkill.Files)
	}
	return udiff.Summarize(oldFiles, skillFilesMap(latest.Files)), nil
}
