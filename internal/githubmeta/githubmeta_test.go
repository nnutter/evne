package githubmeta_test

import (
	"context"
	json "encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/evne/internal/githubmeta"
)

func TestParseDurationAndFormatAge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input   string
		want    time.Duration
		wantErr bool
	}{
		{input: "0", want: 0},
		{input: "0d", want: 0},
		{input: "7d", want: 7 * 24 * time.Hour},
		{input: "24h", want: 24 * time.Hour},
		{input: "168h", want: 7 * 24 * time.Hour},
		{input: " 3d ", want: 3 * 24 * time.Hour},
		{input: "", wantErr: true},
		{input: "d", wantErr: true},
		{input: "-1d", wantErr: true},
		{input: "-2h", wantErr: true},
		{input: "abc", wantErr: true},
	}
	for _, tc := range tests {
		got, err := githubmeta.ParseDuration(tc.input)
		if tc.wantErr {
			require.Error(t, err, "input=%q", tc.input)
			continue
		}
		require.NoError(t, err, "input=%q", tc.input)
		assert.Equal(t, tc.want, got, "input=%q", tc.input)
	}

	assert.Equal(t, "7d", githubmeta.FormatAge(7*24*time.Hour))
	assert.Equal(t, "5h", githubmeta.FormatAge(5*time.Hour))
	assert.Equal(t, "12m", githubmeta.FormatAge(12*time.Minute))
	assert.Equal(t, "0s", githubmeta.FormatAge(0))
}

func TestResolveZeroMinAgeSkipsAPICalls(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	client := githubmeta.NewClient(githubmeta.WithBaseURL(srv.URL))
	res, err := client.Resolve(t.Context(), "owner", "repo", "", 0)
	require.NoError(t, err)
	assert.Equal(t, githubmeta.Resolution{}, res)
	assert.Zero(t, calls.Load())
}

func TestResolveRejectsRepoNewerThanMinAge(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/repos/evil/demo-kit", r.URL.Path)
		assert.Equal(t, "Bearer secret-tok", r.Header.Get("Authorization"))
		writeJSON(t, w, map[string]any{
			"created_at":     now.Add(-2 * 24 * time.Hour).Format(time.RFC3339),
			"pushed_at":      now.Add(-1 * time.Hour).Format(time.RFC3339),
			"default_branch": "main",
		})
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	_, err := client.Resolve(t.Context(), "evil", "demo-kit", "", 7*24*time.Hour)
	var tooNew *githubmeta.RepoTooNewError
	require.ErrorAs(t, err, &tooNew)
	assert.Contains(t, err.Error(), "created 2d ago")
	assert.Contains(t, err.Error(), "7d")
}

func TestResolveFastPathWhenRepoPushedBeforeCutoff(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-365 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-10 * 24 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			writeJSON(t, w, []map[string]any{})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	res, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
	require.NoError(t, err)
	assert.False(t, res.Delayed)
	assert.Empty(t, res.Commit)
	assert.Equal(t, int32(2), calls.Load())
}

const (
	testSHAOld = "1111111111111111111111111111111111111111"
	testSHAMid = "2222222222222222222222222222222222222222"
	testSHANew = "3333333333333333333333333333333333333333"
)

func TestResolveDefaultBranchPrefersPublishedStableReleases(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var activityCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-1 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			writeJSON(t, w, []map[string]any{
				{"tag_name": "v3.0.0", "target_commitish": testSHANew, "published_at": now.Add(-24 * time.Hour).Format(time.RFC3339)},
				{"tag_name": "canary.2", "target_commitish": "main", "prerelease": true, "published_at": now.Add(-2 * time.Hour).Format(time.RFC3339)},
				{"tag_name": "v2.0.0", "target_commitish": testSHAMid, "published_at": now.Add(-8 * 24 * time.Hour).Format(time.RFC3339)},
				{"tag_name": "v1.0.0", "target_commitish": testSHAOld, "published_at": now.Add(-30 * 24 * time.Hour).Format(time.RFC3339)},
			})
		case "/repos/good/skills/activity":
			activityCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	res, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
	require.NoError(t, err)
	assert.True(t, res.Delayed)
	assert.Equal(t, testSHAMid, res.Commit)
	assert.Equal(t, testSHANew, res.LatestCommit)
	assert.Equal(t, now.Add(-24*time.Hour), res.LatestPushedAt)
	assert.Zero(t, activityCalls.Load())
}

