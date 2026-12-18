package drive

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

// DriveFileScope is the least-privilege Drive scope. It grants access to files
// the user opens with the app (for example through Google Picker) and files the
// app creates. It does not grant access to the user's whole Drive.
const DriveFileScope = "https://www.googleapis.com/auth/drive.file"

const (
	defaultAuthURL   = "https://accounts.google.com/o/oauth2/v2/auth"
	defaultTokenURL  = "https://oauth2.googleapis.com/token"
	defaultRevokeURL = "https://oauth2.googleapis.com/revoke"
)

// ErrNoToken means the token store has no connected account.
var ErrNoToken = errors.New("drive: no stored OAuth token")

// ErrRevoke means local credentials were removed but remote revocation failed.
var ErrRevoke = errors.New("drive: could not revoke access in Google")

// TokenBinding records which Kasane connection a stored token belongs to.
// AccountID, RootID, and ClientID prevent a token from being silently reused
// for another account, folder, or OAuth client after settings change.
// ClientSecret is stored only in the OS keyring, never in the settings file,
// so legacy desktop clients can still refresh their grant.
type TokenBinding struct {
	Provider     string `json:"provider,omitempty"`
	AccountID    string `json:"accountID,omitempty"`
	ClientID     string `json:"clientID,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"`
	RootID       string `json:"rootID,omitempty"`
}

// Token is the refreshable OAuth token persisted by the composition layer.
type Token struct {
	AccessToken  string       `json:"access_token"`
	RefreshToken string       `json:"refresh_token,omitempty"`
	TokenType    string       `json:"token_type,omitempty"`
	Expiry       time.Time    `json:"expiry,omitempty"`
	Scope        string       `json:"scope,omitempty"`
	Binding      TokenBinding `json:"binding,omitempty"`
}

// TokenStore is the credential boundary. Production must use the OS credential
// store; this package deliberately provides no plaintext-file fallback.
type TokenStore interface {
	Load(ctx context.Context) (Token, error)
	Save(ctx context.Context, token Token) error
	Delete(ctx context.Context) error
}

// OAuthConfig describes a Google desktop OAuth client. Desktop clients are
// public clients; PKCE is mandatory even when ClientSecret is present.
type OAuthConfig struct {
	ClientID     string
	ClientSecret string
	Scopes       []string
	AuthURL      string
	TokenURL     string
	RevokeURL    string
	HTTPClient   *http.Client
}

func (c OAuthConfig) normalized() OAuthConfig {
	if c.AuthURL == "" {
		c.AuthURL = defaultAuthURL
	}
	if c.TokenURL == "" {
		c.TokenURL = defaultTokenURL
	}
	if c.RevokeURL == "" {
		c.RevokeURL = defaultRevokeURL
	}
	if len(c.Scopes) == 0 {
		c.Scopes = []string{DriveFileScope}
	}
	if c.HTTPClient == nil {
		c.HTTPClient = &http.Client{Timeout: 30 * time.Second}
	}
	return c
}

func (c OAuthConfig) oauth2Config(redirectURL string) *oauth2.Config {
	return &oauth2.Config{
		ClientID:     c.ClientID,
		ClientSecret: c.ClientSecret,
		Endpoint: oauth2.Endpoint{
			AuthURL: c.AuthURL, TokenURL: c.TokenURL, AuthStyle: oauth2.AuthStyleInParams,
		},
		RedirectURL: redirectURL,
		Scopes:      c.Scopes,
	}
}

type authResult struct {
	code string
	err  error
}

