package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/nnutter/evne/internal/githubmeta"
)

// Kind describes how a setting holds its value.
type Kind int

const (
	// KindDuration holds a duration string such as "7d" or "24h".
	KindDuration Kind = iota
	// KindList holds a list of source patterns.
	KindList
)

// Key describes one setting a user may get and change.
type Key struct {
	Name        string
	Kind        Kind
	Description string

	get    func(*Settings) []string
	set    func(*Settings, []string) error
	append func(*Settings, []string) error
	remove func(*Settings, []string) error
}

// Settings holds editable evne configuration values.
type Settings struct {
	minimumReleaseAge         string
	minimumReleaseAgeExcludes []string
	extraFilesExcludes        []string
	sources                   map[string]*string
}

// Keys returns the configurable settings in name order.
func Keys() []Key {
	return slices.Clone(keys)
}

// SourcePatterns returns the configured source override patterns in sorted
// order.
func SourcePatterns(settings Settings) []string {
	return slices.Sorted(maps.Keys(settings.sources))
}

// LookupKey returns the setting named by name.
func LookupKey(name string) (Key, error) {
	for _, key := range keys {
		if key.Name == name {
			return key, nil
		}
	}
	return Key{}, fmt.Errorf(
		"unknown config setting %q; valid settings are: %s, %s",
		name,
		strings.Join(keyNames(), ", "),
		sourceSettingPrefix+"<pattern>",
	)
}

// Get returns the values stored for name. A duration setting always reports
// one value; a list setting reports none when it is empty.
func Get(settings Settings, name string) ([]string, error) {
	canonical, isSource, err := sourceSettingPattern(name)
	if err != nil {
		return nil, err
	}
	if isSource {
		return sourceSettingValue(settings, canonical), nil
	}
	key, err := LookupKey(name)
	if err != nil {
		return nil, err
	}
	return key.get(&settings), nil
}

// Set replaces the value of name. A duration setting takes one value; a list
// setting takes the values that replace it.
func Set(settings *Settings, name string, values []string) error {
	canonical, isSource, err := sourceSettingPattern(name)
	if err != nil {
		return err
	}
	if isSource {
		return setSourceSetting(settings, name, canonical, values)
	}
	key, err := LookupKey(name)
	if err != nil {
		return err
	}
	return key.set(settings, values)
}

// Append adds values to a list setting. A duration setting has nothing to
// append to.
func Append(settings *Settings, name string, values []string) error {
	_, isSource, err := sourceSettingPattern(name)
	if err != nil {
		return err
	}
	if isSource {
		return fmt.Errorf("setting %q is not a list; only list settings can be appended", name)
	}
	key, err := LookupKey(name)
	if err != nil {
		return err
	}
	return key.append(settings, values)
}

// Remove resets name to its default, or removes matching values from a list
// setting. Duration settings take no values because they always hold one.
func Remove(settings *Settings, name string, values []string) error {
	canonical, isSource, err := sourceSettingPattern(name)
	if err != nil {
		return err
	}
	if isSource {
		return removeSourceSetting(settings, name, canonical, values)
	}
	key, err := LookupKey(name)
	if err != nil {
		return err
	}
	return key.remove(settings, values)
}

// ReadSettings reads the configuration at path without creating it. A missing
// file describes the default settings.
func ReadSettings(path string) (Settings, error) {
	data, err := os.ReadFile(path) //nolint:gosec // Config path is resolved from user XDG environment or caller.
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return defaultSettings(), nil
		}
		return Settings{}, fmt.Errorf("read config %q: %w", path, err)
	}
	raw, _, err := decodeFile(data, path)
	if err != nil {
		return Settings{}, err
	}
	return settingsFromRaw(raw), nil
}

// LoadSettings ensures path exists with defaults and returns the stored
// settings.
func LoadSettings(path string) (Settings, error) {
	if err := ensureSettingsFile(path); err != nil {
		return Settings{}, err
	}
	return ReadSettings(path)
}

// EncodeSettings writes settings as canonical TOML to w.
func EncodeSettings(w io.Writer, settings Settings) error {
	raw, err := rawFromSettings(settings)
	if err != nil {
		return err
	}
	if err := toml.NewEncoder(w).Encode(raw); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	return nil
}