func TestResolveDefaultBranchReleaseResolvesCommitByTag(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-1 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			writeJSON(t, w, []map[string]any{
				{"tag_name": "v1.0.0", "target_commitish": "main", "published_at": now.Add(-8 * 24 * time.Hour).Format(time.RFC3339)},
			})
		case "/repos/good/skills/commits/v1.0.0":
			writeJSON(t, w, map[string]any{"sha": testSHAOld})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	res, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
	require.NoError(t, err)
	assert.False(t, res.Delayed)
	assert.Equal(t, testSHAOld, res.Commit)
	assert.Equal(t, now.Add(-8*24*time.Hour), res.LatestPushedAt)
}

func TestResolveDefaultBranchReleaseWithoutEligibleReleaseBlocks(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-1 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			writeJSON(t, w, []map[string]any{
				{"tag_name": "v2.0.0", "target_commitish": testSHANew, "published_at": now.Add(-24 * time.Hour).Format(time.RFC3339)},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	_, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
	var noEligible *githubmeta.NoEligibleCommitError
	require.ErrorAs(t, err, &noEligible)
	assert.True(t, githubmeta.IsMinAgeBlocked(err))
}

func TestResolveDefaultBranchWithoutStableReleasesFallsBackToActivity(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var activityCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-1 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			writeJSON(t, w, []map[string]any{
				{"tag_name": "canary", "target_commitish": "main", "prerelease": true, "published_at": now.Add(-1 * time.Hour).Format(time.RFC3339)},
				{"tag_name": "draft", "target_commitish": testSHANew, "draft": true, "published_at": now.Add(-2 * time.Hour).Format(time.RFC3339)},
			})
		case "/repos/good/skills/activity":
			activityCalls.Add(1)
			writeJSON(t, w, []map[string]any{
				{"before": testSHAMid, "after": testSHANew, "timestamp": now.Add(-2 * time.Hour).Format(time.RFC3339), "activity_type": "push"},
				{"before": testSHAOld, "after": testSHAMid, "timestamp": now.Add(-8 * 24 * time.Hour).Format(time.RFC3339), "activity_type": "push"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	res, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
	require.NoError(t, err)
	assert.Equal(t, int32(1), activityCalls.Load())
	assert.True(t, res.Delayed)
	assert.Equal(t, testSHAMid, res.Commit)
}

func TestResolveReleaseListFollowsPagination(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-1 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			if r.URL.Query().Get("after") == "page2" {
				writeJSON(t, w, []map[string]any{
					{"tag_name": "v1.0.0", "target_commitish": testSHAOld, "published_at": now.Add(-8 * 24 * time.Hour).Format(time.RFC3339)},
				})
				return
			}
			w.Header().Set("Link", `<`+srv.URL+`/repos/good/skills/releases?after=page2>; rel="next"`)
			writeJSON(t, w, []map[string]any{
				{"tag_name": "v2.0.0", "target_commitish": testSHANew, "published_at": now.Add(-24 * time.Hour).Format(time.RFC3339)},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	res, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
	require.NoError(t, err)
	assert.True(t, res.Delayed)
	assert.Equal(t, testSHAOld, res.Commit)
	assert.Equal(t, testSHANew, res.LatestCommit)
}

func TestResolveReleaseListFailsClosedAtPageCap(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-1 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			w.Header().Set("Link", `<`+srv.URL+`/repos/good/skills/releases?after=next>; rel="next"`)
			writeJSON(t, w, []map[string]any{
				{"tag_name": "v2.0.0", "target_commitish": testSHANew, "published_at": now.Add(-24 * time.Hour).Format(time.RFC3339)},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	_, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
	var pageLimit *githubmeta.ReleasePageLimitError
	require.ErrorAs(t, err, &pageLimit)
	require.NotNil(t, pageLimit)
	assert.Equal(t, 10, pageLimit.Pages)
	assert.True(t, githubmeta.IsMinAgeBlocked(err))
}

func TestResolveBranchActivityDelaysRecentPushesAndForcePushes(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-2 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			writeJSON(t, w, []map[string]any{})
		case "/repos/good/skills/activity":
			assert.Equal(t, "refs/heads/main", r.URL.Query().Get("ref"))
			writeJSON(t, w, []map[string]any{
				{"before": testSHAMid, "after": testSHANew, "timestamp": now.Add(-2 * time.Hour).Format(time.RFC3339), "activity_type": "force_push"},
				{"before": testSHAOld, "after": testSHAMid, "timestamp": now.Add(-3 * 24 * time.Hour).Format(time.RFC3339), "activity_type": "push"},
				{"before": zeroHashForTest, "after": testSHAOld, "timestamp": now.Add(-12 * 24 * time.Hour).Format(time.RFC3339), "activity_type": "branch_creation"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	res, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
	require.NoError(t, err)
	assert.True(t, res.Delayed)
	assert.Equal(t, testSHAOld, res.Commit)
	assert.Equal(t, testSHANew, res.LatestCommit)
	assert.Equal(t, now.Add(-2*time.Hour), res.LatestPushedAt)
}

func TestResolveBranchActivityAllowsTipWhenOtherBranchPushed(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-2 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			writeJSON(t, w, []map[string]any{})
		case "/repos/good/skills/activity":
			writeJSON(t, w, []map[string]any{
				{"before": testSHAOld, "after": testSHAMid, "timestamp": now.Add(-10 * 24 * time.Hour).Format(time.RFC3339), "activity_type": "push"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	res, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
	require.NoError(t, err)
	assert.False(t, res.Delayed)
	assert.Empty(t, res.Commit)
}

func TestResolveBranchActivityFailsClosedForNewBranch(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-2 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/git/ref/heads/feature":
			writeJSON(t, w, map[string]any{"ref": "refs/heads/feature"})
		case "/repos/good/skills/activity":
			writeJSON(t, w, []map[string]any{
				{"before": zeroHashForTest, "after": testSHANew, "timestamp": now.Add(-2 * 24 * time.Hour).Format(time.RFC3339), "activity_type": "branch_creation"},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	_, err := client.Resolve(t.Context(), "good", "skills", "feature", 7*24*time.Hour)
	var noEligible *githubmeta.NoEligibleCommitError
	require.ErrorAs(t, err, &noEligible)
}

func TestResolveActivityFollowsSameOriginPagination(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-1 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			writeJSON(t, w, []map[string]any{})
		case "/repos/good/skills/activity":
			if r.URL.Query().Get("after") == "page2" {
				writeJSON(t, w, []map[string]any{
					{"before": testSHAOld, "after": testSHAMid, "timestamp": now.Add(-3 * 24 * time.Hour).Format(time.RFC3339)},
					{"before": zeroHashForTest, "after": testSHAOld, "timestamp": now.Add(-12 * 24 * time.Hour).Format(time.RFC3339)},
				})
				return
			}
			w.Header().Set("Link", `<`+srv.URL+`/repos/good/skills/activity?ref=refs%2Fheads%2Fmain&after=page2>; rel="next"`)
			writeJSON(t, w, []map[string]any{
				{"before": testSHAMid, "after": testSHANew, "timestamp": now.Add(-1 * time.Hour).Format(time.RFC3339)},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	res, err := client.Resolve(t.Context(), "good", "skills", "refs/heads/main", 7*24*time.Hour)
	require.NoError(t, err)
	assert.True(t, res.Delayed)
	assert.Equal(t, testSHAOld, res.Commit)
	assert.Equal(t, testSHANew, res.LatestCommit)
}

func TestResolveActivityRejectsCrossOriginLink(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-1 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			writeJSON(t, w, []map[string]any{})
		case "/repos/good/skills/activity":
			w.Header().Set("Link", `<https://evil.example/activity?after=2>; rel="next"`)
			writeJSON(t, w, []map[string]any{
				{"before": testSHAMid, "after": testSHANew, "timestamp": now.Add(-1 * time.Hour).Format(time.RFC3339)},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	_, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
	require.ErrorContains(t, err, "pagination link")
}

func TestResolveActivityFailsClosedAtPageCap(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-1 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases":
			writeJSON(t, w, []map[string]any{})
		case "/repos/good/skills/activity":
			w.Header().Set("Link", `<`+srv.URL+`/repos/good/skills/activity?after=next>; rel="next"`)
			writeJSON(t, w, []map[string]any{
				{"before": testSHAMid, "after": testSHANew, "timestamp": now.Add(-1 * time.Hour).Format(time.RFC3339)},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)
	_, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
	var pageLimit *githubmeta.ActivityPageLimitError
	require.ErrorAs(t, err, &pageLimit)
	require.NotNil(t, pageLimit)
	assert.Equal(t, 10, pageLimit.Pages)
	assert.Equal(t, testSHANew, pageLimit.LatestCommit)
	assert.Equal(t, now.Add(-1*time.Hour), pageLimit.LatestPushedAt)
	require.ErrorContains(t, err, "exceeded")
}

func TestResolveTagsAndCommitSHAs(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/good/skills":
			writeJSON(t, w, map[string]any{
				"created_at":     now.Add(-90 * 24 * time.Hour).Format(time.RFC3339),
				"pushed_at":      now.Add(-1 * time.Hour).Format(time.RFC3339),
				"default_branch": "main",
			})
		case "/repos/good/skills/releases/tags/v1.0.0":
			writeJSON(t, w, map[string]any{
				"published_at": now.Add(-14 * 24 * time.Hour).Format(time.RFC3339),
			})
		case "/repos/good/skills/releases/tags/v2.0.0":
			writeJSON(t, w, map[string]any{
				"published_at": now.Add(-2 * 24 * time.Hour).Format(time.RFC3339),
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	client := newTestClient(srv.URL, now)

	// Old release is allowed.
	res, err := client.Resolve(t.Context(), "good", "skills", "v1.0.0", 7*24*time.Hour)
	require.NoError(t, err)
	assert.False(t, res.Delayed)

	// Recent release is rejected.
	_, err = client.Resolve(t.Context(), "good", "skills", "refs/tags/v2.0.0", 7*24*time.Hour)
	var noEligible *githubmeta.NoEligibleCommitError
	require.ErrorAs(t, err, &noEligible)

	// Unreleased tag fails closed.
	_, err = client.Resolve(t.Context(), "good", "skills", "v3.0.0", 7*24*time.Hour)
	var unverified *githubmeta.UnverifiedRefError
	require.ErrorAs(t, err, &unverified)

	// Pinned commit SHA fails closed when recent push occurred.
	_, err = client.Resolve(t.Context(), "good", "skills", strings.Repeat("a", 40), 7*24*time.Hour)
	require.ErrorAs(t, err, &unverified)
}

func TestResolveSurfacesRateLimitAndAuthErrors(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		status int
		want   string
	}{
		{status: http.StatusUnauthorized, want: "401"},
		{status: http.StatusForbidden, want: "GITHUB_TOKEN"},
		{status: http.StatusTooManyRequests, want: "429"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
		}))
		t.Cleanup(srv.Close)

		client := newTestClient(srv.URL, now)
		_, err := client.Resolve(t.Context(), "good", "skills", "", 7*24*time.Hour)
		require.ErrorContains(t, err, tc.want)
	}
}

const zeroHashForTest = "0000000000000000000000000000000000000000"

func newTestClient(baseURL string, now time.Time) *githubmeta.Client {
	return githubmeta.NewClient(
		githubmeta.WithBaseURL(baseURL),
		githubmeta.WithNow(func() time.Time { return now }),
		githubmeta.WithTokenFunc(func(context.Context) string { return "secret-tok" }),
	)
}

func writeJSON(t *testing.T, w http.ResponseWriter, v any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	data, err := json.Marshal(v)
	require.NoError(t, err)
	_, err = w.Write(data)
	require.NoError(t, err)
}
