package drive

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/syahrulbhudif/kasane/internal/storage"
)

type memoryStore struct {
	mu      sync.Mutex
	token   Token
	loadErr error
	saveErr error
	delErr  error
	saves   int
	deletes int
}

func (m *memoryStore) Load(ctx context.Context) (Token, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadErr != nil {
		return Token{}, m.loadErr
	}
	if m.token.AccessToken == "" {
		return Token{}, ErrNoToken
	}
	return m.token, nil
}

func (m *memoryStore) Save(ctx context.Context, token Token) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.saveErr != nil {
		return m.saveErr
	}
	m.token = token
	m.saves++
	return nil
}

func (m *memoryStore) Delete(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.delErr != nil {
		return m.delErr
	}
	m.token = Token{}
	m.deletes++
	return nil
}

type oauthFake struct {
	server *httptest.Server

	mu                sync.Mutex
	expectedChallenge string
	access            string
	refresh           string
	tokenCalls        int
	revokeCalls       int
	failToken         bool
	failRevoke        bool
}

func newOAuthFake(t *testing.T) *oauthFake {
	t.Helper()
	f := &oauthFake{access: "access-1", refresh: "refresh-1"}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

func (f *oauthFake) handle(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/token":
		_ = r.ParseForm()
		f.mu.Lock()
		defer f.mu.Unlock()
		f.tokenCalls++
		if f.failToken {
			http.Error(w, "no", http.StatusBadRequest)
			return
		}
		switch r.Form.Get("grant_type") {
		case "authorization_code":
			if r.Form.Get("code") != "code-1" {
				http.Error(w, "bad code", http.StatusBadRequest)
				return
			}
			sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
			challenge := base64.RawURLEncoding.EncodeToString(sum[:])
			if challenge != f.expectedChallenge {
				http.Error(w, "bad verifier", http.StatusBadRequest)
				return
			}
			writeJSON(w, map[string]any{
				"access_token": f.access, "refresh_token": f.refresh,
				"token_type": "Bearer", "expires_in": 3600, "scope": DriveFileScope,
			})
		case "refresh_token":
			if r.Form.Get("refresh_token") != f.refresh {
				http.Error(w, "bad refresh", http.StatusBadRequest)
				return
			}
			writeJSON(w, map[string]any{
				"access_token": "refreshed-access", "token_type": "Bearer", "expires_in": 3600,
			})
		default:
			http.Error(w, "bad grant", http.StatusBadRequest)
		}
	case "/revoke":
		f.mu.Lock()
		f.revokeCalls++
		fail := f.failRevoke
		f.mu.Unlock()
		if fail {
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusOK)
	default:
		http.NotFound(w, r)
	}
}

func (f *oauthFake) config() OAuthConfig {
	return OAuthConfig{
		ClientID:     "client-id",
		ClientSecret: "client-secret",
		AuthURL:      "https://accounts.example.test/auth",
		TokenURL:     f.server.URL + "/token",
		RevokeURL:    f.server.URL + "/revoke",
		HTTPClient:   f.server.Client(),
		Clock:        func() time.Time { return time.Unix(1_700_000_000, 0) },
	}
}

func (f *oauthFake) browser(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return err
	}
	q := u.Query()
	if q.Get("client_id") != "client-id" {
		return fmt.Errorf("client_id = %q", q.Get("client_id"))
	}
	if q.Get("scope") != DriveFileScope {
		return fmt.Errorf("scope = %q", q.Get("scope"))
	}
	if q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "" {
		return fmt.Errorf("PKCE challenge missing")
	}
	if q.Get("access_type") != "offline" {
		return fmt.Errorf("offline access missing")
	}
	f.mu.Lock()
	f.expectedChallenge = q.Get("code_challenge")
	f.mu.Unlock()
	redirect := q.Get("redirect_uri")
	state := q.Get("state")
	go func() {
		resp, err := http.Get(redirect + "?code=code-1&state=" + url.QueryEscape(state))
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	return nil
}

