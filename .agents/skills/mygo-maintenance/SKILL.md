---
name: mygo-maintenance
description: Builds and maintains native Go interfaces with MyGo. Use when adding a Kasane window or widget, fixing layout, focus, rendering, or threading, or upgrading MyGo.
---

# MyGo maintenance

Kasane uses `mygo.NewWindow` with `Content: ui.View(...)`. Build new screens in `github.com/egoist/mygo/ui`, not in a webview. Read the pinned module with `go list -m -f '{{.Dir}}' github.com/egoist/mygo`, then read `ui/doc.go` and the controls you will use. Live docs can describe a newer API.

## Write a view

- Do not retain `ui.Element` or `*ui.Context` in app state or goroutines. An element expires after its build pass, even if the frame has not finished. Keep widget state, semantic IDs, or persistent handles instead.
- Preserve identity when siblings move or disappear. Key a containing scope before building children (for example, `c.Key(folder.ID)`); put stable domain IDs in a virtual list's item keys, not row positions.
- Prefer native widgets or toolkit base widgets for customized controls. They already implement keyboard, focus, disabled states, and accessibility. Keep persistent focus requests until the control confirms focus; do not query a previous pass's element when the current view hides it.
- Let views render current state and dispatch explicit actions. Start disk or network jobs in those actions, not unconditionally in a view or paint callback. Keep slow work off the UI thread and publish results with `Window.Update`; `Invalidate` only requests a redraw and does not synchronize writes. Cancel obsolete work or discard stale results if a view or window goes away.

## Verify a change

- Use `ui.NewTester` to drive the actual view with user actions and test rebuilt frames after rows or panels disappear and return. Inspect the native window for platform behavior and rendering. Tester time advancement does not necessarily produce a new frame; do not use a frozen animation as evidence of a native rendering bug.
- Follow [verifying-kasane](../verifying-kasane/SKILL.md) for commands and evidence. When changing the MyGo version, check the pinned Go requirement and update the orb settings in `.agents/setup` if needed.

Workflow reference: [Meiro's MyGo maintenance skill](https://github.com/elianiva/meiro/tree/cd7ea1c276d02ae04a220036a2c20da070fc83fc/.agents/skills/mygo-maintenance).
