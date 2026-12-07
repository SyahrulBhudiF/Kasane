# Native design system

Kasane draws native MyGO views. The design system is a small set of presentation tokens and components shared by Overview, the folder review, History, and their modals. It is not a web component library: every control is a MyGO widget or base, so focus, keyboard input, accessibility, and platform metrics stay native.

## Theme and tokens

`applyTheme(c)` copies the system theme, keeps its light/dark choice and metrics, and sets the warm accent and focus color. `tokens(c)` then returns the concrete palette a screen renders. A screen never writes its own colors.

| Token | Light | Dark | Use |
| --- | --- | --- | --- |
| `bg` | `#fbf8f7` | `#171514` | Page background |
| `sidebar` | `#f2ecea` | `#1f1c1a` | Navigation surface |
| `card` | `#ffffff` | `#262220` | Neutral surface |
| `border` | `#e5ddda` | `#3b3430` | Dividers and card outlines |
| `ink` | `#21201e` | `#f4eeea` | Primary text |
| `muted` | `#625b57` | `#b8aaa2` | Secondary text and helper copy |
| `accent` | `#873f35` | `#e0a196` | Active navigation, primary actions, focus |
| `accentSoft` | `#ecd7d2` | `#3a2623` | Selected navigation row |
| `success` | `#e9eee6` / `#455844` | `#1f2b20` / `#b6d4ae` | Connected and completed |
| `warning` | `#f7efe1` / `#7a5a22` | `#2e2718` / `#e8c37c` | Checking, paused, needs attention |
| `danger` | `#f7e7e4` / `#8b3a30` | `#331f1c` / `#f0a89f` | Errors and destructive context |

The light and dark pairs target WCAG AA contrast for normal body text. The primary accent uses white text in light and dark ink in dark. Color is never the only signal: the sidebar has a text status ("Connected", "Reconnect needed", …), status cards carry a symbol and title, conflict rows say "Conflict", and diff rows say "Added", "Modified", or "Removed".

Spacing uses a 4px base with 8px (`gapS`), 12px (`gapM`), and 24px (`gapL`) component gaps; page padding is 34×32. Type is 36px page title, 17px subtitle, 19px section, 14px body, 13px small, and 12px micro. Cards use 12–15px radii. The palette carries these values, so a screen does not invent its own scale.

## Components

| Component | Consumers | Notes |
| --- | --- | --- |
| `pageHeader` | Overview, History | 36px title, 17px wrapped subtitle |
| `sectionTitle` | Activity, History sections | 19px section heading |
| `statusCard` | Connection, sync, history empty | Semantic tone, icon, title, detail, actions below the copy |
| `syncedFolderCard` | Overview | Keeps a long path and its actions on separate lines |
| `emptyState` | Overview when disconnected | Title plus a bordered empty message |
| `errorBanner` | Folder review, History | Rounded danger surface with wrapped copy |
| `helperText` | All screens | 13px muted wrapped copy |
| `modalHeader` | Connection, folder review, restore | 24px title and optional subtitle |
| `actionRow` | All modals and cards | 8px gap; native buttons |
| `listCard` / `listRow` / `divider` | Activity, History, restore preview | Stable row identity comes from the caller's `Key` |
| `progressRow` | Preview, transfer, restore | Spinner plus a text label; the text is the status |
| `iconCircle` | Status and folder cards | Decorative symbol beside the text |

The components take only presentation data and a callback for actions. They do not import storage, sync, history, a provider SDK, or analytics. Screens decide what data and actions to pass.

## Interaction

- **Buttons:** native `PrimaryButton` for the one main action, native `Button` for secondary actions, and the native alert dialog's destructive button for confirmation. The primary color is the warm accent in both appearances.
- **Focus:** native widgets draw the focus ring. Custom `ButtonBase` navigation items set `FocusRing(true)` with the palette focus color. The folder review focuses the Include field first; the focus ring is visible in the light capture.
- **Keyboard:** Tab reaches the sidebar, fields, list actions, and modal actions. Enter/Space activate buttons. Escape dismisses the folder review and restore preview. `TestHistoryKeyboardNavigation`, `TestFirstSyncPreviewIsReadOnly`, and `TestCancelStopsInFlightPreview` exercise these paths.
- **Disabled and busy:** actions disable while a folder picker, preview, transfer, comparison, or restore is busy. Progress is text plus a spinner, not only motion. The transfer capture shows the disabled primary action and the committed-count label.
- **Long content:** paths and titles wrap; list rows cap rendered entries; the page and modals scroll. The synced-folder card puts actions below a wrapped path so a long temp path cannot squeeze the buttons.

## Review fixture

`TestDesignSystemPreview` in `ui_components_preview_test.go` renders the shared components in light and dark at the minimum width. It is a test fixture, not a production window or a web frontend. It asserts labels, enabled and disabled actions, and both theme modes. Screens continue to use the existing stable keys for rows and panels that disappear and return.

## Native evidence

The following captures were inspected at the minimum window size (760×580) and the default size (1000×650):

- `overview-light.png`, `overview-hover.png`, `overview-default.png`: enabled primary/secondary actions, hover, long activity copy.
- `setup.png`: focused Include field, enabled primary action, wrapped path and helper copy.
- `review.png`: conflict choices, list rows, action row, and the scroll boundary.
- `transferring.png`: disabled primary action, busy progress, pause/stop actions.
- `completed.png`: long synced-folder path with actions below, activity rows.
- `history.png`, `history-default.png`: timeline, toolbar, list rows, and dividers.
- `history-dark.png`: the same History screen in a forced dark theme.
- `restore-preview-light.png`, `restore-preview-dark.png`: confirmation dialog, safety copy, replacement count, and primary/cancel actions.

The captures live in `.amp/in/artifacts/design-system/` in the development thread; they are evidence, not committed product assets.

## Current limits

- The app follows the system appearance. It has no in-app light/dark switch; the dark captures use a forced dark theme in the capture harness.
- Hover and pressed feedback come from native MyGO controls; the component fixture is headless and cannot assert paint-level hover.
- The design system covers the current Overview, folder review, History, connection, and restore surfaces. New screens should reuse these components before adding a new one.
