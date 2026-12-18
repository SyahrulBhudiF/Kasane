package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/syahrulbhudif/kasane/internal/history"
	ksync "github.com/syahrulbhudif/kasane/internal/sync"
)

func syncPairID(provider, rootID, path string) string {
	h := sha256.New()
	h.Write([]byte(provider))
	h.Write([]byte{0})
	h.Write([]byte(rootID))
	h.Write([]byte{0})
	h.Write([]byte(path))
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:])
}

func historyOptions(rootPath, include, exclude, profile, pairID string) (history.Options, error) {
	if pairID == "" {
		return history.Options{}, errors.New("history pair ID is required")
	}
	matcher, err := ksync.CompileRules(ksync.Rules{Include: ruleLines(include), Exclude: ruleLines(exclude)})
	if err != nil {
		return history.Options{}, err
	}
	return history.Options{
		RootPath: rootPath,
		StateDir: filepath.Join(profile, "history", pairID),
		Filter: func(rel string, isDir bool) bool {
			kind := ksync.EntryFile
			if isDir {
				kind = ksync.EntryDir
			}
			return matcher.Includes(rel, kind)
		},
	}, nil
}

func (a *app) localHistoryOptions(path, include, exclude string) (history.Options, error) {
	if a.historyPair != nil {
		root := a.historyPair.root
		return historyOptions(root.Path, strings.Join(root.Rules.Include, "\n"), strings.Join(root.Rules.Exclude, "\n"), filepath.Dir(a.configPath), string(root.ID))
	}
	pairID := a.synced.pairID
	if pairID == "" {
		acctID, remoteID := "", a.cfg.RootID
		if acct := a.primaryAccount(); acct != nil {
			acctID, remoteID = acct.cfg.ID, acct.cfg.RootID
		}
		pairID = syncPairIDForAccount(a.cfg.Provider, acctID, remoteID, path)
	}
	return historyOptions(path, include, exclude, filepath.Dir(a.configPath), pairID)
}

func (a *app) saveSyncedFolder(path, include, exclude, pairID string) error {
	root := ksync.RootConfig{ID: ksync.RootID(pairID), Path: path,
		AccountID: a.synced.accountID, RemoteID: a.synced.remoteID,
		Rules: ksync.Rules{Include: ruleLines(include), Exclude: ruleLines(exclude)}}
	if a.synced.pairID == pairID {
		root.Direction = a.synced.direction
		root.Disabled = a.synced.disabled
	}
	return a.saveRoots(a.syncConfig(root))
}

// withHistory serializes every local history operation. The store itself
// serializes one instance; separate instances could race on the shared index
// and snapshot directory, so the app owns this outer lock.
func (a *app) withHistory(opts history.Options, fn func(*history.Store) error) error {
	a.historyMu.Lock()
	defer a.historyMu.Unlock()
	store, err := history.NewStore(opts)
	if err != nil {
		return err
	}
	fnErr := fn(store)
	closeErr := store.Close()
	return errors.Join(fnErr, closeErr)
}

func (a *app) loadHistory() {
	if a.synced.path == "" {
		a.hist.snapshots = nil
		a.hist.err = ""
		return
	}
	if a.hist.busy {
		return
	}
	opts, err := a.localHistoryOptions(a.synced.path, a.synced.include, a.synced.exclude)
	if err != nil {
		a.hist.err = "History: " + historyError(err)
		return
	}
	a.hist.busy = true
	a.hist.err = ""
	done := make(chan struct{})
	a.hist.done = done
	go func() {
		var metas []history.Meta
		err := a.withHistory(opts, func(store *history.Store) error {
			metas = store.List()
			return nil
		})
		a.publish(func() {
			defer close(done)
			a.hist.busy = false
			if err != nil {
				a.hist.err = "History: " + historyError(err)
				return
			}
			a.hist.snapshots = metas
		})
	}()
}

func (a *app) createSnapshot() {
	if a.hist.busy || a.synced.path == "" {
		return
	}
	opts, err := a.localHistoryOptions(a.synced.path, a.synced.include, a.synced.exclude)
	if err != nil {
		a.hist.err = "History: " + historyError(err)
		return
	}
	name := a.hist.name
	if a.hist.nameSig != nil {
		name = a.hist.nameSig.Get()
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Manual snapshot"
	}
	a.hist.busy = true
	a.hist.err = ""
	done := make(chan struct{})
	a.hist.done = done
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var snap history.Snapshot
		var metas []history.Meta
		err := a.withHistory(opts, func(store *history.Store) error {
			var createErr error
			snap, createErr = store.CreateManual(ctx, name)
			if createErr == nil {
				metas = store.List()
			}
			return createErr
		})
		a.publish(func() {
			defer close(done)
			a.hist.busy = false
			if err != nil {
				a.hist.err = "Could not create snapshot: " + historyError(err)
				return
			}
			a.hist.snapshots = metas
			a.hist.name = ""
			if a.hist.nameSig != nil {
				a.hist.nameSig.Set("")
			}
			a.recordActivity(fmt.Sprintf("Snapshot created: %s (%d entries).", snap.Name, len(snap.Entries)))
		})
	}()
}

