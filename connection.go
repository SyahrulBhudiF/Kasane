package main

import (
	"context"
	"fmt"

	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
)

type connectionStatus uint8

const (
	statusDisconnected connectionStatus = iota
	statusChecking
	statusConnecting
	statusDisconnecting
	statusConnected
	statusReconnect
	statusFailed
)

type driveSignIn struct {
	token   drive.Token
	folders []storage.Root
	account drive.AccountInfo
}

type connector interface {
	SignIn(ctx context.Context, oauth drive.OAuthConfig, discover bool) (driveSignIn, error)
	OpenFolder(ctx context.Context, oauth drive.OAuthConfig, token drive.Token, id storage.ObjectID, name, driveID string) (storage.Root, error)
	OpenProvider(ctx context.Context, oauth drive.OAuthConfig, store drive.TokenStore, cfg connectionConfig) (storage.Provider, error)
	Disconnect(ctx context.Context, store drive.TokenStore) error
}

type driveFolderConnector interface {
	ListFolders(context.Context, drive.OAuthConfig, drive.TokenStore, connectionConfig) ([]storage.Root, error)
	CreateFolder(context.Context, drive.OAuthConfig, drive.TokenStore, connectionConfig, string) (storage.Root, error)
}

type driveConnector struct {
	openBrowser func(string) error
}

func newDriveConnector() driveConnector {
	return driveConnector{openBrowser: drive.OpenSystemBrowser}
}

func (c driveConnector) SignIn(ctx context.Context, oauth drive.OAuthConfig, discover bool) (driveSignIn, error) {
	token, err := drive.Authorize(ctx, oauth, c.openBrowser)
	if err != nil {
		return driveSignIn{}, err
	}
	session := driveSignIn{token: token}
	adapter, err := drive.New(drive.Options{RootID: "root", HTTPClient: oauth.ClientForToken(token)})
	if err != nil {
		return driveSignIn{}, err
	}
	if info, infoErr := adapter.AccountInfo(ctx); infoErr == nil {
		session.account = info
	}
	if discover {
		session.folders, err = adapter.ManagedFolders(ctx)
		if err != nil {
			return driveSignIn{}, fmt.Errorf("list Kasane folders: %w", err)
		}
	}
	return session, nil
}

func (c driveConnector) OpenFolder(ctx context.Context, oauth drive.OAuthConfig, token drive.Token, id storage.ObjectID, name, driveID string) (storage.Root, error) {
	rootID := id
	if id == "" {
		rootID = "root"
	}
	adapter, err := drive.New(drive.Options{
		RootID: rootID, DriveID: driveID, HTTPClient: oauth.ClientForToken(token),
	})
	if err != nil {
		return storage.Root{}, err
	}
	if id == "" {
		return adapter.CreateManagedFolder(ctx, name)
	}
	root, err := adapter.Root(ctx)
	if err != nil {
		return storage.Root{}, fmt.Errorf("open Drive folder: %w", err)
	}
	return root, nil
}

func (c driveConnector) OpenProvider(ctx context.Context, oauth drive.OAuthConfig, store drive.TokenStore, cfg connectionConfig) (storage.Provider, error) {
	return c.openAdapter(ctx, oauth, store, cfg)
}

func (c driveConnector) openAdapter(ctx context.Context, oauth drive.OAuthConfig, store drive.TokenStore, cfg connectionConfig) (*drive.Adapter, error) {
	id := storage.ObjectID(cfg.RootID)
	if cfg.targetRoot != "" {
		id = storage.ObjectID(cfg.targetRoot)
	}
	client, err := drive.NewTokenClient(ctx, oauth, store, drive.TokenBinding{
		Provider: cfg.Provider, AccountID: cfg.accountID, ClientID: cfg.ClientID, RootID: cfg.RootID,
	})
	if err != nil {
		return nil, err
	}
	return drive.New(drive.Options{RootID: id, DriveID: cfg.DriveID, HTTPClient: client})
}

func (c driveConnector) ListFolders(ctx context.Context, oauth drive.OAuthConfig, store drive.TokenStore, cfg connectionConfig) ([]storage.Root, error) {
	adapter, err := c.openAdapter(ctx, oauth, store, cfg)
	if err != nil {
		return nil, err
	}
	return adapter.ManagedFolders(ctx)
}

func (c driveConnector) CreateFolder(ctx context.Context, oauth drive.OAuthConfig, store drive.TokenStore, cfg connectionConfig, name string) (storage.Root, error) {
	adapter, err := c.openAdapter(ctx, oauth, store, cfg)
	if err != nil {
		return storage.Root{}, err
	}
	return adapter.CreateManagedFolder(ctx, name)
}

func (c driveConnector) Disconnect(ctx context.Context, store drive.TokenStore) error {
	return drive.Disconnect(ctx, drive.OAuthConfig{}, store)
}
