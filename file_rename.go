package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/syahrulbhudif/kasane/internal/drive"
	"github.com/syahrulbhudif/kasane/internal/storage"
)

// previewPairConfig returns the connection, OAuth client, and credential store
// for a previewed local root, and whether that pair is currently syncing.
func (a *app) previewPairConfig(root string) (connectionConfig, drive.OAuthConfig, drive.TokenStore, bool) {
	if a.synced.path == root && !a.synced.disabled {
		if acct, ok := a.accountForPrimaryFolder(); ok {
			return acct.cfg.asConnectionConfig(a.synced.remoteID), a.oauthForAccount(acct), a.tokenStoreFor(acct.cfg), true
		}
	}
	for _, pair := range a.extraPairs {
		if pair.root.Path == root && !pair.root.Disabled {
			if acct, ok := a.accountForPair(pair); ok {
				return acct.cfg.asConnectionConfig(pair.root.RemoteID), a.oauthForAccount(acct), a.tokenStoreFor(acct.cfg), true
			}
		}
	}
	return connectionConfig{}, drive.OAuthConfig{}, nil, false
}

func (a *app) renameRemotePreview(p *filePreview, name, destination string) {
	cfg, oauth, store, ok := a.previewPairConfig(p.root)
	if !ok {
		a.renameLocalPreview(p, name, destination)
		return
	}
	oldPath, oldName, rel := p.path, p.name, p.rel
	p.renamingBusy, p.err = true, ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		provider, err := a.connector.OpenProvider(ctx, oauth, store, cfg)
		if err != nil {
			a.publish(func() {
				if p.open && p.path == oldPath {
					a.renameError(p, "Couldn’t reach Google Drive to rename this file. Try again when connected.")
				}
			})
			return
		}
		if provider == nil {
			if err := os.Rename(oldPath, destination); err != nil {
				a.publish(func() {
					if p.open && p.path == oldPath {
						a.renameError(p, "Couldn’t rename this file. Check that it is still writable.")
					}
				})
				return
			}
			a.publish(func() {
				if p.open && p.path == oldPath {
					p.renamingBusy = false
					a.applyRenamedPreview(p, oldName, name, destination, false)
				}
			})
			return
		}
		remote, err := findRemoteByPath(ctx, provider, rel, oldName)
		if errors.Is(err, storage.ErrNotFound) {
			if err := os.Rename(oldPath, destination); err != nil {
				a.publish(func() {
					if p.open && p.path == oldPath {
						a.renameError(p, "Couldn’t rename this file. Check that it is still writable.")
					}
				})
				return
			}
			a.publish(func() {
				if p.open && p.path == oldPath {
					p.renamingBusy = false
					a.applyRenamedPreview(p, oldName, name, destination, false)
				}
			})
			return
		}
		if err != nil {
			a.publish(func() {
				if p.open && p.path == oldPath {
					a.renameError(p, "Couldn’t find this file in Google Drive. Close the preview and try again.")
				}
			})
			return
		}
		renamer, ok := provider.(storage.Renamer)
		if !ok {
			a.publish(func() {
				if p.open && p.path == oldPath {
					a.renameError(p, "This storage can’t rename remote files safely.")
				}
			})
			return
		}
		renamed, err := renamer.Rename(ctx, storage.RenameRequest{ID: remote.ID, Name: name, Expected: remote.Revision})
		if err != nil {
			a.publish(func() {
				if p.open && p.path == oldPath {
					a.renameError(p, "Couldn’t rename this file in Google Drive. Nothing was changed.")
				}
			})
			return
		}
		if err := os.Rename(oldPath, destination); err != nil {
			_, _ = renamer.Rename(context.Background(), storage.RenameRequest{ID: renamed.ID, Name: oldName, Expected: renamed.Revision})
			a.publish(func() {
				if p.open && p.path == oldPath {
					a.renameError(p, "Google Drive was updated, but the local file could not be renamed. Try again.")
				}
			})
			return
		}
		a.publish(func() {
			if p.open && p.path == oldPath {
				p.renamingBusy = false
				a.applyRenamedPreview(p, oldName, name, destination, true)
			}
		})
	}()
}

func findRemoteByPath(ctx context.Context, provider storage.Provider, rel, name string) (storage.Object, error) {
	root, err := provider.Root(ctx)
	if err != nil {
		return storage.Object{}, err
	}
	parent := root.ID
	if rel != "." && rel != "" {
		for _, part := range strings.Split(filepath.ToSlash(rel), "/") {
			obj, err := findRemoteChild(ctx, provider, parent, part, storage.KindFolder)
			if err != nil {
				return storage.Object{}, err
			}
			parent = obj.ID
		}
	}
	return findRemoteChild(ctx, provider, parent, name, storage.KindFile)
}

func findRemoteChild(ctx context.Context, provider storage.Provider, parent storage.ObjectID, name string, kind storage.ObjectKind) (storage.Object, error) {
	var matches []storage.Object
	var cursor storage.Cursor
	for {
		page, err := provider.List(ctx, storage.ListRequest{Parent: parent, Cursor: cursor, PageSize: 100})
		if err != nil {
			return storage.Object{}, err
		}
		for _, obj := range page.Objects {
			if obj.Name == name && obj.Kind == kind {
				matches = append(matches, obj)
			}
		}
		if page.Next == "" {
			break
		}
		cursor = page.Next
	}
	switch len(matches) {
	case 0:
		return storage.Object{}, storage.ErrNotFound
	case 1:
		return matches[0], nil
	default:
		return storage.Object{}, fmt.Errorf("%w: more than one remote object is named %q", storage.ErrInvalidRequest, name)
	}
}

func (a *app) renameError(p *filePreview, message string) {
	p.renamingBusy = false
	p.err = message
	a.logErrorText("rename", message)
}
