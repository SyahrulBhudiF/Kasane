# Desktop lifecycle

Kasane syncs selected folders while the desktop app runs. Each pair watches local changes and checks Drive every 10 seconds. Closing the window on a supported desktop hides it to the tray; **Quit Kasane** stops all pairs. Without a tray, closing the window exits. Kasane does not start at login.

No process or transfer remains after quitting. The durable executor journal and the saved folder are the recovery path.

## Close and quit

When the app exits, `Window.OnClose` and `Application.OnBeforeQuit` use one shutdown coordinator:

1. If no transfer or History operation is active, the close/quit proceeds.
2. Otherwise the close/quit is prevented and a worker cancels and waits for the automatic executors to checkpoint. Other active operations have a 10-second wait per operation.
3. The executor's `Close` persists queued, retried, staged, and interrupted items. Running work is canceled and requeued; an unknown remote outcome stays blocked.
4. The window is destroyed (close) or `App.Quit` runs (quit) only after the checkpoint.

The pass writes the selected folder and rules to the sync config **before** it starts, so the journal can be associated with the local folder after a crash or quit. The journal lives at `os.UserConfigDir()/kasane/sync/<pair-id>.json`, outside the selected root.

A History restore is atomic per file and takes a safety snapshot first; closing waits for an active restore when it can, and the safety snapshot remains if the process is ended by the OS session.

## Pause and stop

**Pause sync** in Settings or the tray stops all automatic loops and leaves their queues on disk. **Resume sync** waits for those loops to checkpoint before restarting them. **Check files** is available between automatic passes and pauses that pair while the review owns its journal. The advanced review/transfer dialog has its own **Pause** and **Stop** controls:

- **Pause** stops scheduling new work. Running transfers finish to a checkpoint; queued work stays in the journal.
- **Resume** continues scheduling the same queue.
- **Stop** cancels the pass. The executor requeues interrupted work, and Overview shows a **Pending transfers** card.

Quitting while paused persists the queue so the next launch can resume it.

## Restart and pending work

On startup the app reads the journal for each matching pair. The automatic worker revalidates and resumes work it can safely continue. **Resume transfers** on Overview wakes the same worker. Progress stays on Overview and the rest of the app remains available.

The executor rechecks local versions, remote revisions, staged downloads, and unknown outcomes. When only blocked transfers remain, Kasane keeps those paths untouched and continues planning for other files. **Check files** lists the untouched paths and does not run transfers. The app never resumes a queue against a different provider root.

## Second launch and single profile

`Application.RequestSingleInstanceLock` runs before the window is created. A second launch forwards its command line to the first process and exits; `OnSecondInstance` shows, restores, and focuses the existing window. There is never a second worker against the same profile.

## Sleep, wake, sign-out, and OS session end

- OS sleep pauses the process. On wake, the foreground loop continues from the durable queue; no transfer runs while the app is closed.
- Signing out or the OS ending the session can bypass the close handshake. Atomic file replacement, the pre-pass sync config write, the executor journal, and History's content-addressed manifests keep the last completed state consistent; an interrupted pass is recovered on the next launch.
- Disconnecting while a pass is paused is intentionally blocked by the UI (the storage action is disabled while a pass is busy). Stop the pass first, then disconnect. Disconnect removes the provider credential, not the local folder, journal, or History.

## Platform evidence

| Platform | Lifecycle evidence |
| --- | --- |
| Linux | Native Xvfb/GTK window; close/quit handshake exercised with the headless shutdown test; second-instance behavior comes from MyGO's single-instance lock. |
| macOS | Core tests and cross-build pass in CI; native close/quit, sleep/wake, and session-end behavior are not exercised in the Linux orb. |
| Windows | Core tests and cross-build pass in CI; native close/quit, sleep/wake, and session-end behavior are not exercised in the Linux orb. |

The headless test `TestQuitCheckpointsAndResumeCompletes` starts a gated transfer, calls the shutdown coordinator, verifies the journal survives, creates a fresh app against the same profile, sees the pending card, resumes, and checks the downloaded bytes. The test uses the production executor and a real temporary filesystem; only the provider is a fixture.

The shutdown handshake was also exercised in a prior native Linux run. The current background-resume and review screens were exercised with the MyGO headless tester. Tray behavior still needs a native check.

## Resource and privacy bounds

- No process, tray, or timer after quit. While running, each selected pair watches its local folder and checks Drive every 10 seconds.
- Each pair runs one pass at a time against its own durable queue.
- No provider SDK or analytics in the UI.
- The journal remains the recovery source after an interrupted shutdown.
