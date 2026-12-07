package drive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/zalando/go-keyring"
)

const (
	// DefaultKeyringService scopes Kasane's Drive credentials in the OS store.
	DefaultKeyringService = "dev.kasane.drive"
	// DefaultKeyringAccount is the single connected Drive account.
	DefaultKeyringAccount = "oauth"
)

type keyringBackend interface {
	Set(service, user, password string) error
	Get(service, user string) (string, error)
	Delete(service, user string) error
}

type osKeyring struct{}

func (osKeyring) Set(service, user, password string) error {
	return keyring.Set(service, user, password)
}

func (osKeyring) Get(service, user string) (string, error) {
	return keyring.Get(service, user)
}

func (osKeyring) Delete(service, user string) error {
	return keyring.Delete(service, user)
}

// KeyringStore stores the OAuth token in the operating system credential store:
// macOS Keychain, Windows Credential Manager, or the Linux Secret Service.
// There is deliberately no plaintext-file fallback.
type KeyringStore struct {
	service string
	account string
	backend keyringBackend
}

// NewKeyringStore creates a store using the OS keyring. Empty names use
// Kasane's defaults.
func NewKeyringStore(service, account string) *KeyringStore {
	return newKeyringStore(osKeyring{}, service, account)
}

func newKeyringStore(backend keyringBackend, service, account string) *KeyringStore {
	if service == "" {
		service = DefaultKeyringService
	}
	if account == "" {
		account = DefaultKeyringAccount
	}
	return &KeyringStore{service: service, account: account, backend: backend}
}

// Load reads and decodes the stored token.
func (s *KeyringStore) Load(ctx context.Context) (Token, error) {
	if err := ctx.Err(); err != nil {
		return Token{}, err
	}
	secret, err := s.backend.Get(s.service, s.account)
	if errors.Is(err, keyring.ErrNotFound) {
		return Token{}, ErrNoToken
	}
	if err != nil {
		return Token{}, fmt.Errorf("drive: read OS keyring: %w", err)
	}
	var token Token
	if err := json.Unmarshal([]byte(secret), &token); err != nil {
		return Token{}, fmt.Errorf("drive: decode OS keyring token: %w", err)
	}
	if token.AccessToken == "" && token.RefreshToken == "" {
		return Token{}, ErrNoToken
	}
	return token, ctx.Err()
}

// Save writes the token to the OS keyring.
func (s *KeyringStore) Save(ctx context.Context, token Token) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if token.AccessToken == "" && token.RefreshToken == "" {
		return fmt.Errorf("%w: empty OAuth token", ErrNoToken)
	}
	data, err := json.Marshal(token)
	if err != nil {
		return err
	}
	if err := s.backend.Set(s.service, s.account, string(data)); err != nil {
		return fmt.Errorf("drive: write OS keyring: %w", err)
	}
	return nil
}

// Delete removes the token. A missing token is not an error.
func (s *KeyringStore) Delete(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := s.backend.Delete(s.service, s.account); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return fmt.Errorf("drive: delete OS keyring token: %w", err)
	}
	return nil
}

var _ TokenStore = (*KeyringStore)(nil)
