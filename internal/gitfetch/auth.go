package gitfetch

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

	"github.com/go-git/go-git/v6/plumbing/client"
	xhttp "github.com/go-git/go-git/v6/plumbing/transport/http"
	xssh "github.com/go-git/go-git/v6/plumbing/transport/ssh"
)

const githubTokenUsername = "x-access-token"

func newClient(parsedURL *url.URL) *client.Client {
	opts := []client.Option{
		client.WithProxyEnvironment(),
		client.WithHTTPCredentials(defaultHTTPCredentials()),
	}
	if auth := resolveSSHAuth(parsedURL); auth != nil {
		opts = append(opts, client.WithSSHAuth(auth))
	}
	return client.New(opts...)
}

func defaultHTTPCredentials() xhttp.CredentialsFunc {
	return xhttp.Chain(
		envGitHubCredentials(os.Getenv),
		gitCredentialFill(runGitCredentialFill),
	)
}

func envGitHubCredentials(getenv func(string) string) xhttp.CredentialsFunc {
	return func(_ context.Context, req *xhttp.CredentialRequest) (*xhttp.Credential, error) {
		if !isGitHubOrigin(req.TargetOrigin) {
			return nil, nil
		}
		token := cmp.Or(
			strings.TrimSpace(getenv("GITHUB_TOKEN")),
			strings.TrimSpace(getenv("GH_TOKEN")),
		)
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

type credentialFiller func(ctx context.Context, input string) (string, error)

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

func parseCredentialOutput(r io.Reader) *xhttp.Credential {
	var username, password, authType, credential string
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		key, value, ok := strings.Cut(scanner.Text(), "=")
		if !ok {
			continue
		}
		switch key {
		case "username":
			username = value
		case "password":
			password = value
		case "authtype":
			authType = value
		case "credential":
			credential = value
		}
	}

	if strings.EqualFold(authType, "bearer") {
		if credential != "" {
			auth := &xhttp.TokenAuth{Token: credential}
			return &xhttp.Credential{Authorizer: auth.Authorizer}
		}
	}
	if password == "" {
		return nil
	}
	auth := &xhttp.BasicAuth{
		Username: username,
		Password: password,
	}
	return &xhttp.Credential{Authorizer: auth.Authorizer}
}

func resolveSSHAuth(parsedURL *url.URL) client.SSHAuth {
	if parsedURL == nil {
		return nil
	}
	if parsedURL.Scheme != "ssh" {
		return nil
	}
	if os.Getenv("SSH_AUTH_SOCK") == "" {
		return nil
	}
	user := xssh.DefaultUsername
	if parsedURL.User != nil {
		if name := parsedURL.User.Username(); name != "" {
			user = name
		}
	}
	auth, err := xssh.NewSSHAgentAuth(user)
	if err != nil {
		return nil
	}
	return auth
}
