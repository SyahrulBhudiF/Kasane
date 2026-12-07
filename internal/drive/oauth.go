package drive

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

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

// Token is the refreshable OAuth token persisted by the composition layer.
type Token struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	Expiry       time.Time `json:"expiry,omitempty"`
	Scope        string    `json:"scope,omitempty"`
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
	Clock        func() time.Time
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
		c.HTTPClient = http.DefaultClient
	}
	if c.Clock == nil {
		c.Clock = time.Now
	}
	return c
}

type authResult struct {
	code string
	err  error
}

// Authorize runs the installed-app loopback flow with PKCE. openBrowser is
// supplied by the desktop composition layer; it receives the authorization URL
// and must open the system browser. The authorization code is exchanged inside
// this call and only the resulting token is handed to store.
func Authorize(ctx context.Context, cfg OAuthConfig, store TokenStore, openBrowser func(string) error) (Token, error) {
	cfg = cfg.normalized()
	if cfg.ClientID == "" {
		return Token{}, fmt.Errorf("%w: OAuth client ID is required", storage.ErrInvalidRequest)
	}
	if store == nil || openBrowser == nil {
		return Token{}, fmt.Errorf("%w: token store and browser opener are required", storage.ErrInvalidRequest)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return Token{}, fmt.Errorf("drive: listen for OAuth callback: %w", err)
	}
	defer listener.Close()
	redirectURL := "http://" + listener.Addr().String() + "/oauth2callback"
	state, err := randomURLToken(24)
	if err != nil {
		return Token{}, err
	}
	verifier, err := randomURLToken(48)
	if err != nil {
		return Token{}, err
	}
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	results := make(chan authResult, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth2callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if got := q.Get("state"); got != state {
			results <- authResult{err: fmt.Errorf("%w: OAuth state mismatch", storage.ErrAuthRequired)}
			http.Error(w, "Authorization state did not match. Close this tab and try again.", http.StatusBadRequest)
			return
		}
		if e := q.Get("error"); e != "" {
			results <- authResult{err: fmt.Errorf("%w: authorization %s", storage.ErrAuthRequired, e)}
			http.Error(w, "Authorization was not completed. Close this tab and try again.", http.StatusBadRequest)
			return
		}
		code := q.Get("code")
		if code == "" {
			results <- authResult{err: fmt.Errorf("%w: OAuth callback has no code", storage.ErrAuthRequired)}
			http.Error(w, "Authorization code missing.", http.StatusBadRequest)
			return
		}
		results <- authResult{code: code}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><title>Kasane connected</title><p>You can close this tab and return to Kasane.</p>")
	})
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(listener) }()
	defer server.Close()

	q := url.Values{}
	q.Set("client_id", cfg.ClientID)
	q.Set("redirect_uri", redirectURL)
	q.Set("response_type", "code")
	q.Set("scope", strings.Join(cfg.Scopes, " "))
	q.Set("state", state)
	q.Set("code_challenge", challenge)
	q.Set("code_challenge_method", "S256")
	q.Set("access_type", "offline")
	q.Set("prompt", "consent")
	q.Set("include_granted_scopes", "true")
	if err := openBrowser(cfg.AuthURL + "?" + q.Encode()); err != nil {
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
	token, err := exchangeCode(ctx, cfg, result.code, verifier, redirectURL)
	if err != nil {
		return Token{}, err
	}
	if err := store.Save(ctx, token); err != nil {
		return Token{}, fmt.Errorf("drive: save OAuth token: %w", err)
	}
	return token, nil
}

func randomURLToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func exchangeCode(ctx context.Context, cfg OAuthConfig, code, verifier, redirectURL string) (Token, error) {
	form := url.Values{}
	form.Set("code", code)
	form.Set("client_id", cfg.ClientID)
	if cfg.ClientSecret != "" {
		form.Set("client_secret", cfg.ClientSecret)
	}
	form.Set("redirect_uri", redirectURL)
	form.Set("grant_type", "authorization_code")
	form.Set("code_verifier", verifier)
	return postToken(ctx, cfg, form)
}

