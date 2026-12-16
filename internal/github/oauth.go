package github

import (
	"context"

	"golang.org/x/oauth2"
	ghoauth "golang.org/x/oauth2/github"
)

// Scopes requested to the user: repo (read) and read:org. GitHub has no
// read-only "repo" scope; RepoAtlas never writes (see docs/DECISIONS.md).
var Scopes = []string{"repo", "read:org"}

// OAuth is the GitHub OAuth app configuration.
type OAuth struct{ cfg *oauth2.Config }

// NewOAuth returns nil when the OAuth app is not configured.
func NewOAuth(clientID, clientSecret, redirectURL string) *OAuth {
	if clientID == "" || clientSecret == "" {
		return nil
	}
	return &OAuth{cfg: &oauth2.Config{ClientID: clientID, ClientSecret: clientSecret, RedirectURL: redirectURL, Scopes: Scopes, Endpoint: ghoauth.Endpoint}}
}

// AuthURL is where the user is sent to authorize the app.
func (o *OAuth) AuthURL(state string) string { return o.cfg.AuthCodeURL(state) }

// Exchange trades the callback code for an access token.
func (o *OAuth) Exchange(ctx context.Context, code string) (string, error) {
	tok, err := o.cfg.Exchange(ctx, code)
	if err != nil {
		return "", err
	}
	return tok.AccessToken, nil
}
