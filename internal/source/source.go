// Package source parses skill repository specifications into normalized metadata.
package source

import (
	"errors"
	"fmt"
	"net/url"
	"path"
	"strings"
)

const (
	// TypeGitHub identifies a GitHub repository source.
	TypeGitHub = "github"
	// TypeGit identifies a generic Git repository source.
	TypeGit = "git"
)

// Spec describes a parsed skill source ready for fetching and recording in a lock file.
type Spec struct {
	Source  string
	Type    string
	URL     string
	Ref     string
	Subpath string
}

// Parse normalizes a skill source string such as "owner/repo",
// "https://github.com/owner/repo", "https://github.com/owner/repo/tree/ref/path",
// or a generic Git URL.
func Parse(raw string) (Spec, error) {
	input := strings.TrimSpace(raw)
	if input == "" {
		return Spec{}, errors.New("skill source cannot be empty")
	}

	if isSSHScpStyle(input) {
		return parseSSHScp(input)
	}

	if hasURLScheme(input) {
		return parseURL(input)
	}

	return parseGitHubShorthand(input)
}

func isSSHScpStyle(s string) bool {
	return strings.HasPrefix(s, "git@") && strings.Contains(s, ":")
}

func hasURLScheme(s string) bool {
	return strings.Contains(s, "://")
}

func parseSSHScp(input string) (Spec, error) {
	hostPart, repoPath, ok := strings.Cut(input, ":")
	if !ok {
		return Spec{}, fmt.Errorf("invalid git SSH source %q", input)
	}
	if repoPath == "" {
		return Spec{}, fmt.Errorf("invalid git SSH source %q", input)
	}
	host := strings.TrimPrefix(hostPart, "git@")
	cleaned := strings.TrimSuffix(strings.TrimPrefix(repoPath, "/"), ".git")
	if isGitHubHost(host) {
		parts := strings.Split(cleaned, "/")
		if isExactOwnerAndRepo(parts) {
			return Spec{
				Source: parts[0] + "/" + parts[1],
				Type:   TypeGitHub,
				URL:    input,
			}, nil
		}
	}
	return Spec{
		Source: host + "/" + cleaned,
		Type:   TypeGit,
		URL:    input,
	}, nil
}

func parseURL(input string) (Spec, error) {
	u, err := url.Parse(input)
	if err != nil {
		return Spec{}, fmt.Errorf("parse source URL %q: %w", input, err)
	}
	if u.Scheme == "" {
		return Spec{}, fmt.Errorf("invalid source URL %q: missing scheme", input)
	}
	if isGitHubHost(u.Host) {
		return parseGitHubURL(u, input)
	}
	return Spec{
		Source: normalizeGenericSource(u, input),
		Type:   TypeGit,
		URL:    input,
	}, nil
}

func parseGitHubURL(u *url.URL, raw string) (Spec, error) {
	trimmed := strings.Trim(u.Path, "/")
	parts := strings.Split(trimmed, "/")
	if !hasOwnerAndRepo(parts) {
		return Spec{}, fmt.Errorf("invalid GitHub repository URL %q", raw)
	}

	owner := parts[0]
	repo := strings.TrimSuffix(parts[1], ".git")
	if repo == "" {
		return Spec{}, fmt.Errorf("invalid GitHub repository URL %q", raw)
	}

	spec := Spec{
		Source: owner + "/" + repo,
		Type:   TypeGitHub,
		URL:    "https://github.com/" + owner + "/" + repo + ".git",
	}

	rest := parts[2:]
	if len(rest) == 0 {
		return spec, nil
	}
	if isGitHubTreePath(rest) {
		spec.Ref = rest[1]
		if len(rest) > 2 {
			spec.Subpath = path.Clean(strings.Join(rest[2:], "/"))
		}
		return spec, nil
	}

	return Spec{}, fmt.Errorf("unsupported GitHub URL path %q", raw)
}

func parseGitHubShorthand(input string) (Spec, error) {
	trimmed := strings.Trim(input, "/")
	parts := strings.Split(trimmed, "/")
	if !hasOwnerAndRepo(parts) {
		return Spec{}, fmt.Errorf("invalid skill source %q: expected owner/repo or URL", input)
	}

	owner := parts[0]
	repo := strings.TrimSuffix(parts[1], ".git")
	if repo == "" {
		return Spec{}, fmt.Errorf("invalid skill source %q: empty repository name", input)
	}

	spec := Spec{
		Source: owner + "/" + repo,
		Type:   TypeGitHub,
		URL:    "https://github.com/" + owner + "/" + repo + ".git",
	}
	if len(parts) > 2 {
		spec.Subpath = path.Clean(strings.Join(parts[2:], "/"))
	}
	return spec, nil
}

func isGitHubHost(host string) bool {
	return strings.EqualFold(host, "github.com") || strings.EqualFold(host, "www.github.com")
}

func hasOwnerAndRepo(parts []string) bool {
	if len(parts) < 2 {
		return false
	}
	return isValidSegment(parts[0]) && isValidSegment(parts[1])
}

func isExactOwnerAndRepo(parts []string) bool {
	if len(parts) != 2 {
		return false
	}
	return isValidSegment(parts[0]) && isValidSegment(parts[1])
}

func isGitHubTreePath(rest []string) bool {
	if len(rest) < 2 {
		return false
	}
	return rest[0] == "tree"
}

func isValidSegment(s string) bool {
	switch s {
	case "", ".", "..":
		return false
	default:
		return true
	}
}

func normalizeGenericSource(u *url.URL, raw string) string {
	if u.Host == "" {
		return strings.TrimSuffix(raw, ".git")
	}
	cleaned := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	if cleaned == "" {
		return u.Host
	}
	return u.Host + "/" + cleaned
}