func postToken(ctx context.Context, cfg OAuthConfig, form url.Values) (Token, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := cfg.HTTPClient.Do(req)
	if err != nil {
		return Token{}, fmt.Errorf("%w: token request failed", storage.ErrRetryable)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Token{}, fmt.Errorf("%w: token endpoint HTTP %d", storage.ErrAuthRequired, resp.StatusCode)
	}
	var body struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
		Scope        string `json:"scope"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return Token{}, fmt.Errorf("drive: decode token response: %w", err)
	}
	if body.AccessToken == "" {
		return Token{}, fmt.Errorf("%w: token response has no access token", storage.ErrAuthRequired)
	}
	tok := Token{
		AccessToken: body.AccessToken, RefreshToken: body.RefreshToken,
		TokenType: body.TokenType, Scope: body.Scope,
	}
	if body.ExpiresIn > 0 {
		tok.Expiry = cfg.Clock().Add(time.Duration(body.ExpiresIn) * time.Second)
	}
	return tok, nil
}

// NewTokenClient loads the stored token and returns an HTTP client that adds a
// fresh bearer token and refreshes it shortly before expiry. The client never
// writes tokens to logs or configuration.
func NewTokenClient(ctx context.Context, cfg OAuthConfig, store TokenStore) (*http.Client, error) {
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
	source := &tokenSource{cfg: cfg, store: store, token: tok, loaded: true}
	base := cfg.HTTPClient.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	return &http.Client{
		Transport: &authTransport{base: base, source: source},
		Timeout:   cfg.HTTPClient.Timeout,
	}, nil
}

type authTransport struct {
	base   http.RoundTripper
	source *tokenSource
}

func (t *authTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	access, err := t.source.accessToken(req.Context())
	if err != nil {
		return nil, err
	}
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+access)
	return t.base.RoundTrip(clone)
}

type tokenSource struct {
	mu     sync.Mutex
	cfg    OAuthConfig
	store  TokenStore
	token  Token
	loaded bool
}

func (s *tokenSource) accessToken(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded {
		tok, err := s.store.Load(ctx)
		if errors.Is(err, ErrNoToken) || (err == nil && tok.AccessToken == "") {
			return "", fmt.Errorf("%w: connect Google Drive", storage.ErrAuthRequired)
		}
		if err != nil {
			return "", fmt.Errorf("drive: load OAuth token: %w", err)
		}
		s.token = tok
		s.loaded = true
	}
	if s.token.AccessToken == "" {
		return "", fmt.Errorf("%w: connect Google Drive", storage.ErrAuthRequired)
	}
	if s.token.Expiry.IsZero() || s.cfg.Clock().Add(time.Minute).Before(s.token.Expiry) {
		return s.token.AccessToken, nil
	}
	if s.token.RefreshToken == "" {
		return "", fmt.Errorf("%w: Google Drive session expired", storage.ErrAuthRequired)
	}
	form := url.Values{}
	form.Set("client_id", s.cfg.ClientID)
	if s.cfg.ClientSecret != "" {
		form.Set("client_secret", s.cfg.ClientSecret)
	}
	form.Set("refresh_token", s.token.RefreshToken)
	form.Set("grant_type", "refresh_token")
	refreshed, err := postToken(ctx, s.cfg, form)
	if err != nil {
		return "", err
	}
	if refreshed.RefreshToken == "" {
		refreshed.RefreshToken = s.token.RefreshToken
	}
	if err := s.store.Save(ctx, refreshed); err != nil {
		return "", fmt.Errorf("drive: save refreshed OAuth token: %w", err)
	}
	s.token = refreshed
	return s.token.AccessToken, nil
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
	deleteErr := store.Delete(ctx)
	if deleteErr != nil {
		return fmt.Errorf("drive: delete OAuth token: %w", deleteErr)
	}
	return revokeErr
}
