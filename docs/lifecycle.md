# Desktop lifecycle

Kasane is a **foreground** desktop app. It does not ship a tray or a launch-at-login agent. While the window is open and a folder is selected, one foreground loop watches local changes and checks Drive every 10 seconds, then applies create-only transfers. Closing the window stops the loop; the app says so on Overview.

This is a deliberate privacy and resource decision: there is no process left behind after quit, and no transfer runs while the window is closed. The durable executor journal and the saved folder are the recovery path.

## Close and quit

`main` registers `Window.OnClose` and `Application.OnBeforeQuit` with one shutdown coordinator:

1. If no transfer or History operation is active, the close/quit proceeds.
2. Otherwise the close/quit is prevented, the active pass is canceled, and a worker waits off the main thread for the executor and any active History operation to finish. The wait is bounded to 10 seconds per operation.
3. The executor's `Close` persists queued, retried, staged, and interrupted items. Running work is canceled and requeued; an unknown remote outcome stays blocked.
4. The window is destroyed (close) or `App.Quit` runs (quit) only after the checkpoint.

The pass writes the selected folder and rules to the sync config **before** it starts, so the journal can be associated with the local folder after a crash or quit. The journal lives at `os.UserConfigDir()/kasane/sync/<pair-id>.json`, outside the selected root.

A History restore is atomic per file and takes a safety snapshot first; closing waits for an active restore when it can, and the safety snapshot remains if the process is ended by the OS session.

## Pause and stop

The normal automatic loop has no Pause button; it stops when Kasane closes or when **Review changes** is opened. The advanced review/transfer dialog has its own **Pause** and **Stop** controls:

- **Pause** stops scheduling new work. Running transfers finish to a checkpoint; queued work stays in the journal.
- **Resume** continues scheduling the same queue.
- **Stop** cancels the pass. The executor requeues interrupted work, and Overview shows a **Pending transfers** card.
- There is one selected folder and one loop, so there is no separate "pause all" control.

Closing the window while paused is the same as closing during a transfer: the pass is canceled, the paused queue is persisted, and the next launch can resume it.

## Restart and pending work

On startup the app loads the saved folder and reads its journal. If items remain and the saved pair still matches the current provider root, Overview shows:

- how many transfers are saved;
- how many are blocked or waiting to retry;
- whether the queue was paused;
- **Resume transfers**.

Resume opens a dedicated **Pending transfers** dialog and calls the executor with the existing queue. It does not create a new plan. Every action is revalidated at its effect boundary: expected local versions, remote revisions, staged downloads, and unknown outcomes. A blocked unknown outcome is not replayed; it stays visible. If the saved folder belongs to a different provider root, the app does not offer Resume against the new root.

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

A native Linux close was also exercised with a real transfer in flight. `xdotool windowclose` triggered the close handshake; the app exited only after the journal was written with six queued transfers. Relaunching the same profile showed **Pending transfers**, and **Resume transfers** completed the queue and recorded an automatic snapshot. The captures are `pending.png`, `resuming.png`, `resumed.png`, `after-quit-pending.png`, and `after-quit-resumed.png` under `.amp/in/artifacts/lifecycle/` in the development thread.

## Resource and privacy bounds

- No process, tray, or timer after quit. While open, one foreground loop watches the folder and checks Drive every 10 seconds.
- One pass at a time; pause/stop control the durable queue.
- No provider SDK or analytics in the UI.
- The shutdown wait is bounded; if a provider hangs, the app still exits after the timeout rather than trapping the user. The journal remains the recovery source.
