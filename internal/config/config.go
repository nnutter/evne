// Package config loads evne's TOML configuration for minimum_release_age
// defaults, source exclusions, extra-file approval exclusions, and per-owner
// or per-source overrides.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/nnutter/evne/internal/githubmeta"
)

const (
	configDirName  = "evne"
	configFileName = "config.toml"
	githubHost     = "github.com"
	wwwGitHubHost  = "www.github.com"
)

// Config holds validated minimum_release_age settings, extra-file approval
// exclusions, and per-source overrides.
type Config struct {
	defaultMinAge           time.Duration
	exactOverrides          map[string]time.Duration
	ownerOverrides          map[string]time.Duration
	exactExcludes           map[string]struct{}
	ownerExcludes           map[string]struct{}
	extraFilesExactExcludes map[string]struct{}
	extraFilesOwnerExcludes map[string]struct{}
}

// DefaultMinAge returns the global minimum_release_age duration.
func (c Config) DefaultMinAge() time.Duration {
	return c.defaultMinAge
}

// ExtraFilesExcludedForSource reports whether sourceName is excluded from the
// non-SKILL.md extra-files approval check.
func (c Config) ExtraFilesExcludedForSource(sourceName string) bool {
	exactKey, ownerKey, ok := normalizeSourceKey(sourceName)
	if !ok {
		return false
	}
	if _, found := c.extraFilesExactExcludes[exactKey]; found {
		return true
	}
	_, found := c.extraFilesOwnerExcludes[ownerKey]
	return found
}

// MinAgeForSource returns the effective minimum_release_age for sourceName,
// applying exact [sources] override > exact exclude > owner wildcard [sources]
// override > owner wildcard exclude > global default.
func (c Config) MinAgeForSource(sourceName string) time.Duration {
	exactKey, ownerKey, ok := normalizeSourceKey(sourceName)
	if !ok {
		return c.defaultMinAge
	}
	if d, found := c.exactOverrides[exactKey]; found {
		return d
	}
	if _, found := c.exactExcludes[exactKey]; found {
		return 0
	}
	if d, found := c.ownerOverrides[ownerKey]; found {
		return d
	}
	if _, found := c.ownerExcludes[ownerKey]; found {
		return 0
	}
	return c.defaultMinAge
}

// Default returns a Config with built-in defaults (7d minimum_release_age and
// no overrides or exclusions).
func Default() Config {
	return Config{
		defaultMinAge:           githubmeta.DefaultMinAge,
		exactOverrides:          make(map[string]time.Duration),
		ownerOverrides:          make(map[string]time.Duration),
		exactExcludes:           make(map[string]struct{}),
		ownerExcludes:           make(map[string]struct{}),
		extraFilesExactExcludes: make(map[string]struct{}),
		extraFilesOwnerExcludes: make(map[string]struct{}),
	}
}

// DefaultPath returns $XDG_CONFIG_HOME/evne/config.toml, falling back to
// ~/.config/evne/config.toml when XDG_CONFIG_HOME is unset.
func DefaultPath() (string, error) {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return ResolvePath(xdg, ""), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home directory: %w", err)
	}
	return ResolvePath("", home), nil
}

// ResolvePath computes the config file path from explicit XDG_CONFIG_HOME and
// home directory values.
func ResolvePath(xdgConfigHome, homeDir string) string {
	if xdgConfigHome != "" {
		return filepath.Join(xdgConfigHome, configDirName, configFileName)
	}
	return filepath.Join(homeDir, ".config", configDirName, configFileName)
}

// LoadDefault resolves DefaultPath and loads the configuration file.
func LoadDefault() (Config, error) {
	path, err := DefaultPath()
	if err != nil {
		return Config{}, err
	}
	return Load(path)
}

// Load reads, strictly decodes, and validates the TOML config file at path.
// If path does not exist, Default() is returned.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path) //nolint:gosec // Config path is resolved from user XDG environment or caller.
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Default(), nil
		}
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}

	_, cfg, err := decodeFile(data, path)
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func decodeFile(data []byte, path string) (rawFile, Config, error) {
	var raw rawFile
	dec := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return rawFile{}, Config{}, fmt.Errorf("parse config %q: %w", path, err)
	}

	cfg, err := buildConfig(raw)
	if err != nil {
		return rawFile{}, Config{}, fmt.Errorf("invalid config %q: %w", path, err)
	}
	return raw, cfg, nil
}

type rawFile struct {
	Settings rawSettings          `toml:"settings"`
	Sources  map[string]rawSource `toml:"sources,omitempty"`
}

type rawSettings struct {
	MinimumReleaseAge         *string  `toml:"minimum_release_age,omitempty"`
	MinimumReleaseAgeExcludes []string `toml:"minimum_release_age_excludes,omitempty"`
	ExtraFilesExcludes        []string `toml:"extra_files_excludes,omitempty"`
}

type rawSource struct {
	MinimumReleaseAge *string `toml:"minimum_release_age,omitempty"`
}

