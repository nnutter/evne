// Package githubmeta queries GitHub server-side repository, activity, and
// release metadata to enforce minimum-age cooldowns that cannot be bypassed by
// backdated Git commit timestamps.
package githubmeta

import (
	"context"
	json "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/nnutter/evne/internal/gitauth"
)

const (
	// DefaultBaseURL is the default GitHub REST API endpoint.
	DefaultBaseURL = "https://api.github.com"

	// DefaultMinAge is the default cooldown applied to GitHub repositories and updates.
	DefaultMinAge = 7 * 24 * time.Hour

	apiVersion       = "2022-11-28"
	userAgent        = "evne"
	maxActivityPages = 10
	maxReleasePages  = 10
	maxBodyBytes     = 4 * 1024 * 1024
	httpTimeout      = 30 * time.Second
	zeroSHA          = "0000000000000000000000000000000000000000"
)

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the GitHub API base URL (primarily for tests).
func WithBaseURL(baseURL string) Option {
	return func(c *Client) {
		c.baseURL = strings.TrimRight(baseURL, "/")
	}
}

// WithHTTPClient overrides the HTTP client used for API requests.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		c.httpClient = hc
	}
}

// WithNow overrides the clock function used for age calculations.
func WithNow(now func() time.Time) Option {
	return func(c *Client) {
		c.now = now
	}
}

// WithTokenFunc overrides the GitHub token resolver.
func WithTokenFunc(fn func(context.Context) string) Option {
	return func(c *Client) {
		c.tokenFunc = fn
	}
}

// Resolution describes the commit selected after applying a minimum-age delay.
type Resolution struct {
	Commit         string
	LatestCommit   string
	LatestPushedAt time.Time
	Delayed        bool
}

// RepoTooNewError reports that a GitHub repository was created more recently
// than the required minimum age.
type RepoTooNewError struct {
	Owner     string
	Repo      string
	CreatedAt time.Time
	Age       time.Duration
	MinAge    time.Duration
}

// Error implements error.
func (e *RepoTooNewError) Error() string {
	return fmt.Sprintf(
		"repository %s/%s was created %s ago (minimum age is %s); pass --min-age 0 to override",
		e.Owner,
		e.Repo,
		FormatAge(e.Age),
		FormatAge(e.MinAge),
	)
}

// NoEligibleCommitError reports that no commit or release on the requested ref
// satisfies the minimum-age delay.
type NoEligibleCommitError struct {
	Owner          string
	Repo           string
	Ref            string
	LatestCommit   string
	LatestPushedAt time.Time
	MinAge         time.Duration
}

// Error implements error.
func (e *NoEligibleCommitError) Error() string {
	return fmt.Sprintf(
		"no eligible commit on %s/%s ref %q is at least %s old; pass --min-age 0 to override",
		e.Owner,
		e.Repo,
		e.Ref,
		FormatAge(e.MinAge),
	)
}

// ActivityPageLimitError reports that scanning branch activity reached the
// pagination cap before finding a commit older than the minimum-age cutoff.
type ActivityPageLimitError struct {
	Owner          string
	Repo           string
	Ref            string
	Pages          int
	LatestCommit   string
	LatestPushedAt time.Time
	MinAge         time.Duration
}

// Error implements error.
func (e *ActivityPageLimitError) Error() string {
	return fmt.Sprintf(
		"exceeded %d activity pages for %s/%s ref %q within %s delay window; pass --min-age 0 to override",
		e.Pages,
		e.Owner,
		e.Repo,
		e.Ref,
		FormatAge(e.MinAge),
	)
}

// ReleasePageLimitError reports that scanning published releases reached the
// pagination cap before finding a release older than the minimum-age cutoff.
type ReleasePageLimitError struct {
	Owner  string
	Repo   string
	Pages  int
	MinAge time.Duration
}

// Error implements error.
func (e *ReleasePageLimitError) Error() string {
	return fmt.Sprintf(
		"exceeded %d release pages for %s/%s within %s delay window; pass --min-age 0 to override",
		e.Pages,
		e.Owner,
		e.Repo,
		FormatAge(e.MinAge),
	)
}

// UnverifiedRefError reports that GitHub server-side timestamps could not be
// verified for the requested ref (for example, an unreleased tag or commit SHA).
type UnverifiedRefError struct {
	Owner  string
	Repo   string
	Ref    string
	Reason string
}

