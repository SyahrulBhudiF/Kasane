# Performance

These numbers compare the `v0.1.1`-era code before the performance pass with
the current tree on Linux x86_64. They are development measurements, not a
promise for every machine.

Environment: AMD EPYC, 2 vCPU, Go 1.27.3, MyGO 0.11.1, Linux Xvfb with software
OpenGL. Benchmarks use `go test -run '^$' -bench ... -benchmem -count=3` and the
median. Startup and RSS use
`.agents/skills/verifying-kasane/scripts/package-smoke.sh` three times and the
median. Bundle sizes come from `go tool mygo build -platform linux/amd64`.

## Before and after

| Scene | Before | After | Change |
| --- | --- | --- | --- |
| Sync plan, 10k files (conflict-heavy) | 60.8 ms, 32.6 MB, 289,802 allocs | 36.7 ms, 20.9 MB, 150,237 allocs | 1.66× faster, 36% less memory, 48% fewer allocs |
| Sort 10k folder entries | 2.08 ms, 775 KB, 33,111 allocs | 1.94 ms, 401 KB, 1 alloc | 1.07× faster, 48% less memory, 99.997% fewer allocs |
| Folder frame, 48 items | 267 µs, 2.5 KB, 173 allocs | 258 µs, 2.5 KB, 173 allocs | 1.03× faster |
| Startup to mapped window | 505 ms | 506 ms | same |
| Idle RSS | 101.5 MB | 106.1 MB | 4.5% more (new preview, logging, rename, and theme code) |
| Idle CPU over 5 s | 0.00% | 0.00% | same |

The sync plan benchmark uses 10,000 paths present on both sides with no
baseline, so it deliberately stresses conflict creation. A normal first pass
with disjoint local and remote files does less work.

## Icon and frame pass

The app icon is the supplied folder SVG. The desktop shell only needs a small
copy, so the window and Dock decode a 256px PNG instead of the 1024px packager
artwork. That alone removed about 11 MB of idle RSS in the Xvfb harness, where
each decoded icon copy is resident.

| Scene | Before | After | Change |
| --- | --- | --- | --- |
| Folder frame, 48 items | 256 µs, 2,554 B, 173 allocs | 239 µs, 1,273 B, 72 allocs | 1.07× faster, 50% less memory, 58% fewer allocs |
| Overview frame | 182 µs, 1,064 B, 29 allocs | 172 µs, 336 B, 15 allocs | 1.06× faster, 68% less memory, 48% fewer allocs |
| Settings frame | 166 µs, 1,592 B, 38 allocs | 166 µs, 696 B, 25 allocs | same time, 56% less memory, 34% fewer allocs |
| Startup to mapped window | 506 ms | 507 ms | same |
| Idle RSS, packaged | 120.5 MB | 109.8 MB | 8.9% less |
| Idle CPU over 5 s | 0.00% | 0.00% | same |

The Xvfb numbers include a software renderer and LLVM: a minimal MyGO window
uses about 94 MB there, and Meiro uses about 141 MB in the same harness. The
30–60 MB figures from a desktop with a GPU are not comparable. The app-specific
part of Kasane's RSS is roughly the difference from the minimal window, about
16 MB in Xvfb.

This pass removed the per-frame theme copy by reusing the app's theme record,
cached connection and folder-pair hashes instead of hashing paths every frame,
precomputed file-type labels and activity times, and stopped creating one
click closure per folder item. Preview images now decode with a 1280px longest
side, so a 12-megapixel photo keeps about 6.5 MB of pixels instead of tens of
megabytes.

## Bundle size

| Artifact | v0.1.1 baseline | After features + optimization | Change |
| --- | --- | --- | --- |
| `kasane` binary | 14.68 MB | 14.89 MB | +1.4% |
| `.deb` | 6.198 MB | 6.352 MB | +2.5% |
| `.rpm` | 6.199 MB | 6.353 MB | +2.5% |
| `.tar.gz` | 6.197 MB | 6.354 MB | +2.5% |

The feature batch added preview, rename, logging, and theme code, so the final
binary is slightly larger than the old one. Within this batch, replacing the
logging `regexp` redactor with a byte scanner reduced the binary from 15.06 MB
to 14.82 MB (1.6%) and each package by about 1.6%. The binary is already
stripped by `mygo build`; no UPX or similar packing is used because it would
trade startup time and antivirus compatibility for a smaller download.

## Signal pass (v0.2.0)

The native UI moved from MyGO 0.11.1 to MyGO 1.0 beta. The view now runs once
and signal bindings update the elements that changed, instead of rebuilding the
whole tree every frame.

| Scene | v0.1.1 immediate view | v0.2.0 signals | Change |
| --- | --- | --- | --- |
| Folder frame, 48 items | 239 µs, 1,273 B, 72 allocs | 4.9 µs, 0 B, 0 allocs | 49× faster, no allocations |
| Overview frame | 172 µs, 336 B, 15 allocs | 4.9 µs, 0 B, 0 allocs | 35× faster, no allocations |
| Settings frame | 166 µs, 696 B, 25 allocs | 4.8 µs, 0 B, 0 allocs | 34× faster, no allocations |

These are headless `ui.NewTester` frames on AMD EPYC, 2 vCPU, median of three
runs. An idle frame now paints the retained tree; it does not run the view or
allocate. Startup and RSS are measured by the Linux release-evidence job in CI,
not in this benchmark.

## What changed

- Reconciliation now caches portable path keys and path validity for each
  distinct path instead of recomputing Unicode case folding and path rules for
  every ancestor on every pass.
- Remote entries are copied into one flat slice, sorted by path and ID, then
  indexed by path. This removes the per-path slice allocation and the duplicate
  `remoteMap` build in `remoteFolderIDs`.
- Conflict IDs use a deterministic FNV-1a hash with direct writes instead of
  SHA-256 plus formatted strings.
- Folder entries carry a precomputed lowercase sort key and file-type label, so
  sorting 10k entries and drawing a page no longer rebuild those strings.
- Connection and folder-pair hashes are cached until their provider, remote
  root, or local path changes, instead of hashing on every frame.
- The frame installs its theme through one app-owned record, avoiding a new
  theme allocation per frame.
- Preview bitmaps decode at 1280px on their longest side, matching what the
  360-point preview can show.
- The native view is signal-backed: screen, browser, dialogs, sync progress,
  preview, theme, and activity state are signals or signal-backed snapshots.
  A frame updates bindings instead of rebuilding the tree.
- Log redaction scans words and URL/token prefixes without compiling regular
  expressions.

These are data-oriented changes: flat record slices, index maps, cached
normalized keys, and precomputed sort fields. The planner still decides from
records and effects, not from UI state.

## Reproduce

```sh
go test -run '^$' -bench 'BenchmarkSortFolderEntries|BenchmarkFolderFrame|BenchmarkOverviewFrame|BenchmarkSettingsFrame|BenchmarkBuildPlan' -benchmem -count=3 .

go tool mygo build -platform linux/amd64

.agents/skills/verifying-kasane/scripts/package-smoke.sh \
  build/linux-amd64/kasane \
  .amp/in/artifacts/perf/kasane.png \
  .amp/in/artifacts/perf/metrics.txt
```
