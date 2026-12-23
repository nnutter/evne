package gitfetch

import (
	"net/url"
	"os"

	"github.com/go-git/go-git/v6/plumbing/client"
	xssh "github.com/go-git/go-git/v6/plumbing/transport/ssh"

	"github.com/nnutter/evne/internal/gitauth"
)

func newClient(parsedURL *url.URL) *client.Client {
	opts := []client.Option{
		client.WithProxyEnvironment(),
		client.WithHTTPCredentials(gitauth.DefaultHTTPCredentials()),
	}
	if auth := resolveSSHAuth(parsedURL); auth != nil {
		opts = append(opts, client.WithSSHAuth(auth))
	}
	return client.New(opts...)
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
