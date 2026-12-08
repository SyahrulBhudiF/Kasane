package main

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo"
)

// updateState is the app's view of MyGO's signed updater. The update itself is
// only installed after the user asks; a background check just makes it known.
type updateState struct {
	enabled    bool
	checking   bool
	installing bool
	available  *mygo.Update
	progress   float64
	err        string
	dismissed  bool
	checkedAt  time.Time
}

func (a *app) checkForUpdates() {
	a.checkForUpdatesWith(false)
}

func (a *app) checkForUpdatesNow() {
	a.checkForUpdatesWith(true)
}

func (a *app) checkForUpdatesWith(force bool) {
	if !a.update.enabled || a.update.available != nil || a.update.checking || a.update.installing || a.shuttingDown {
		return
	}
	if !force && !a.update.checkedAt.IsZero() && time.Since(a.update.checkedAt) < 10*time.Minute {
		return
	}
	a.update.checking, a.update.err, a.update.dismissed = true, "", false
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		up, err := mygo.Updater.Check(ctx)
		a.publish(func() {
			if a.shuttingDown {
				return
			}
			a.update.checking = false
			a.update.checkedAt = time.Now()
			if err != nil {
				a.logError("update", err)
				if !errors.Is(err, mygo.ErrUpdatesDisabled) {
					a.update.err = "Couldn’t check for updates. Check your internet connection and try again."
				}
				return
			}
			a.update.available = up
			if up != nil {
				a.recordActivity("Version " + up.Version + " is available.")
			}
		})
	}()
}

// installUpdate stops the sync workers first so an update cannot restart the
// app in the middle of a transfer. If installation fails, the workers start
// again; the running version stays unchanged.
func (a *app) installUpdate() {
	up := a.update.available
	if up == nil || a.update.installing || a.folder.busy() || a.folder.open || a.addPair.busy || a.shuttingDown {
		return
	}
	a.update.installing, a.update.progress, a.update.err = true, 0, ""
	done := a.cancelAllSyncLocked()
	go func() {
		waitAllSync(done)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		err := up.Install(ctx, func(downloaded, total int64) {
			if total <= 0 {
				return
			}
			a.publish(func() {
				if a.update.installing {
					a.update.progress = float64(downloaded) / float64(total)
				}
			})
		})
		a.publish(func() {
			a.update.installing = false
			if err != nil {
				a.logError("update", err)
				a.update.err = "Couldn’t install the update. The current version is unchanged."
				if !a.paused && !a.shuttingDown {
					a.startAllSyncLocked()
				}
				return
			}
			a.update.available = nil
			if !a.shuttingDown {
				mygo.App.Relaunch()
			}
		})
	}()
}
