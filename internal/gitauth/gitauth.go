// Package gitauth resolves HTTP credentials and GitHub tokens from the
// environment and git credential helpers.
package gitauth

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"io"
	"net/url"
	"os"
	"os/exec"
	"strings"

	xhttp "github.com/go-git/go-git/v6/plumbing/transport/http"
)

const githubTokenUsername = "x-access-token"

type credentialFiller func(ctx context.Context, input string) (string, error)

// DefaultHTTPCredentials returns a chained HTTP credential resolver that checks
// GITHUB_TOKEN/GH_TOKEN for github.com origins before falling back to
// `git credential fill`.
func DefaultHTTPCredentials() xhttp.CredentialsFunc {
	return xhttp.Chain(
		envGitHubCredentials(os.Getenv),
		gitCredentialFill(runGitCredentialFill),
	)
}

// GitHubToken resolves a GitHub API token from GITHUB_TOKEN, GH_TOKEN, or
// `git credential fill`, returning an empty string when unavailable.
func GitHubToken(ctx context.Context) string {
	return resolveGitHubToken(ctx, os.Getenv, runGitCredentialFill)
}

func resolveGitHubToken(ctx context.Context, getenv func(string) string, fill credentialFiller) string {
	if token := envGitHubToken(getenv); token != "" {
		return token
	}
	output, err := fill(ctx, "protocol=https\nhost=github.com\n\n")
	if err != nil {
		return ""
	}
	return extractToken(strings.NewReader(output))
}

func envGitHubToken(getenv func(string) string) string {
	return cmp.Or(
		strings.TrimSpace(getenv("GITHUB_TOKEN")),
		strings.TrimSpace(getenv("GH_TOKEN")),
	)
}

func envGitHubCredentials(getenv func(string) string) xhttp.CredentialsFunc {
	return func(_ context.Context, req *xhttp.CredentialRequest) (*xhttp.Credential, error) {
		if !isGitHubOrigin(req.TargetOrigin) {
			return nil, nil
		}
		token := envGitHubToken(getenv)
		if token == "" {
			return nil, nil
		}
		auth := &xhttp.BasicAuth{
			Username: githubTokenUsername,
			Password: token,
		}
		return &xhttp.Credential{Authorizer: auth.Authorizer}, nil
	}
}

func isGitHubOrigin(origin *url.URL) bool {
	if origin == nil {
		return false
	}
	host := strings.ToLower(origin.Hostname())
	switch host {
	case "github.com", "www.github.com":
		return true
	default:
		return false
	}
}

func gitCredentialFill(fill credentialFiller) xhttp.CredentialsFunc {
	return func(ctx context.Context, req *xhttp.CredentialRequest) (*xhttp.Credential, error) {
		input, ok := buildCredentialInput(req)
		if !ok {
			return nil, nil
		}
		output, err := fill(ctx, input)
		if err != nil {
			// Decline when git or a credential helper is unavailable so public
			// repositories still work unauthenticated.
			return nil, nil
		}
		return parseCredentialOutput(strings.NewReader(output)), nil
	}
}

func buildCredentialInput(req *xhttp.CredentialRequest) (string, bool) {
	if req.TargetOrigin == nil {
		return "", false
	}
	protocol := req.TargetOrigin.Scheme
	host := req.TargetOrigin.Host
	if !isSafeCredentialField(protocol) {
		return "", false
	}
	if !isSafeCredentialField(host) {
		return "", false
	}

	var b strings.Builder
	b.WriteString("protocol=")
	b.WriteString(protocol)
	b.WriteByte('\n')
	b.WriteString("host=")
	b.WriteString(host)
	b.WriteByte('\n')

	if path, ok := unescapeCredentialPath(req.TargetPath); ok {
		b.WriteString("path=")
		b.WriteString(path)
		b.WriteByte('\n')
	}
	b.WriteByte('\n')
	return b.String(), true
}

func unescapeCredentialPath(rawPath string) (string, bool) {
	trimmed := strings.TrimPrefix(rawPath, "/")
	if trimmed == "" {
		return "", false
	}
	decoded, err := url.PathUnescape(trimmed)
	if err != nil {
		return "", false
	}
	if !isSafeCredentialField(decoded) {
		return "", false
	}
	return decoded, true
}

func isSafeCredentialField(s string) bool {
	if s == "" {
		return false
	}
	return !strings.ContainsAny(s, "\r\n\x00")
}

func runGitCredentialFill(ctx context.Context, input string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", "credential", "fill")
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	cmd.Stdin = strings.NewReader(input)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return stdout.String(), nil
}

type parsedCredential struct {
	username   string
	password   string
	authType   string
	credential string
}

func readCredentialFields(r io.Reader) parsedCredential {
	var parsed parsedCredential
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), "=")
		if !ok {
			continue
		}
		switch key {
		case "username":
			parsed.username = value
		case "password":
			parsed.password = value
		case "authtype":
			parsed.authType = value
		case "credential":
			parsed.credential = value
		}
	}
	return parsed
}

func extractToken(r io.Reader) string {
	parsed := readCredentialFields(r)
	if isBearerCredential(parsed) {
		return parsed.credential
	}
	return parsed.password
}

func isBearerCredential(parsed parsedCredential) bool {
	if !strings.EqualFold(parsed.authType, "bearer") {
		return false
	}
	return parsed.credential != ""
}

func parseCredentialOutput(r io.Reader) *xhttp.Credential {
	parsed := readCredentialFields(r)
	if isBearerCredential(parsed) {
		auth := &xhttp.TokenAuth{Token: parsed.credential}
		return &xhttp.Credential{Authorizer: auth.Authorizer}
	}
	if parsed.password == "" {
		return nil
	}
	auth := &xhttp.BasicAuth{
		Username: parsed.username,
		Password: parsed.password,
	}
	return &xhttp.Credential{Authorizer: auth.Authorizer}
}