// Authorize runs the installed-app loopback flow with PKCE. openBrowser is
// supplied by the desktop composition layer; it receives the authorization URL
// and must open the system browser. The caller validates the connection before
// storing the resulting token.
func Authorize(ctx context.Context, cfg OAuthConfig, openBrowser func(string) error) (Token, error) {
	if err := ctx.Err(); err != nil {
		return Token{}, err
	}
	cfg = cfg.normalized()
	if cfg.ClientID == "" {
		return Token{}, fmt.Errorf("%w: OAuth client ID is required", storage.ErrInvalidRequest)
	}
	if openBrowser == nil {
		return Token{}, fmt.Errorf("%w: browser opener is required", storage.ErrInvalidRequest)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Token{}, fmt.Errorf("drive: listen for OAuth callback: %w", err)
	}
	defer listener.Close()
	redirectURL := "http://" + listener.Addr().String() + "/oauth2callback"
	state := rand.Text()
	verifier := oauth2.GenerateVerifier()
	conf := cfg.oauth2Config(redirectURL)

	results := make(chan authResult, 1)
	var publish sync.Once
	finish := func(result authResult) { publish.Do(func() { results <- result }) }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /oauth2callback", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q := r.URL.Query()
		if got := q.Get("state"); got != state {
			http.Error(w, "Authorization state did not match.", http.StatusBadRequest)
			return
		}
		if e := q.Get("error"); e != "" {
			http.Error(w, "Authorization was not completed. Close this tab and try again.", http.StatusBadRequest)
			finish(authResult{err: fmt.Errorf("%w: authorization was not completed", storage.ErrAuthRequired)})
			return
		}
		code := q.Get("code")
		if code == "" {
			http.Error(w, "Authorization code missing.", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><title>Return to Kasane</title><p>You can close this tab and return to Kasane.</p>")
		finish(authResult{code: code})
	})
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()

	authURL := conf.AuthCodeURL(state,
		oauth2.AccessTypeOffline,
		oauth2.SetAuthURLParam("prompt", "select_account consent"),
		oauth2.S256ChallengeOption(verifier),
	)
	if err := openBrowser(authURL); err != nil {
		return Token{}, fmt.Errorf("drive: open system browser: %w", err)
	}

	var result authResult
	select {
	case <-ctx.Done():
		return Token{}, ctx.Err()
	case result = <-results:
	}
	if result.err != nil {
		return Token{}, result.err
	}
	exchangeCtx := context.WithValue(ctx, oauth2.HTTPClient, cfg.HTTPClient)
	oauthToken, err := conf.Exchange(exchangeCtx, result.code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Token{}, oauthError(err, "exchange authorization code")
	}
	return tokenFromOAuth(oauthToken, strings.Join(cfg.Scopes, " ")), nil
}

// ClientForToken uses a freshly authorized token without reading or writing the
// OS keyring. Use NewTokenClient for ongoing access with refresh.
func (c OAuthConfig) ClientForToken(token Token) *http.Client {
	return c.normalized().client(oauth2.StaticTokenSource(tokenToOAuth(token)))
}

func (c OAuthConfig) client(source oauth2.TokenSource) *http.Client {
	client := *c.HTTPClient
	client.Transport = &oauth2.Transport{Base: client.Transport, Source: source}
	return &client
}

func tokenFromOAuth(t *oauth2.Token, scope string) Token {
	return Token{
		AccessToken: t.AccessToken, RefreshToken: t.RefreshToken,
		TokenType: t.TokenType, Expiry: t.Expiry, Scope: scope,
	}
}

func tokenToOAuth(t Token) *oauth2.Token {
	return &oauth2.Token{
		AccessToken: t.AccessToken, RefreshToken: t.RefreshToken,
		TokenType: t.TokenType, Expiry: t.Expiry,
	}
}

// NewTokenClient loads the stored token and returns an HTTP client that adds a
// fresh bearer token and refreshes it shortly before expiry. The client never
// writes tokens to logs or configuration.
func NewTokenClient(ctx context.Context, cfg OAuthConfig, store TokenStore, expected TokenBinding) (*http.Client, error) {
	cfg = cfg.normalized()
	if store == nil {
		return nil, fmt.Errorf("%w: token store is required", storage.ErrInvalidRequest)
	}
	tok, err := store.Load(ctx)
	if errors.Is(err, ErrNoToken) || (err == nil && tok.AccessToken == "") {
		return nil, fmt.Errorf("%w: connect Google Drive", storage.ErrAuthRequired)
	}
	if err != nil {
		return nil, fmt.Errorf("drive: load OAuth token: %w", err)
	}
	if tok.Binding.Provider != expected.Provider || tok.Binding.AccountID != expected.AccountID ||
		tok.Binding.ClientID != expected.ClientID || tok.Binding.RootID != expected.RootID ||
		(expected.ClientID != "" && cfg.ClientID != expected.ClientID) {
		return nil, fmt.Errorf("%w: saved credential is not for this connection", storage.ErrAuthRequired)
	}
	baseToken := tokenToOAuth(tok)
	sourceCtx := context.WithValue(ctx, oauth2.HTTPClient, cfg.HTTPClient)
	source := &persistingTokenSource{
		source: cfg.oauth2Config("").TokenSource(sourceCtx, baseToken),
		store:  store, token: *baseToken, scope: tok.Scope, binding: tok.Binding,
	}
	return cfg.client(source), nil
}

