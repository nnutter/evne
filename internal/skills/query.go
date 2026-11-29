package skills

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/nnutter/evne/internal/lockfile"
	"github.com/nnutter/evne/internal/source"
)

// LockedSkill summarizes a skill recorded in the lock file.
type LockedSkill struct {
	Name   string
	Source string
}

// FilterOptions scopes skill operations to specific skill names or sources.
type FilterOptions struct {
	Skills  []string
	Sources []string
}

// IsScoped reports whether any skill or source filter is set.
func (f FilterOptions) IsScoped() bool {
	if len(f.Skills) > 0 {
		return true
	}
	return len(f.Sources) > 0
}

// LockedSkills returns the sorted skills recorded in paths.LockPath.
func LockedSkills(paths Paths) ([]LockedSkill, error) {
	lock, err := lockfile.Read(paths.LockPath)
	if err != nil {
		return nil, err
	}
	names := slices.Sorted(maps.Keys(lock.Skills))
	items := make([]LockedSkill, 0, len(names))
	for _, name := range names {
		items = append(items, LockedSkill{
			Name:   name,
			Source: lock.Skills[name].Source,
		})
	}
	return items, nil
}

// LockedNames returns the sorted names of all skills recorded in paths.LockPath.
func LockedNames(paths Paths) ([]string, error) {
	lock, err := lockfile.Read(paths.LockPath)
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(lock.Skills)), nil
}

// LockedSources returns the sorted unique source identifiers recorded in
// paths.LockPath.
func LockedSources(paths Paths) ([]string, error) {
	lock, err := lockfile.Read(paths.LockPath)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]struct{}, len(lock.Skills))
	for _, entry := range lock.Skills {
		if entry.Source != "" {
			seen[entry.Source] = struct{}{}
		}
	}
	return slices.Sorted(maps.Keys(seen)), nil
}

// FilterLocked returns the subset of locked entries matching opts. When opts is
// unscoped, a copy of locked is returned. When a requested skill or source has
// no match in locked, an error is returned.
func FilterLocked(locked map[string]lockfile.Entry, opts FilterOptions) (map[string]lockfile.Entry, error) {
	if !opts.IsScoped() {
		return maps.Clone(locked), nil
	}

	selected := make(map[string]lockfile.Entry)
	if err := selectBySkillNames(locked, opts.Skills, selected); err != nil {
		return nil, err
	}
	if err := selectBySources(locked, opts.Sources, selected); err != nil {
		return nil, err
	}
	return selected, nil
}

func selectBySkillNames(
	locked map[string]lockfile.Entry,
	names []string,
	selected map[string]lockfile.Entry,
) error {
	for _, name := range names {
		if err := validateSkillName(name); err != nil {
			return err
		}
		entry, ok := locked[name]
		if !ok {
			return fmt.Errorf("skill %q not found in lock file", name)
		}
		selected[name] = entry
	}
	return nil
}

func selectBySources(
	locked map[string]lockfile.Entry,
	rawSources []string,
	selected map[string]lockfile.Entry,
) error {
	for _, raw := range rawSources {
		matched := matchEntriesForSource(locked, raw, selected)
		if matched == 0 {
			return fmt.Errorf("no installed skills found for source %q", raw)
		}
	}
	return nil
}

func matchEntriesForSource(
	locked map[string]lockfile.Entry,
	raw string,
	selected map[string]lockfile.Entry,
) int {
	query := strings.TrimSpace(raw)
	parsed, parseErr := source.Parse(query)

	matched := 0
	for name, entry := range locked {
		if entryMatchesSource(entry, query, parsed, parseErr == nil) {
			selected[name] = entry
			matched++
		}
	}
	return matched
}

func entryMatchesSource(entry lockfile.Entry, query string, parsed source.Spec, hasParsed bool) bool {
	if entry.Source == query {
		return true
	}
	if entry.SourceURL == query {
		return true
	}
	if !hasParsed {
		return false
	}
	if entry.Source == parsed.Source {
		return true
	}
	return entry.SourceURL == parsed.URL
}