func TestAuthorizeAndUseToken(t *testing.T) {
	f := newOAuthFake(t)
	store := &memoryStore{}
	token, err := Authorize(context.Background(), f.config(), store, f.browser)
	if err != nil {
		t.Fatalf("Authorize: %v", err)
	}
	if token.AccessToken != "access-1" || token.RefreshToken != "refresh-1" {
		t.Fatalf("token = %+v", token)
	}
	if store.saves != 1 {
		t.Fatalf("saves = %d", store.saves)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer access-1" {
			t.Errorf("Authorization = %q", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer api.Close()
	client, err := NewTokenClient(context.Background(), f.config(), store)
	if err != nil {
		t.Fatalf("NewTokenClient: %v", err)
	}
	resp, err := client.Get(api.URL)
	if err != nil {
		t.Fatalf("authorized request: %v", err)
	}
	_ = resp.Body.Close()
}

func TestAuthorizeStateMismatch(t *testing.T) {
	f := newOAuthFake(t)
	store := &memoryStore{}
	browser := func(raw string) error {
		u, _ := url.Parse(raw)
		q := u.Query()
		go func() {
			resp, err := http.Get(q.Get("redirect_uri") + "?code=code-1&state=wrong")
			if err == nil {
				_ = resp.Body.Close()
			}
		}()
		return nil
	}
	if _, err := Authorize(context.Background(), f.config(), store, browser); !errors.Is(err, storage.ErrAuthRequired) {
		t.Fatalf("state mismatch = %v", err)
	}
	if store.saves != 0 {
		t.Fatal("token saved after state mismatch")
	}
}

func TestAuthorizeCancellation(t *testing.T) {
	f := newOAuthFake(t)
	store := &memoryStore{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Authorize(ctx, f.config(), store, func(string) error { return nil }); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel = %v", err)
	}
}

func TestAuthorizeSaveFailure(t *testing.T) {
	f := newOAuthFake(t)
	store := &memoryStore{saveErr: errors.New("keyring unavailable")}
	if _, err := Authorize(context.Background(), f.config(), store, f.browser); err == nil ||
		!strings.Contains(err.Error(), "keyring unavailable") {
		t.Fatalf("save failure = %v", err)
	}
}

func TestTokenRefresh(t *testing.T) {
	f := newOAuthFake(t)
	store := &memoryStore{token: Token{
		AccessToken: "old-access", RefreshToken: "refresh-1",
		Expiry: time.Unix(1_699_000_000, 0),
	}}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer refreshed-access" {
			t.Errorf("Authorization = %q", got)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer api.Close()
	client, err := NewTokenClient(context.Background(), f.config(), store)
	if err != nil {
		t.Fatalf("NewTokenClient: %v", err)
	}
	resp, err := client.Get(api.URL)
	if err != nil {
		t.Fatalf("refresh request: %v", err)
	}
	_ = resp.Body.Close()
	if store.token.AccessToken != "refreshed-access" {
		t.Fatalf("stored token = %+v", store.token)
	}
	f.mu.Lock()
	calls := f.tokenCalls
	f.mu.Unlock()
	if calls != 1 {
		t.Fatalf("token calls = %d", calls)
	}
}

func TestNoTokenRequiresConnection(t *testing.T) {
	f := newOAuthFake(t)
	if _, err := NewTokenClient(context.Background(), f.config(), &memoryStore{}); !errors.Is(err, storage.ErrAuthRequired) {
		t.Fatalf("no token = %v", err)
	}
}

func TestDisconnectRevokesAndDeletes(t *testing.T) {
	f := newOAuthFake(t)
	store := &memoryStore{token: Token{AccessToken: "access-1", RefreshToken: "refresh-1"}}
	if err := Disconnect(context.Background(), f.config(), store); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	f.mu.Lock()
	revokes := f.revokeCalls
	f.mu.Unlock()
	if revokes != 1 {
		t.Fatalf("revokes = %d", revokes)
	}
	if store.deletes != 1 || store.token.AccessToken != "" {
		t.Fatalf("store after disconnect = %+v", store)
	}
}

func TestRefreshFailureRequiresReconnect(t *testing.T) {
	f := newOAuthFake(t)
	f.mu.Lock()
	f.failToken = true
	f.mu.Unlock()
	store := &memoryStore{token: Token{
		AccessToken: "old-access", RefreshToken: "refresh-1",
		Expiry: time.Unix(1_699_000_000, 0),
	}}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer api.Close()
	client, err := NewTokenClient(context.Background(), f.config(), store)
	if err != nil {
		t.Fatalf("NewTokenClient: %v", err)
	}
	resp, err := client.Get(api.URL)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, storage.ErrAuthRequired) {
		t.Fatalf("refresh failure = %v", err)
	}
}

func TestDisconnectRevokeFailureStillDeletesLocalToken(t *testing.T) {
	f := newOAuthFake(t)
	f.mu.Lock()
	f.failRevoke = true
	f.mu.Unlock()
	store := &memoryStore{token: Token{AccessToken: "access-1", RefreshToken: "refresh-1"}}
	if err := Disconnect(context.Background(), f.config(), store); err == nil {
		t.Fatal("Disconnect succeeded despite revoke failure")
	}
	if store.token.AccessToken != "" || store.deletes != 1 {
		t.Fatalf("local token not deleted: %+v", store)
	}
}

func TestExpiredTokenWithoutRefresh(t *testing.T) {
	f := newOAuthFake(t)
	store := &memoryStore{token: Token{AccessToken: "expired", Expiry: time.Unix(1_699_000_000, 0)}}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer api.Close()
	client, err := NewTokenClient(context.Background(), f.config(), store)
	if err != nil {
		t.Fatalf("NewTokenClient: %v", err)
	}
	resp, err := client.Get(api.URL)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, storage.ErrAuthRequired) {
		t.Fatalf("expired request = %v", err)
	}
}