type persistingTokenSource struct {
	mu      sync.Mutex
	source  oauth2.TokenSource
	store   TokenStore
	token   oauth2.Token
	scope   string
	binding TokenBinding
}

func (s *persistingTokenSource) Token() (*oauth2.Token, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	token, err := s.source.Token()
	if err != nil {
		return nil, refreshError(err, s.token.RefreshToken == "")
	}
	clone := *token
	if clone.RefreshToken == "" {
		clone.RefreshToken = s.token.RefreshToken
	}
	if clone.AccessToken != s.token.AccessToken || clone.RefreshToken != s.token.RefreshToken ||
		!clone.Expiry.Equal(s.token.Expiry) {
		saved := tokenFromOAuth(&clone, s.scope)
		saved.Binding = s.binding
		if err := s.store.Save(context.Background(), saved); err != nil {
			return nil, fmt.Errorf("drive: save refreshed OAuth token: %w", err)
		}
		s.token = clone
	}
	return &clone, nil
}

func refreshError(err error, noRefresh bool) error {
	if noRefresh {
		return fmt.Errorf("%w: Google Drive session expired", storage.ErrAuthRequired)
	}
	var retrieve *oauth2.RetrieveError
	if errors.As(err, &retrieve) {
		if retrieve.Response != nil && retrieve.Response.StatusCode >= 400 && retrieve.Response.StatusCode < 500 &&
			retrieve.Response.StatusCode != http.StatusTooManyRequests {
			return fmt.Errorf("%w: token refresh rejected", storage.ErrAuthRequired)
		}
		return fmt.Errorf("%w: token refresh failed", storage.ErrRetryable)
	}
	return fmt.Errorf("%w: token refresh failed", storage.ErrRetryable)
}

func oauthError(err error, operation string) error {
	var retrieve *oauth2.RetrieveError
	if errors.As(err, &retrieve) {
		if retrieve.Response != nil && retrieve.Response.StatusCode >= 500 {
			return fmt.Errorf("%w: %s", storage.ErrRetryable, operation)
		}
		return fmt.Errorf("%w: %s", storage.ErrAuthRequired, operation)
	}
	return fmt.Errorf("%w: %s", storage.ErrRetryable, operation)
}

// Disconnect revokes the token and removes it from the store. Local removal is
// attempted even when the revoke request fails.
func Disconnect(ctx context.Context, cfg OAuthConfig, store TokenStore) error {
	cfg = cfg.normalized()
	if store == nil {
		return fmt.Errorf("%w: token store is required", storage.ErrInvalidRequest)
	}
	tok, loadErr := store.Load(ctx)
	if loadErr != nil && !errors.Is(loadErr, ErrNoToken) {
		return fmt.Errorf("drive: load OAuth token: %w", loadErr)
	}
	var revokeErr error
	if tok.AccessToken != "" || tok.RefreshToken != "" {
		form := url.Values{}
		if tok.RefreshToken != "" {
			form.Set("token", tok.RefreshToken)
		} else {
			form.Set("token", tok.AccessToken)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.RevokeURL, strings.NewReader(form.Encode()))
		if err != nil {
			revokeErr = err
		} else {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			resp, err := cfg.HTTPClient.Do(req)
			if err != nil {
				revokeErr = fmt.Errorf("drive: revoke token: %w", err)
			} else {
				_ = resp.Body.Close()
				if resp.StatusCode < 200 || resp.StatusCode >= 300 {
					revokeErr = fmt.Errorf("drive: revoke token: HTTP %d", resp.StatusCode)
				}
			}
		}
	}
	deleteErr := store.Delete(context.WithoutCancel(ctx))
	if deleteErr != nil {
		return fmt.Errorf("drive: delete OAuth token: %w", deleteErr)
	}
	if revokeErr != nil {
		return ErrRevoke
	}
	return nil
}