// Error implements error.
func (e *UnverifiedRefError) Error() string {
	return fmt.Sprintf(
		"cannot verify server-side age for %s/%s ref %q: %s; pass --min-age 0 to override",
		e.Owner,
		e.Repo,
		e.Ref,
		e.Reason,
	)
}

// IsMinAgeBlocked reports whether err is a minimum-age policy outcome in which
// the requested revision cannot be used yet, as opposed to a failure to query
// GitHub.
func IsMinAgeBlocked(err error) bool {
	if _, ok := errors.AsType[*RepoTooNewError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*NoEligibleCommitError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*ActivityPageLimitError](err); ok {
		return true
	}
	_, ok := errors.AsType[*ReleasePageLimitError](err)
	return ok
}

// Client queries the GitHub REST API for repository, activity, and release metadata.
type Client struct {
	baseURL    string
	httpClient *http.Client
	tokenFunc  func(context.Context) string
	now        func() time.Time
}

// Resolve determines the commit allowed under minAge using GitHub server-side
// timestamps. When the requested ref is the default branch and the repository
// publishes stable releases, resolution prefers those releases; otherwise it
// scans branch activity. When minAge <= 0, no API calls are made and an empty
// Resolution is returned.
func (c *Client) Resolve(ctx context.Context, owner, repo, ref string, minAge time.Duration) (Resolution, error) {
	if minAge <= 0 {
		return Resolution{}, nil
	}

	meta, err := c.fetchRepo(ctx, owner, repo)
	if err != nil {
		return Resolution{}, err
	}

	now := c.now().UTC()
	cutoff := now.Add(-minAge)
	if meta.CreatedAt.IsZero() {
		return Resolution{}, fmt.Errorf("github repository %s/%s missing created_at timestamp", owner, repo)
	}
	if meta.CreatedAt.After(cutoff) {
		return Resolution{}, &RepoTooNewError{
			Owner:     owner,
			Repo:      repo,
			CreatedAt: meta.CreatedAt,
			Age:       now.Sub(meta.CreatedAt),
			MinAge:    minAge,
		}
	}
	if isDefaultBranchRef(ref, meta.DefaultBranch) {
		res, resolved, err := c.resolveReleases(ctx, owner, repo, normalizeBranchRef(ref, meta.DefaultBranch), cutoff, minAge)
		if err != nil {
			return Resolution{}, err
		}
		if resolved {
			return res, nil
		}
	}
	if isOlderOrEqualCutoff(meta.PushedAt, cutoff) {
		return Resolution{}, nil
	}

	return c.resolveRef(ctx, owner, repo, ref, meta.DefaultBranch, cutoff, minAge)
}

func (c *Client) doGet(ctx context.Context, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build github request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	req.Header.Set("User-Agent", userAgent)
	if c.tokenFunc != nil {
		if token := strings.TrimSpace(c.tokenFunc(ctx)); token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}

	resp, err := c.httpClient.Do(req) //nolint:gosec // Target URL is constructed from configured baseURL and validated same-origin pagination links.
	if err != nil {
		return nil, fmt.Errorf("request github metadata: %w", err)
	}
	return resp, nil
}

func (c *Client) fetchActivityPage(ctx context.Context, rawURL string) ([]activityEntry, string, error) {
	resp, err := c.doGet(ctx, rawURL)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, "", formatHTTPError(rawURL, resp.StatusCode)
	}

	var entries []activityEntry
	if err := decodeJSON(resp.Body, &entries); err != nil {
		return nil, "", fmt.Errorf("decode github activity response: %w", err)
	}
	nextURL, err := parseNextLink(resp.Header.Get("Link"), c.baseURL)
	if err != nil {
		return nil, "", err
	}
	return entries, nextURL, nil
}

func (c *Client) fetchReleasesPage(ctx context.Context, rawURL string) ([]releaseMeta, string, error) {
	resp, err := c.doGet(ctx, rawURL)
	if err != nil {
		return nil, "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, "", formatHTTPError(rawURL, resp.StatusCode)
	}

	var releases []releaseMeta
	if err := decodeJSON(resp.Body, &releases); err != nil {
		return nil, "", fmt.Errorf("decode github releases response: %w", err)
	}
	nextURL, err := parseNextLink(resp.Header.Get("Link"), c.baseURL)
	if err != nil {
		return nil, "", err
	}
	return releases, nextURL, nil
}

