package skills

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nnutter/evne/internal/githubmeta"
	"github.com/nnutter/evne/internal/source"
)

// DefaultMinAge is the default server-side cooldown applied to GitHub sources.
const DefaultMinAge = githubmeta.DefaultMinAge

// GitHubResolver resolves the commit allowed for a GitHub repository ref under
// a server-side minimum-age cooldown.
type GitHubResolver interface {
	Resolve(ctx context.Context, owner, repo, ref string, minAge time.Duration) (githubmeta.Resolution, error)
}

// NonGitHubSourceRequest describes a non-GitHub source requiring explicit approval.
type NonGitHubSourceRequest struct {
	Source string
	URL    string
	Action string
}

func effectiveMinAge(sourceName string, fixed time.Duration, fn func(string) time.Duration) time.Duration {
	if fn != nil {
		return fn(sourceName)
	}
	return fixed
}

func extraFilesAllowedForSource(sourceLabel string, allow bool, excludedForSource func(string) bool) bool {
	if allow {
		return true
	}
	return excludedForSource != nil && excludedForSource(sourceLabel)
}

func resolveGitHubDelay(
	ctx context.Context,
	resolver GitHubResolver,
	sourceType, sourceName, ref string,
	minAge time.Duration,
) (githubmeta.Resolution, error) {
	if minAge <= 0 {
		return githubmeta.Resolution{}, nil
	}
	if sourceType != source.TypeGitHub {
		return githubmeta.Resolution{}, nil
	}
	owner, repo, ok := splitOwnerRepo(sourceName)
	if !ok {
		return githubmeta.Resolution{}, fmt.Errorf("invalid GitHub source %q: expected owner/repo", sourceName)
	}
	if resolver == nil {
		resolver = githubmeta.NewClient()
	}
	return resolver.Resolve(ctx, owner, repo, ref, minAge)
}

func splitOwnerRepo(sourceName string) (string, string, bool) {
	owner, repo, ok := strings.Cut(sourceName, "/")
	if !ok {
		return "", "", false
	}
	if owner == "" {
		return "", "", false
	}
	if repo == "" {
		return "", "", false
	}
	if strings.ContainsRune(repo, '/') {
		return "", "", false
	}
	return owner, repo, true
}

func approveNonGitHubSource(
	sourceType string,
	allow bool,
	approveFn func(req NonGitHubSourceRequest) (bool, error),
	req NonGitHubSourceRequest,
) (bool, error) {
	if sourceType == source.TypeGitHub {
		return true, nil
	}
	if allow {
		return true, nil
	}
	if approveFn == nil {
		return false, fmt.Errorf("non-GitHub source %q requires approval; pass --allow-non-github to allow", req.Source)
	}
	return approveFn(req)
}

func formatDelayedReason(res githubmeta.Resolution, minAge time.Duration, now time.Time) string {
	age := githubmeta.FormatAge(now.Sub(res.LatestPushedAt))
	minStr := githubmeta.FormatAge(minAge)
	if res.LatestCommit == "" {
		return fmt.Sprintf("pushed %s ago; waiting for %s", age, minStr)
	}
	return fmt.Sprintf("newer commit %s pushed %s ago; waiting for %s", shortCommit(res.LatestCommit), age, minStr)
}

func clockOrDefault(fn func() time.Time) time.Time {
	if fn != nil {
		return fn().UTC()
	}
	return time.Now().UTC()
}
