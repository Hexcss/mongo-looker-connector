# Administration console

The React and TypeScript console ships inside the Go binary at `/admin/`. Vite emits self-contained production assets into `internal/console/static`. The gateway and Docker builds work from a fresh checkout with only Go. The browser uses the same-origin administration endpoints through the private console launcher.

## Design system

The console uses Radix Themes with the light, jade and slate palettes. Inter, Lucide icons and the styles ship with the application. The hosted sign-in page uses native HTML with the same typography and identity so signing in does not require the console bundle.

| Change | Source |
| --- | --- |
| Navigation, language, account and mobile drawer | [main.tsx](src/main.tsx) |
| Buttons, status badges, error callouts, dialogs and icons | [ui.tsx](src/ui.tsx) |
| Typography, spacing, surfaces and focus states | [style.css](src/style.css) |
| Editor and preview layout | [workbench.css](src/workbench.css) |
| Responsive team and key tables | [InventoryTable.tsx](src/InventoryTable.tsx) and [inventories.css](src/inventories.css) |
| Sign-in and operator access | [Login page](../internal/hosted/login.html) and [styles](../internal/hosted/login.css) |

Use the shared components for actions and feedback. Keep native controls for forms and preserve visible labels in their accessible names. Add Spanish strings to [es.json](src/es.json) or the sign-in dictionary for new copy. Keep focus visible and test long names in both languages.

The [vector mark](../connector/icon.svg) builds to `/admin/mark.svg`. Render it as a 40 × 40 transparent [PNG](../connector/icon.png) for the Looker Studio manifest. Pin the manifest to the commit containing the export. Only the mark and Inter font are served from the console asset directory before sign-in.

The browser suite includes keyboard checks, preservation of unsaved edits, mobile navigation, responsive layouts and axe-core checks on the login, workspace, admin screens and connection form. Use the [workspace screenshot](../docs/images/pipeline-workspace.png) as a visual reference. Use synthetic data for screenshots.

## Change the interface

Use Node 22.12 or newer and run these commands from the repository root.

```sh
npm --prefix frontend ci
npm --prefix frontend run build
npm --prefix frontend exec -- playwright install chromium
npm --prefix frontend test
go test ./internal/console
```

Commit the rebuilt assets alongside the source. After committing or on CI, rebuild and check for a clean output directory.

```sh
npm --prefix frontend run build
git diff --exit-code -- internal/console/static
```

The Chromium tests serve the production bundle on a temporary loopback port and supply a synthetic administration API. They exercise connection creation, credential rotation, multi-database allowlists, editing, deletion, preview validation, numeric precision, mobile layout, token scopes and revocation. No cloud or database credentials are needed.

## Verify a running gateway

Sign in with an allowlisted gcloud account as described in the [administration guide](../docs/administration.md). The test starts a private loopback launcher, consumes the single-use link in a fresh browser session, and stops the launcher when finished. It reads the connection directory and token inventory, then runs a one-row query. It prints the check outcome without logging session links or returned data. The connection, database and collection settings are optional and default to the first available namespace.

```sh
export PROJECT_ID='your-project-id'
export OPERATOR_ACCOUNT='your-allowlisted-account'
MLC_SMOKE_CONNECTION=demo \
MLC_SMOKE_DATABASE=mlc-sandbox \
MLC_SMOKE_COLLECTION=orders \
npm --prefix frontend run smoke
```

To exercise a local fixture that already serves the console and administration API, supply its loopback `/admin/` address in `MLC_CONSOLE_URL`.

### Verify the hosted join editor

With the seeded sandbox and its Terraform-managed index available, use the operator environment variables above and set `HOSTED_CONSOLE_URL` to the console origin.

```sh
MLC_SMOKE_JOINS=1 node frontend/tests/hosted-smoke.js
```

The browser joins the authorized `orders` and `shipping_zones` collections, verifies both regions and checks the execution statistics for a filter on `amount`. Set `MLC_UI_SCREENSHOT_DIR` to an existing directory to capture the measured plan.