func (a *app) compareHistory(before, after string) {
	if a.hist.busy {
		return
	}
	opts, err := a.localHistoryOptions(a.synced.path, a.synced.include, a.synced.exclude)
	if err != nil {
		a.hist.err = "History: " + historyError(err)
		return
	}
	a.hist.busy = true
	a.hist.err = ""
	a.hist.compareBefore, a.hist.compareAfter = before, after
	a.hist.diffs = nil
	a.hist.diffPath, a.hist.diffLines, a.hist.diffNote = "", nil, ""
	done := make(chan struct{})
	a.hist.done = done
	go func() {
		var diffs []history.Diff
		err := a.withHistory(opts, func(store *history.Store) error {
			var compareErr error
			diffs, compareErr = store.Compare(before, after)
			return compareErr
		})
		a.publish(func() {
			defer close(done)
			a.hist.busy = false
			if err != nil {
				a.hist.err = "Could not compare snapshots: " + historyError(err)
				return
			}
			a.hist.diffs = diffs
			// The changes section follows the snapshot list. Jump to it so a
			// comparison does not appear to do nothing at the top of a long
			// history.
			a.hist.scrollEnd = true
		})
	}()
}

func (a *app) loadDiff(diff history.Diff) {
	if a.hist.diffBusy {
		return
	}
	opts, err := a.localHistoryOptions(a.synced.path, a.synced.include, a.synced.exclude)
	if err != nil {
		a.hist.diffNote = historyError(err)
		return
	}
	beforeID, afterID := a.hist.compareBefore, a.hist.compareAfter
	a.hist.diffBusy = true
	a.hist.diffPath = diff.Path
	a.hist.diffLines = nil
	a.hist.diffNote = ""
	done := make(chan struct{})
	a.hist.done = done
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var before, after []byte
		var lines []diffLine
		note := ""
		switch {
		case diff.Before != nil && diff.Before.Kind != history.EntryFile,
			diff.After != nil && diff.After.Kind != history.EntryFile:
			note = "This is a folder or special entry; choose a file to compare."
		default:
			err := a.withHistory(opts, func(store *history.Store) error {
				if diff.Before != nil {
					data, readErr := store.ReadFile(ctx, beforeID, diff.Path, diffMaxBytes)
					if readErr != nil {
						return readErr
					}
					before = data
				}
				if diff.After != nil {
					data, readErr := store.ReadFile(ctx, afterID, diff.Path, diffMaxBytes)
					if readErr != nil {
						return readErr
					}
					after = data
				}
				return nil
			})
			switch {
			case errors.Is(err, history.ErrContentTooLarge):
				note = fmt.Sprintf("This file is larger than %s; restore is still available.", formatBytes(diffMaxBytes))
				err = nil
			case err != nil:
				note = historyError(err)
				err = nil
			case isBinaryContent(before) || isBinaryContent(after):
				note = fmt.Sprintf("Binary content · %s → %s. Restore is available.", formatBytes(int64(len(before))), formatBytes(int64(len(after))))
			default:
				var truncated bool
				lines, truncated = diffText(string(before), string(after))
				if truncated {
					note = "The comparison is bounded; restore is still available."
				}
				if len(lines) == 0 {
					note = "No textual changes."
				}
			}
		}
		a.publish(func() {
			defer close(done)
			a.hist.diffBusy = false
			a.hist.diffLines = lines
			a.hist.diffNote = note
			a.hist.scrollEnd = true
		})
	}()
}

func (a *app) previewRestore(snapshotID string, paths []string, label string) {
	if a.hist.busy {
		return
	}
	opts, err := a.localHistoryOptions(a.synced.path, a.synced.include, a.synced.exclude)
	if err != nil {
		a.hist.err = "History: " + historyError(err)
		return
	}
	a.hist.busy = true
	a.hist.err = ""
	a.hist.restore = nil
	a.hist.restoreErr = ""
	a.hist.restoreLabel = label
	if a.hist.restoreQuery != nil {
		a.hist.restoreQuery.Set("")
		a.hist.restoreFilter.Set("Changes")
	}
	done := make(chan struct{})
	a.hist.done = done
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		var plan history.RestorePlan
		err := a.withHistory(opts, func(store *history.Store) error {
			var previewErr error
			plan, previewErr = store.Preview(ctx, snapshotID, paths)
			return previewErr
		})
		a.publish(func() {
			defer close(done)
			a.hist.busy = false
			if err != nil {
				a.hist.err = "Could not preview restore: " + historyError(err)
				return
			}
			a.hist.restore = &plan
			a.hist.restoreOpen = true
		})
	}()
}