// SaveSettings validates settings and atomically replaces path.
func SaveSettings(path string, settings Settings) error {
	var contents bytes.Buffer
	if err := EncodeSettings(&contents, settings); err != nil {
		return err
	}
	return writePrivateFile(path, contents.Bytes())
}

var keys = []Key{
	durationSetting(
		"minimum_release_age",
		"Minimum age for GitHub repositories and commits",
		func(settings *Settings) *string { return &settings.minimumReleaseAge },
	),
	listSetting(
		"minimum_release_age_excludes",
		"Source patterns excluded from minimum_release_age",
		func(settings *Settings) *[]string { return &settings.minimumReleaseAgeExcludes },
	),
	listSetting(
		"extra_files_excludes",
		"Source patterns excluded from extra-file approval",
		func(settings *Settings) *[]string { return &settings.extraFilesExcludes },
	),
}

func durationSetting(name, description string, value func(*Settings) *string) Key {
	return Key{
		Name:        name,
		Kind:        KindDuration,
		Description: description,
		get: func(settings *Settings) []string {
			return []string{*value(settings)}
		},
		set: func(settings *Settings, values []string) error {
			parsed, err := durationValue(name, values)
			if err != nil {
				return err
			}
			*value(settings) = parsed
			return nil
		},
		append: func(*Settings, []string) error {
			return fmt.Errorf("setting %q is not a list; only list settings can be appended", name)
		},
		remove: func(settings *Settings, values []string) error {
			if len(values) != 0 {
				return fmt.Errorf("setting %q takes no value; use set %s <value>", name, name)
			}
			*value(settings) = githubmeta.FormatAge(githubmeta.DefaultMinAge)
			return nil
		},
	}
}

func listSetting(name, description string, list func(*Settings) *[]string) Key {
	return Key{
		Name:        name,
		Kind:        KindList,
		Description: description,
		get: func(settings *Settings) []string {
			return slices.Clone(*list(settings))
		},
		set: func(settings *Settings, values []string) error {
			normalized, err := normalizePatternValues(values)
			if err != nil {
				return fmt.Errorf("setting %q: %w", name, err)
			}
			*list(settings) = normalized
			return nil
		},
		append: func(settings *Settings, values []string) error {
			combined := append(slices.Clone(*list(settings)), values...)
			normalized, err := normalizePatternValues(combined)
			if err != nil {
				return fmt.Errorf("setting %q: %w", name, err)
			}
			*list(settings) = normalized
			return nil
		},
		remove: func(settings *Settings, values []string) error {
			if len(values) == 0 {
				*list(settings) = nil
				return nil
			}
			removal, err := normalizePatternValues(values)
			if err != nil {
				return fmt.Errorf("setting %q: %w", name, err)
			}
			remaining, err := removePatternValues(*list(settings), removal)
			if err != nil {
				return fmt.Errorf("setting %q: %w", name, err)
			}
			*list(settings) = remaining
			return nil
		},
	}
}

func defaultSettings() Settings {
	return Settings{
		minimumReleaseAge: githubmeta.FormatAge(githubmeta.DefaultMinAge),
		sources:           make(map[string]*string),
	}
}

func settingsFromRaw(raw rawFile) Settings {
	settings := defaultSettings()
	if raw.Settings.MinimumReleaseAge != nil {
		settings.minimumReleaseAge = strings.TrimSpace(*raw.Settings.MinimumReleaseAge)
	}
	settings.minimumReleaseAgeExcludes = slices.Clone(raw.Settings.MinimumReleaseAgeExcludes)
	settings.extraFilesExcludes = slices.Clone(raw.Settings.ExtraFilesExcludes)
	for pattern, entry := range raw.Sources {
		var age *string
		if entry.MinimumReleaseAge != nil {
			trimmed := strings.TrimSpace(*entry.MinimumReleaseAge)
			age = new(trimmed)
		}
		settings.sources[pattern] = age
	}
	return settings
}

