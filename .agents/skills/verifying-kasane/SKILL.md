---
name: verifying-kasane
description: Verifies Kasane changes using headless MyGo scenarios, native Linux window smoke checks, and inspected screenshots. Use after changing app behavior, UI, or desktop startup, or when asked for proof.
---

# Verify Kasane

1. Run `bazel test //...` and `go vet ./...`. On a fresh Linux orb without the prerequisites, run `.agents/setup`. Use `bazel test --config=race //...` when changing shared state or background work.
2. Drive visible controls with `ui.NewTester`, as in `overview_test.go`. Use temporary directories and test adapters instead of real accounts. Assert the resulting UI and, for changes that write files, independently inspect the resulting files or journal. Exercise interruption, retry and conflicts once those paths exist. For a regression, run the same scenario on the failing baseline and the fix; report why the baseline failed.
3. For visual or window changes, run `.agents/skills/verifying-kasane/scripts/native-smoke.sh` on Linux. This runs the real GTK/OpenGL window on an isolated X server and waits for it to map. Inspect the generated screenshot, not just the exit code. For a packaged build, run `.agents/skills/verifying-kasane/scripts/package-smoke.sh <binary> [screenshot] [metrics]`; it also records startup, idle RSS, and idle CPU. On the orb Desktop, run `amp orb desktop ensure` and pass a built executable to `/opt/amp-desktop/launch-app`. Source `~/.cache/amp/desktop/environment` before capturing that Desktop with `grim`. Check the affected OS and input or window behavior directly; Xvfb cannot prove Wayland behavior.
4. Report the check, the observed outcome, and any platform or account behavior that was not exercised. Keep assertions that protect user-facing behavior; delete scratch tests and never put real account data in proof captures.

Workflow reference: [Meiro's verification skill](https://github.com/elianiva/meiro/tree/cd7ea1c276d02ae04a220036a2c20da070fc83fc/.agents/skills/verify-meiro).
