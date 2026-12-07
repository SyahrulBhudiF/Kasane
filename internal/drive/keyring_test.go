package drive

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
)

type fakeKeyring struct {
	values   map[string]string
	getErr   error
	setErr   error
	delErr   error
	lastUser string
}

func (f *fakeKeyring) key(service, user string) string { return service + "\x00" + user }

func (f *fakeKeyring) Set(service, user, password string) error {
	if f.setErr != nil {
		return f.setErr
	}
	if f.values == nil {
		f.values = make(map[string]string)
	}
	f.lastUser = user
	f.values[f.key(service, user)] = password
	return nil
}

func (f *fakeKeyring) Get(service, user string) (string, error) {
	if f.getErr != nil {
		return "", f.getErr
	}
	v, ok := f.values[f.key(service, user)]
	if !ok {
		return "", keyring.ErrNotFound
	}
	return v, nil
}

func (f *fakeKeyring) Delete(service, user string) error {
	if f.delErr != nil {
		return f.delErr
	}
	key := f.key(service, user)
	if _, ok := f.values[key]; !ok {
		return keyring.ErrNotFound
	}
	delete(f.values, key)
	return nil
}

func TestKeyringStoreRoundTrip(t *testing.T) {
	backend := &fakeKeyring{}
	store := newKeyringStore(backend, "service", "account")
	ctx := context.Background()
	if _, err := store.Load(ctx); !errors.Is(err, ErrNoToken) {
		t.Fatalf("empty load = %v", err)
	}
	token := Token{AccessToken: "access", RefreshToken: "refresh", Scope: DriveFileScope}
	if err := store.Save(ctx, token); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := store.Load(ctx)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.AccessToken != token.AccessToken || got.RefreshToken != token.RefreshToken {
		t.Fatalf("token = %+v", got)
	}
	if backend.lastUser != "account" {
		t.Fatalf("account = %q", backend.lastUser)
	}
	if err := store.Delete(ctx); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := store.Load(ctx); !errors.Is(err, ErrNoToken) {
		t.Fatalf("load after delete = %v", err)
	}
	if err := store.Delete(ctx); err != nil {
		t.Fatalf("idempotent delete: %v", err)
	}
}

func TestKeyringStoreRejectsCorruptAndEmptySecrets(t *testing.T) {
	backend := &fakeKeyring{values: map[string]string{
		"service\x00account": "not-json",
	}}
	store := newKeyringStore(backend, "service", "account")
	if _, err := store.Load(context.Background()); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("corrupt secret = %v", err)
	}
	if err := store.Save(context.Background(), Token{}); !errors.Is(err, ErrNoToken) {
		t.Fatalf("empty save = %v", err)
	}
}

func TestKeyringStoreErrors(t *testing.T) {
	backend := &fakeKeyring{
		getErr: errors.New("dbus unavailable"),
		setErr: errors.New("keychain locked"),
		delErr: errors.New("keychain locked"),
	}
	store := newKeyringStore(backend, "service", "account")
	ctx := context.Background()
	if _, err := store.Load(ctx); err == nil || !strings.Contains(err.Error(), "dbus") {
		t.Fatalf("load error = %v", err)
	}
	if err := store.Save(ctx, Token{AccessToken: "a"}); err == nil || !strings.Contains(err.Error(), "keychain") {
		t.Fatalf("save error = %v", err)
	}
	if err := store.Delete(ctx); err == nil || !strings.Contains(err.Error(), "keychain") {
		t.Fatalf("delete error = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := store.Load(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled load = %v", err)
	}
}

func TestKeyringStoreDefaults(t *testing.T) {
	backend := &fakeKeyring{}
	store := newKeyringStore(backend, "", "")
	if store.service != DefaultKeyringService || store.account != DefaultKeyringAccount {
		t.Fatalf("defaults = %q/%q", store.service, store.account)
	}
}