func rawFromSettings(settings Settings) (rawFile, error) {
	age := settings.minimumReleaseAge
	raw := rawFile{
		Settings: rawSettings{
			MinimumReleaseAge:         new(age),
			MinimumReleaseAgeExcludes: slices.Clone(settings.minimumReleaseAgeExcludes),
			ExtraFilesExcludes:        slices.Clone(settings.extraFilesExcludes),
		},
	}
	if len(settings.sources) > 0 {
		raw.Sources = make(map[string]rawSource, len(settings.sources))
		for pattern, sourceAge := range settings.sources {
			var entry rawSource
			if sourceAge != nil {
				entry.MinimumReleaseAge = new(*sourceAge)
			}
			raw.Sources[pattern] = entry
		}
	}
	if _, err := buildConfig(raw); err != nil {
		return rawFile{}, fmt.Errorf("invalid config: %w", err)
	}
	return raw, nil
}

func ensureSettingsFile(path string) error {
	var contents bytes.Buffer
	if err := EncodeSettings(&contents, defaultSettings()); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return nil
		}
		return fmt.Errorf("create config %q: %w", path, err)
	}
	_, writeErr := file.Write(contents.Bytes())
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("create config %q: %w", path, err)
	}
	return nil
}

func writePrivateFile(path string, contents []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	file, err := os.CreateTemp(dir, ".evne-*")
	if err != nil {
		return fmt.Errorf("create config temp file: %w", err)
	}
	defer func() { _ = os.Remove(file.Name()) }()
	_, writeErr := file.Write(contents)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("write config %q: %w", path, err)
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return fmt.Errorf("replace config %q: %w", path, err)
	}
	return nil
}

func keyNames() []string {
	names := make([]string, 0, len(keys))
	for _, key := range keys {
		names = append(names, key.Name)
	}
	return names
}

func durationValue(name string, values []string) (string, error) {
	if len(values) != 1 {
		return "", fmt.Errorf("setting %q takes one value", name)
	}
	raw := strings.TrimSpace(values[0])
	if _, err := githubmeta.ParseDuration(raw); err != nil {
		return "", fmt.Errorf("setting %q: %w", name, err)
	}
	return raw, nil
}

func normalizePatternValues(values []string) ([]string, error) {
	normalized := make([]string, 0, len(values))
	for _, raw := range values {
		key, _, err := normalizePattern(raw)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(normalized, key) {
			normalized = append(normalized, key)
		}
	}
	slices.Sort(normalized)
	return normalized, nil
}

func removePatternValues(current, remove []string) ([]string, error) {
	normalized, err := normalizePatternValues(current)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(normalized, func(pattern string) bool {
		return slices.Contains(remove, pattern)
	}), nil
}

const sourceSettingPrefix = "sources."

func sourceSettingPattern(name string) (string, bool, error) {
	raw, ok := strings.CutPrefix(name, sourceSettingPrefix)
	if !ok {
		return "", false, nil
	}
	canonical, _, err := normalizePattern(raw)
	if err != nil {
		return "", true, fmt.Errorf("setting %q: %w", name, err)
	}
	return canonical, true, nil
}

func sourceSettingValue(settings Settings, canonical string) []string {
	_, age, found := findSourceSetting(settings.sources, canonical)
	if !found {
		return nil
	}
	if age == nil {
		return nil
	}
	return []string{*age}
}

func setSourceSetting(settings *Settings, name, canonical string, values []string) error {
	age, err := durationValue(name, values)
	if err != nil {
		return err
	}
	if settings.sources == nil {
		settings.sources = make(map[string]*string)
	}
	pattern, _, found := findSourceSetting(settings.sources, canonical)
	if !found {
		pattern = canonical
	}
	settings.sources[pattern] = new(age)
	return nil
}

func removeSourceSetting(settings *Settings, name, canonical string, values []string) error {
	if len(values) != 0 {
		return fmt.Errorf("setting %q takes no value", name)
	}
	pattern, _, found := findSourceSetting(settings.sources, canonical)
	if found {
		delete(settings.sources, pattern)
	}
	return nil
}

func findSourceSetting(sources map[string]*string, canonical string) (string, *string, bool) {
	for pattern, age := range sources {
		normalized, _, err := normalizePattern(pattern)
		if err != nil {
			continue
		}
		if normalized == canonical {
			return pattern, age, true
		}
	}
	return "", nil, false
}