func buildConfig(raw rawFile) (Config, error) {
	cfg := Default()
	if raw.Settings.MinimumReleaseAge != nil {
		d, err := githubmeta.ParseDuration(*raw.Settings.MinimumReleaseAge)
		if err != nil {
			return Config{}, fmt.Errorf("settings.minimum_release_age: %w", err)
		}
		cfg.defaultMinAge = d
	}
	if err := applyExcludes(&cfg, raw.Settings.MinimumReleaseAgeExcludes); err != nil {
		return Config{}, err
	}
	if err := applyExtraFilesExcludes(&cfg, raw.Settings.ExtraFilesExcludes); err != nil {
		return Config{}, err
	}
	if err := applySourceOverrides(&cfg, raw.Sources); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func applyExcludes(cfg *Config, patterns []string) error {
	return applyPatternExcludes(patterns, "settings.minimum_release_age_excludes", cfg.exactExcludes, cfg.ownerExcludes)
}

func applyExtraFilesExcludes(cfg *Config, patterns []string) error {
	return applyPatternExcludes(patterns, "settings.extra_files_excludes", cfg.extraFilesExactExcludes, cfg.extraFilesOwnerExcludes)
}

func applyPatternExcludes(patterns []string, setting string, exact, owner map[string]struct{}) error {
	for _, rawPattern := range patterns {
		key, isWildcard, err := normalizePattern(rawPattern)
		if err != nil {
			return fmt.Errorf("%s: %w", setting, err)
		}
		if isWildcard {
			owner[key] = struct{}{}
			continue
		}
		exact[key] = struct{}{}
	}
	return nil
}

func applySourceOverrides(cfg *Config, sources map[string]rawSource) error {
	seen := make(map[string]string, len(sources))
	for rawPattern, entry := range sources {
		key, isWildcard, err := normalizePattern(rawPattern)
		if err != nil {
			return fmt.Errorf("sources.%q: %w", rawPattern, err)
		}
		if prev, dup := seen[key]; dup {
			return fmt.Errorf("sources.%q duplicates normalized key %q (already set by %q)", rawPattern, key, prev)
		}
		seen[key] = rawPattern
		if err := recordSourceMinAge(cfg, rawPattern, key, isWildcard, entry.MinimumReleaseAge); err != nil {
			return err
		}
	}
	return nil
}

func recordSourceMinAge(cfg *Config, rawPattern, key string, isWildcard bool, rawAge *string) error {
	if rawAge == nil {
		return nil
	}
	d, err := githubmeta.ParseDuration(*rawAge)
	if err != nil {
		return fmt.Errorf("sources.%q.minimum_release_age: %w", rawPattern, err)
	}
	if isWildcard {
		cfg.ownerOverrides[key] = d
		return nil
	}
	cfg.exactOverrides[key] = d
	return nil
}

func normalizePattern(raw string) (string, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false, errors.New("source pattern cannot be empty")
	}
	parts := strings.Split(trimmed, "/")
	switch len(parts) {
	case 2:
		return normalizeTwoSegmentPattern(raw, parts[0], parts[1])
	case 3:
		return normalizeThreeSegmentPattern(raw, parts[0], parts[1], parts[2])
	default:
		return "", false, fmt.Errorf("invalid source pattern %q: expected owner/repo or host/owner/repo", raw)
	}
}

func normalizeTwoSegmentPattern(raw, owner, repo string) (string, bool, error) {
	if !isValidOwnerSegment(owner) {
		return "", false, fmt.Errorf("invalid source pattern %q: invalid owner", raw)
	}
	if strings.ContainsRune(owner, '.') {
		return "", false, fmt.Errorf("invalid source pattern %q: include owner/repo after host", raw)
	}
	return finishNormalizedPattern(raw, githubHost, owner, repo)
}

func normalizeThreeSegmentPattern(raw, host, owner, repo string) (string, bool, error) {
	if !isValidHostSegment(host) {
		return "", false, fmt.Errorf("invalid source pattern %q: invalid host", raw)
	}
	if !isValidOwnerSegment(owner) {
		return "", false, fmt.Errorf("invalid source pattern %q: invalid owner", raw)
	}
	return finishNormalizedPattern(raw, normalizeHost(host), owner, repo)
}

func finishNormalizedPattern(raw, host, owner, repo string) (string, bool, error) {
	if !isValidRepoSegment(repo) {
		return "", false, fmt.Errorf("invalid source pattern %q: invalid repo", raw)
	}
	if repo == "*" {
		return host + "/" + strings.ToLower(owner) + "/*", true, nil
	}
	cleanedRepo := strings.TrimSuffix(strings.ToLower(repo), ".git")
	if cleanedRepo == "" {
		return "", false, fmt.Errorf("invalid source pattern %q: invalid repo", raw)
	}
	return host + "/" + strings.ToLower(owner) + "/" + cleanedRepo, false, nil
}

func normalizeSourceKey(sourceName string) (string, string, bool) {
	trimmed := strings.TrimSpace(sourceName)
	parts := strings.Split(trimmed, "/")
	var host, owner, repo string
	switch len(parts) {
	case 2:
		host = githubHost
		owner = parts[0]
		repo = parts[1]
	case 3:
		host = normalizeHost(parts[0])
		owner = parts[1]
		repo = parts[2]
	default:
		return "", "", false
	}
	if !isValidSourceSegments(host, owner, repo) {
		return "", "", false
	}
	normOwner := strings.ToLower(owner)
	normRepo := strings.TrimSuffix(strings.ToLower(repo), ".git")
	if normRepo == "" {
		return "", "", false
	}
	return host + "/" + normOwner + "/" + normRepo, host + "/" + normOwner + "/*", true
}

func isValidSourceSegments(host, owner, repo string) bool {
	if !isValidHostSegment(host) {
		return false
	}
	if !isValidOwnerSegment(owner) {
		return false
	}
	if repo == "*" {
		return false
	}
	return isValidRepoSegment(repo)
}

func normalizeHost(host string) string {
	lower := strings.ToLower(host)
	if lower == wwwGitHubHost {
		return githubHost
	}
	return lower
}

func isValidHostSegment(s string) bool {
	return isNonWildcardSegment(s)
}

func isValidOwnerSegment(s string) bool {
	return isNonWildcardSegment(s)
}

func isValidRepoSegment(s string) bool {
	switch s {
	case "", ".", "..":
		return false
	default:
		return true
	}
}

func isNonWildcardSegment(s string) bool {
	switch s {
	case "", ".", "..", "*":
		return false
	default:
		return true
	}
}
