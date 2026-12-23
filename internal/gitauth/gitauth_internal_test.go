package gitauth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"testing"

	xhttp "github.com/go-git/go-git/v6/plumbing/transport/http"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHTTPCredentialsPreferEnvOverGitCredentialFill(t *testing.T) {
	t.Parallel()

	fillerCalled := false
	creds := xhttp.Chain(
		envGitHubCredentials(func(key string) string {
			if key == "GH_TOKEN" {
				return "env-secret-token"
			}
			return ""
		}),
		gitCredentialFill(func(_ context.Context, _ string) (string, error) {
			fillerCalled = true
			return "username=git-user\npassword=git-pass\n", nil
		}),
	)

	origin, err := url.Parse("https://github.com")
	require.NoError(t, err)

	cred, err := creds(t.Context(), &xhttp.CredentialRequest{
		TargetOrigin: origin,
		TargetPath:   "/nnutter/skills.git",
	})
	require.NoError(t, err)
	require.NotNil(t, cred)
	assert.False(t, fillerCalled)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://github.com/nnutter/skills.git", nil)
	require.NoError(t, err)
	require.NoError(t, cred.Authorizer(req))

	user, pass, ok := req.BasicAuth()
	assert.True(t, ok)
	assert.Equal(t, githubTokenUsername, user)
	assert.Equal(t, "env-secret-token", pass)
}

func TestHTTPCredentialsFallbackToGitCredentialFillAndScopeGitHubToken(t *testing.T) {
	t.Parallel()

	var capturedInput string
	creds := xhttp.Chain(
		envGitHubCredentials(func(key string) string {
			if key == "GITHUB_TOKEN" {
				return "gh-only-token"
			}
			return ""
		}),
		gitCredentialFill(func(_ context.Context, input string) (string, error) {
			capturedInput = input
			return "protocol=https\nhost=gitlab.example.com\nusername=alice\npassword=gitlab-secret\n", nil
		}),
	)

	origin, err := url.Parse("https://gitlab.example.com")
	require.NoError(t, err)

	cred, err := creds(t.Context(), &xhttp.CredentialRequest{
		TargetOrigin: origin,
		TargetPath:   "/team/skills.git",
	})
	require.NoError(t, err)
	require.NotNil(t, cred)
	assert.Equal(t, "protocol=https\nhost=gitlab.example.com\npath=team/skills.git\n\n", capturedInput)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://gitlab.example.com/team/skills.git", nil)
	require.NoError(t, err)
	require.NoError(t, cred.Authorizer(req))

	user, pass, ok := req.BasicAuth()
	assert.True(t, ok)
	assert.Equal(t, "alice", user)
	assert.Equal(t, "gitlab-secret", pass)
}

func TestGitCredentialFillDeclinesOnError(t *testing.T) {
	t.Parallel()

	creds := gitCredentialFill(func(_ context.Context, _ string) (string, error) {
		return "", errors.New("no helper")
	})

	origin, err := url.Parse("https://github.com")
	require.NoError(t, err)

	cred, err := creds(t.Context(), &xhttp.CredentialRequest{
		TargetOrigin: origin,
		TargetPath:   "/nnutter/skills.git",
	})
	require.NoError(t, err)
	assert.Nil(t, cred)
}

func TestResolveGitHubToken(t *testing.T) {
	t.Parallel()

	t.Run("prefers GITHUB_TOKEN over GH_TOKEN and git credential fill", func(t *testing.T) {
		t.Parallel()

		fillerCalled := false
		token := resolveGitHubToken(
			t.Context(),
			func(key string) string {
				if key == "GITHUB_TOKEN" {
					return "gh-token-primary"
				}
				if key == "GH_TOKEN" {
					return "gh-token-secondary"
				}
				return ""
			},
			func(_ context.Context, _ string) (string, error) {
				fillerCalled = true
				return "password=helper-token\n", nil
			},
		)
		assert.Equal(t, "gh-token-primary", token)
		assert.False(t, fillerCalled)
	})

	t.Run("falls back to git credential fill password", func(t *testing.T) {
		t.Parallel()

		var captured string
		token := resolveGitHubToken(
			t.Context(),
			func(string) string { return "" },
			func(_ context.Context, input string) (string, error) {
				captured = input
				return "protocol=https\nhost=github.com\nusername=x-access-token\npassword=helper-secret\n", nil
			},
		)
		assert.Equal(t, "protocol=https\nhost=github.com\n\n", captured)
		assert.Equal(t, "helper-secret", token)
	})

	t.Run("prefers bearer credential over password", func(t *testing.T) {
		t.Parallel()

		token := resolveGitHubToken(
			t.Context(),
			func(string) string { return "" },
			func(_ context.Context, _ string) (string, error) {
				return "authtype=Bearer\ncredential=bearer-secret\npassword=ignored\n", nil
			},
		)
		assert.Equal(t, "bearer-secret", token)
	})

	t.Run("returns empty string on helper error", func(t *testing.T) {
		t.Parallel()

		token := resolveGitHubToken(
			t.Context(),
			func(string) string { return "" },
			func(_ context.Context, _ string) (string, error) {
				return "", errors.New("no helper")
			},
		)
		assert.Empty(t, token)
	})
}