func (c *Client) fetchRepo(ctx context.Context, owner, repo string) (repoMeta, error) {
	endpoint := c.repoURL(owner, repo)
	resp, err := c.doGet(ctx, endpoint)
	if err != nil {
		return repoMeta{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return repoMeta{}, formatHTTPError(endpoint, resp.StatusCode)
	}

	var meta repoMeta
	if err := decodeJSON(resp.Body, &meta); err != nil {
		return repoMeta{}, fmt.Errorf("decode github repository metadata: %w", err)
	}
	return meta, nil
}

func (c *Client) headBranchExists(ctx context.Context, owner, repo, ref string) (bool, error) {
	endpoint := c.repoURL(owner, repo) + "/git/ref/heads/" + escapeRefPath(ref)
	resp, err := c.doGet(ctx, endpoint)
	if err != nil {
		return false, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusOK {
		return true, nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	return false, formatHTTPError(endpoint, resp.StatusCode)
}

func (c *Client) releaseResolution(
	ctx context.Context,
	owner, repo string,
	selected, latest releaseMeta,
) (Resolution, bool, error) {
	commit, err := c.resolveReleaseCommit(ctx, owner, repo, selected)
	if err != nil {
		return Resolution{}, false, err
	}
	res := Resolution{
		Commit:         commit,
		LatestCommit:   commit,
		LatestPushedAt: releaseTimestamp(selected),
	}
	if !releaseTimestamp(latest).After(releaseTimestamp(selected)) {
		return res, true, nil
	}
	latestCommit, err := c.resolveReleaseCommit(ctx, owner, repo, latest)
	if err != nil {
		return Resolution{}, false, err
	}
	res.LatestCommit = latestCommit
	res.LatestPushedAt = releaseTimestamp(latest)
	res.Delayed = true
	return res, true, nil
}

func (c *Client) repoURL(owner, repo string) string {
	return c.baseURL + "/repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo)
}

func (c *Client) resolveAmbiguousRef(
	ctx context.Context,
	owner, repo, ref string,
	cutoff time.Time,
	minAge time.Duration,
) (Resolution, error) {
	isBranch, err := c.headBranchExists(ctx, owner, repo, ref)
	if err != nil {
		return Resolution{}, err
	}
	if isBranch {
		return c.resolveBranchActivity(ctx, owner, repo, "refs/heads/"+ref, cutoff, minAge)
	}
	return c.resolveTagRelease(ctx, owner, repo, ref, cutoff, minAge)
}

func (c *Client) resolveBranchActivity(
	ctx context.Context,
	owner, repo, branchRef string,
	cutoff time.Time,
	minAge time.Duration,
) (Resolution, error) {
	nextURL := c.repoURL(owner, repo) + "/activity?ref=" + url.QueryEscape(branchRef) + "&per_page=100"
	var state activityScan

	for range maxActivityPages {
		entries, next, err := c.fetchActivityPage(ctx, nextURL)
		if err != nil {
			return Resolution{}, err
		}
		reachedCutoff := scanActivityEntries(entries, cutoff, &state)
		if reachedCutoff {
			return finalizeActivityScan(owner, repo, branchRef, minAge, state)
		}
		if next == "" {
			return finalizeActivityScan(owner, repo, branchRef, minAge, state)
		}
		nextURL = next
	}

	return Resolution{}, &ActivityPageLimitError{
		Owner:          owner,
		Repo:           repo,
		Ref:            branchRef,
		Pages:          maxActivityPages,
		LatestCommit:   state.newestAfter,
		LatestPushedAt: state.newestTimestamp,
		MinAge:         minAge,
	}
}

func (c *Client) resolveRef(
	ctx context.Context,
	owner, repo, ref, defaultBranch string,
	cutoff time.Time,
	minAge time.Duration,
) (Resolution, error) {
	if ref == "" {
		if defaultBranch == "" {
			return Resolution{}, fmt.Errorf("github repository %s/%s missing default_branch", owner, repo)
		}
		return c.resolveBranchActivity(ctx, owner, repo, "refs/heads/"+defaultBranch, cutoff, minAge)
	}
	if strings.HasPrefix(ref, "refs/heads/") {
		return c.resolveBranchActivity(ctx, owner, repo, ref, cutoff, minAge)
	}
	if tag, ok := strings.CutPrefix(ref, "refs/tags/"); ok {
		return c.resolveTagRelease(ctx, owner, repo, tag, cutoff, minAge)
	}
	if isFullCommitSHA(ref) {
		return Resolution{}, &UnverifiedRefError{
			Owner:  owner,
			Repo:   repo,
			Ref:    ref,
			Reason: "pinned commit SHA cannot be verified against server-side push timestamps",
		}
	}
	return c.resolveAmbiguousRef(ctx, owner, repo, ref, cutoff, minAge)
}

func (c *Client) resolveReleaseCommit(ctx context.Context, owner, repo string, rel releaseMeta) (string, error) {
	if isFullCommitSHA(rel.TargetCommitish) {
		return rel.TargetCommitish, nil
	}
	if rel.TagName == "" {
		return "", fmt.Errorf("github release for %s/%s missing tag_name", owner, repo)
	}
	endpoint := c.repoURL(owner, repo) + "/commits/" + url.PathEscape(rel.TagName)
	resp, err := c.doGet(ctx, endpoint)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", formatHTTPError(endpoint, resp.StatusCode)
	}
	var meta commitMeta
	if err := decodeJSON(resp.Body, &meta); err != nil {
		return "", fmt.Errorf("decode github commit response: %w", err)
	}
	if meta.SHA == "" {
		return "", fmt.Errorf("github commit %s for %s/%s missing sha", rel.TagName, owner, repo)
	}
	return meta.SHA, nil
}

func (c *Client) resolveReleases(
	ctx context.Context,
	owner, repo, branchRef string,
	cutoff time.Time,
	minAge time.Duration,
) (Resolution, bool, error) {
	nextURL := c.repoURL(owner, repo) + "/releases?per_page=100"
	var scan releaseScan
	for pages := 1; ; pages++ {
		next, err := c.scanReleasePage(ctx, nextURL, owner, repo, cutoff, &scan)
		if err != nil {
			return Resolution{}, false, err
		}
		if scan.hasSelected {
			return c.releaseResolution(ctx, owner, repo, scan.selected, scan.latest)
		}
		if next == "" {
			return finishReleaseScan(owner, repo, branchRef, minAge, scan)
		}
		if pages >= maxReleasePages {
			return pageLimitedReleaseScan(owner, repo, minAge, pages, scan)
		}
		nextURL = next
	}
}

func (c *Client) resolveTagRelease(
	ctx context.Context,
	owner, repo, tag string,
	cutoff time.Time,
	minAge time.Duration,
) (Resolution, error) {
	endpoint := c.repoURL(owner, repo) + "/releases/tags/" + url.PathEscape(tag)
	resp, err := c.doGet(ctx, endpoint)
	if err != nil {
		return Resolution{}, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotFound {
		return Resolution{}, &UnverifiedRefError{
			Owner:  owner,
			Repo:   repo,
			Ref:    tag,
			Reason: "tag has no GitHub Release published_at timestamp",
		}
	}
	if resp.StatusCode != http.StatusOK {
		return Resolution{}, formatHTTPError(endpoint, resp.StatusCode)
	}

	var rel releaseMeta
	if err := decodeJSON(resp.Body, &rel); err != nil {
		return Resolution{}, fmt.Errorf("decode github release metadata: %w", err)
	}
	ts := releaseTimestamp(rel)
	if ts.IsZero() {
		return Resolution{}, &UnverifiedRefError{
			Owner:  owner,
			Repo:   repo,
			Ref:    tag,
			Reason: "GitHub Release has no published_at or created_at timestamp",
		}
	}
	if ts.After(cutoff) {
		return Resolution{}, &NoEligibleCommitError{
			Owner:          owner,
			Repo:           repo,
			Ref:            tag,
			LatestPushedAt: ts,
			MinAge:         minAge,
		}
	}
	return Resolution{}, nil
}

func (c *Client) scanReleasePage(
	ctx context.Context,
	rawURL, owner, repo string,
	cutoff time.Time,
	scan *releaseScan,
) (string, error) {
	releases, next, err := c.fetchReleasesPage(ctx, rawURL)
	if err != nil {
		return "", err
	}
	stable, err := stableReleases(releases, owner, repo)
	if err != nil {
		return "", err
	}
	scan.observe(stable, cutoff)
	return next, nil
}

// NewClient constructs a GitHub metadata Client with sensible defaults.
func NewClient(opts ...Option) *Client {
	c := &Client{
		baseURL: DefaultBaseURL,
		httpClient: &http.Client{
			Timeout: httpTimeout,
		},
		tokenFunc: gitauth.GitHubToken,
		now:       time.Now,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func stableReleases(releases []releaseMeta, owner, repo string) ([]releaseMeta, error) {
	stable := make([]releaseMeta, 0, len(releases))
	for _, rel := range releases {
		if !isPublishedStableRelease(rel) {
			continue
		}
		if releaseTimestamp(rel).IsZero() {
			return nil, &UnverifiedRefError{
				Owner:  owner,
				Repo:   repo,
				Ref:    rel.TagName,
				Reason: "GitHub Release has no published_at or created_at timestamp",
			}
		}
		stable = append(stable, rel)
	}
	return stable, nil
}

func isPublishedStableRelease(rel releaseMeta) bool {
	if rel.Draft {
		return false
	}
	return !rel.Prerelease
}

func finishReleaseScan(
	owner, repo, branchRef string,
	minAge time.Duration,
	scan releaseScan,
) (Resolution, bool, error) {
	if !scan.hasLatest {
		return Resolution{}, false, nil
	}
	return Resolution{}, true, &NoEligibleCommitError{
		Owner:          owner,
		Repo:           repo,
		Ref:            branchRef,
		LatestPushedAt: releaseTimestamp(scan.latest),
		MinAge:         minAge,
	}
}

func pageLimitedReleaseScan(
	owner, repo string,
	minAge time.Duration,
	pages int,
	scan releaseScan,
) (Resolution, bool, error) {
	if !scan.hasLatest {
		return Resolution{}, false, nil
	}
	return Resolution{}, true, &ReleasePageLimitError{
		Owner:  owner,
		Repo:   repo,
		Pages:  pages,
		MinAge: minAge,
	}
}

func isDefaultBranchRef(ref, defaultBranch string) bool {
	if defaultBranch == "" {
		return false
	}
	if ref == "" {
		return true
	}
	if ref == defaultBranch {
		return true
	}
	return ref == "refs/heads/"+defaultBranch
}

func normalizeBranchRef(ref, defaultBranch string) string {
	if strings.HasPrefix(ref, "refs/heads/") {
		return ref
	}
	if ref == "" {
		return "refs/heads/" + defaultBranch
	}
	return "refs/heads/" + ref
}

type repoMeta struct {
	CreatedAt     time.Time `json:"created_at"`
	PushedAt      time.Time `json:"pushed_at"`
	DefaultBranch string    `json:"default_branch"`
}

type activityEntry struct {
	Before       string    `json:"before"`
	After        string    `json:"after"`
	Timestamp    time.Time `json:"timestamp"`
	ActivityType string    `json:"activity_type"`
}

type releaseMeta struct {
	TagName         string    `json:"tag_name"`
	TargetCommitish string    `json:"target_commitish"`
	Draft           bool      `json:"draft"`
	Prerelease      bool      `json:"prerelease"`
	PublishedAt     time.Time `json:"published_at"`
	CreatedAt       time.Time `json:"created_at"`
}

func releaseTimestamp(rel releaseMeta) time.Time {
	if !rel.PublishedAt.IsZero() {
		return rel.PublishedAt
	}
	return rel.CreatedAt
}

type commitMeta struct {
	SHA string `json:"sha"`
}

type releaseScan struct {
	latest      releaseMeta
	hasLatest   bool
	selected    releaseMeta
	hasSelected bool
}

func (s *releaseScan) observe(stable []releaseMeta, cutoff time.Time) {
	if !s.hasLatest {
		if len(stable) == 0 {
			return
		}
		s.latest = stable[0]
		s.hasLatest = true
	}
	for _, rel := range stable {
		if s.hasSelected {
			return
		}
		if !releaseTimestamp(rel).After(cutoff) {
			s.selected = rel
			s.hasSelected = true
		}
	}
}

type activityScan struct {
	sawRecent       bool
	newestAfter     string
	newestTimestamp time.Time
	oldestBefore    string
}

func scanActivityEntries(entries []activityEntry, cutoff time.Time, state *activityScan) bool {
	for _, entry := range entries {
		if !entry.Timestamp.After(cutoff) {
			return true
		}
		if !state.sawRecent {
			state.newestAfter = entry.After
			state.newestTimestamp = entry.Timestamp
			state.sawRecent = true
		}
		state.oldestBefore = entry.Before
	}
	return false
}

func finalizeActivityScan(owner, repo, branchRef string, minAge time.Duration, state activityScan) (Resolution, error) {
	if !state.sawRecent {
		return Resolution{}, nil
	}
	if isMissingOrZeroSHA(state.oldestBefore) {
		return Resolution{}, &NoEligibleCommitError{
			Owner:          owner,
			Repo:           repo,
			Ref:            branchRef,
			LatestCommit:   state.newestAfter,
			LatestPushedAt: state.newestTimestamp,
			MinAge:         minAge,
		}
	}
	return Resolution{
		Commit:         state.oldestBefore,
		LatestCommit:   state.newestAfter,
		LatestPushedAt: state.newestTimestamp,
		Delayed:        true,
	}, nil
}

func isOlderOrEqualCutoff(pushedAt, cutoff time.Time) bool {
	if pushedAt.IsZero() {
		return false
	}
	return !pushedAt.After(cutoff)
}

func isMissingOrZeroSHA(sha string) bool {
	if sha == "" {
		return true
	}
	return sha == zeroSHA
}

func isFullCommitSHA(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := range len(s) {
		if !isHexDigit(s[i]) {
			return false
		}
	}
	return true
}

func isHexDigit(b byte) bool {
	if b >= '0' {
		if b <= '9' {
			return true
		}
	}
	if b >= 'a' {
		if b <= 'f' {
			return true
		}
	}
	if b >= 'A' {
		return b <= 'F'
	}
	return false
}

func escapeRefPath(ref string) string {
	parts := strings.Split(ref, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}

func decodeJSON(r io.Reader, dst any) error {
	limited := io.LimitReader(r, maxBodyBytes)
	data, err := io.ReadAll(limited)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func formatHTTPError(endpoint string, status int) error {
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("github API returned 401 Unauthorized for %s; check GITHUB_TOKEN or GH_TOKEN", endpoint)
	case http.StatusForbidden, http.StatusTooManyRequests:
		return fmt.Errorf("github API returned %d for %s (rate limited or forbidden); set GITHUB_TOKEN or GH_TOKEN", status, endpoint)
	case http.StatusNotFound:
		return fmt.Errorf("github API returned 404 Not Found for %s", endpoint)
	default:
		return fmt.Errorf("github API returned HTTP %d for %s", status, endpoint)
	}
}

func parseNextLink(header, baseURL string) (string, error) {
	if header == "" {
		return "", nil
	}
	rawNext := findNextLinkTarget(header)
	if rawNext == "" {
		return "", nil
	}
	return validateSameOrigin(rawNext, baseURL)
}

func findNextLinkTarget(header string) string {
	for part := range strings.SplitSeq(header, ",") {
		urlPart, rest, ok := strings.Cut(part, ";")
		if !ok {
			continue
		}
		if !strings.Contains(rest, `rel="next"`) {
			continue
		}
		trimmed := strings.TrimSpace(urlPart)
		trimmed = strings.TrimPrefix(trimmed, "<")
		trimmed = strings.TrimSuffix(trimmed, ">")
		return trimmed
	}
	return ""
}

func validateSameOrigin(rawNext, baseURL string) (string, error) {
	next, err := url.Parse(rawNext)
	if err != nil {
		return "", fmt.Errorf("parse github pagination link: %w", err)
	}
	base, err := url.Parse(baseURL)
	if err != nil {
		return "", fmt.Errorf("parse github base URL: %w", err)
	}
	if !strings.EqualFold(next.Scheme, base.Scheme) {
		return "", errors.New("github pagination link changed URL scheme")
	}
	if !strings.EqualFold(next.Host, base.Host) {
		return "", errors.New("github pagination link changed host")
	}
	return next.String(), nil
}