func (a *app) beginRestore() {
	plan := a.hist.restore
	if plan == nil || a.hist.restoreBusy {
		return
	}
	restore := *plan
	label := a.hist.restoreLabel
	opts, err := a.localHistoryOptions(a.synced.path, a.synced.include, a.synced.exclude)
	if err != nil {
		a.hist.restoreErr = historyError(err)
		a.postSyncUI()
		return
	}
	a.hist.restoreBusy = true
	a.hist.restoreErr = ""
	a.postSyncUI()
	done := make(chan struct{})
	a.hist.done = done
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		var result history.RestoreResult
		var restoreErr, snapshotErr, preErr error
		var metas []history.Meta
		ran := false
		err := a.withHistory(opts, func(store *history.Store) error {
			ran = true
			if _, preErr = store.CreateAuto(ctx); preErr != nil {
				return preErr
			}
			var runErr error
			result, runErr = store.Restore(ctx, restore, history.RestoreOptions{Overwrite: true})
			if runErr != nil {
				metas = store.List()
				restoreErr = runErr
				return runErr
			}
			if _, postErr := store.CreateAuto(ctx); postErr != nil {
				snapshotErr = postErr
			}
			metas = store.List()
			return nil
		})
		switch {
		case !ran:
			restoreErr = err
		case preErr != nil:
			restoreErr = preErr
		case restoreErr == nil && err != nil:
			snapshotErr = err
		}
		a.publish(func() {
			defer close(done)
			a.hist.restoreBusy = false
			a.hist.snapshots = metas
			if restoreErr != nil {
				if len(result.Written) > 0 {
					a.hist.restoreErr = fmt.Sprintf("Restore stopped after %d paths: %s. The safety snapshot is available.", len(result.Written), historyError(restoreErr))
				} else {
					a.hist.restoreErr = "Restore did not run: " + historyError(restoreErr)
				}
				return
			}
			a.hist.restoreOpen = false
			a.hist.restore = nil
			a.hist.restoreErr = ""
			a.hist.compareBefore, a.hist.compareAfter = "", ""
			a.hist.diffs = nil
			a.hist.diffPath, a.hist.diffLines, a.hist.diffNote = "", nil, ""
			a.hist.scrollTop = true
			a.recordActivity(fmt.Sprintf("Restored %d paths from %s.", len(result.Written), label))
			if snapshotErr != nil {
				a.recordActivity("Restore finished, but the follow-up snapshot failed: " + historyError(snapshotErr))
			}
		})
	}()
}

func (a *app) cancelRestore() {
	if a.hist.restoreBusy {
		a.hist.restoreOpen = true
		return
	}
	a.hist.restoreOpen = false
	a.ui.restoreOpen.Set(false)
	a.hist.restore = nil
	a.hist.restoreLabel = ""
	a.hist.restoreErr = ""
}

// snapshotRoot records a successful transfer against the exact pair.
func (a *app) snapshotRoot(root ksync.RootConfig, profile string) {
	opts, err := historyOptions(root.Path, strings.Join(root.Rules.Include, "\n"), strings.Join(root.Rules.Exclude, "\n"), profile, string(root.ID))
	if err != nil {
		a.recordActivity("History unavailable: " + historyError(err))
		return
	}
	done := make(chan struct{})
	previous := a.snapshotDone
	a.snapshotDone = done
	go func() {
		defer close(done)
		if previous != nil {
			<-previous
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var snap history.Snapshot
		err := a.withHistory(opts, func(store *history.Store) error {
			var createErr error
			snap, createErr = store.CreateAuto(ctx)
			return createErr
		})
		a.publish(func() {
			if err != nil {
				a.recordActivity("Automatic snapshot failed: " + historyError(err))
				return
			}
			a.recordActivity(fmt.Sprintf("Automatic snapshot created (%d entries).", len(snap.Entries)))
		})
	}()
}

func historyError(err error) string {
	switch {
	case errors.Is(err, history.ErrContentTooLarge):
		return "the file is larger than the comparison limit"
	case errors.Is(err, history.ErrBlobMissing):
		return "the saved content for this snapshot is missing"
	case errors.Is(err, history.ErrCorruptSnapshot):
		return "the snapshot is damaged and was not used"
	case errors.Is(err, history.ErrRestoreConflict):
		return "a file changed after the preview; preview the restore again"
	case errors.Is(err, history.ErrSnapshotNotFound):
		return "the snapshot is no longer available"
	case errors.Is(err, history.ErrSourceChanged):
		return "a file changed while the snapshot was being written; try again"
	case errors.Is(err, history.ErrStateInsideRoot):
		return "history cannot live inside the synced folder"
	case errors.Is(err, history.ErrInvalidPath):
		return "the path is not valid for history"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return "the operation timed out; try again"
	default:
		return err.Error()
	}
}
