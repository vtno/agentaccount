# Agent Instructions

Repository conventions and workflow rules for coding agents working on `agentaccount`.

## Deep-Module Navigation (Read Only What You Need)

Every package has a `doc.go` summarizing its responsibility, entry points, and import boundary (enforced by `architecture_test.go`). Start by reading the relevant package's `doc.go` and only open the files for your slice:

| If you are changing... | Start here (read these first) |
| --- | --- |
| Money / VAT / WHT math | `money/doc.go`, `tax/doc.go` |
| Shared lines, totals, numbering, attachments | `document/doc.go` |
| Expenses (supplier bills) | `expense/doc.go`, `accounting/expenses.go`, `httpapi/web.go`, `httpapi/templates/{list,detail,editor}.html` |
| Purchases & goods receiving | `purchase/doc.go`, `accounting/purchases.go`, `httpapi/purchases*.go`, `httpapi/templates/purchase*.html` |
| Sales, fiscal docs & credit/debit notes | `sales/doc.go`, `accounting/sales*.go`, `httpapi/sales*.go`, `httpapi/templates/sales*.html` |
| Supplier & incoming payments / payables | `payment/doc.go`, `accounting/{payments,incoming_payments}.go`, `httpapi/{payments,incoming_payments}*.go`, `httpapi/templates/{payables,payment,incoming_payment,payments_list}.html` |
| Overview dashboard | `accounting/dashboard.go`, `httpapi/dashboard*.go`, `httpapi/templates/dashboard.html` |
| Contacts & master data | `party/doc.go`, `masterdata/doc.go`, `httpapi/{contacts,masterdata}*.go`, `httpapi/templates/{contacts,masterdata}.html` |
| Company & numbering settings | `accounting/company_settings.go`, `httpapi/settings*.go`, `httpapi/templates/settings.html` |
| Accountant XLSX exports | `accounting/export.go`, `xlsxexport/renderer.go`, `httpapi/exports*.go`, `httpapi/templates/exports.html` |
| PDF generation | `pdf/doc.go`, `accounting/{sales,purchase}_pdfs.go` |
| SQLite schema / persistence | `sqlite/doc.go`, `sqlite/migrations/` |
| Agent CLI commands | `agent/doc.go`, `agent/cli.go` |
| Styling / CSS | `httpapi/static/css/tokens.css`, `base.css`, `layout.css`, `components/*.css`, `pages/*.css` |

## Architecture & References

Read the relevant reference docs before making non-trivial changes:

- [SPEC.md](SPEC.md) — product requirements and accounting rules
- [STATUS.md](STATUS.md) — current implementation status
- [references/code-design.md](references/code-design.md) — package boundaries and dependency rules (enforced by `architecture_test.go`)
- [references/tech-stack.md](references/tech-stack.md) — Go single-binary stack, `html/template`, htmx, plain CSS (no Node build step)
- [references/style.md](references/style.md) — design tokens and UI guidelines

## HTTP & Routing Conventions (`httpapi/`)

- **Routing (`httpapi/router.go`):** Register routes on `webRouter` (browser UI) or `apiRouter` (`/api/v1/`) using `.Use(...)` for composable middleware (session/bearer auth, trailing-slash normalization, etc.), `.Mount(...)` for per-feature route modules (`*WebRoutes` / `*APIRoutes`), and `.Group(...)` / `.Subrouter(...)` for prefix scoping.
- **Single handler per route:** Every `Get` / `Post` / `Put` / `Patch` / `PostMultipart` route must map to its own dedicated handler. Do not switch internally on `r.Method` inside handlers, and use `r.PathValue(...)` instead of manual `strings.Split` sub-routers.
- **Per-feature page view structs:** Define each page's template view struct next to its `*_web.go` handler, embedding `basePage` (and `evidencePage` when rendering attachments). Keep `basePage` strictly to cross-cutting layout/navigation/error fields.
- **Shared template partials:** Put reusable HTML fragments (`pagination`, `active-filters`, `filtered-totals`, `page-size-field`) in `httpapi/templates/partials.html`.

## Frontend & CSS Conventions

- **No frontend build tools** — keep CSS and JS plain, browser-native, and embedded via Go `embed.FS`.
- Stylesheets live under `httpapi/static/css/` and use native CSS Cascade Layers (`@layer tokens, base, layout, components, pages, utilities;`) loaded via `<link rel="stylesheet">` tags:
  - `tokens.css`, `base.css`, `layout.css`
  - `components/*.css` — shared UI primitives
  - `pages/*.css` — page-specific styles
- Format CSS files with Prettier (`npx prettier --write "httpapi/static/css/**/*.css"`) when editing stylesheets.

## Verification

Before opening or marking a PR ready for review, verify the change end-to-end:

- Build and test:
  ```sh
  go build -o /dev/null ./cmd/agentaccount
  go test ./...
  ```
- Run targeted end-to-end checks matching the change (HTTP API / CLI / real-browser checks).

## Pull Requests & Merging

- **Branch & PR workflow:** Do not push directly to `main`. Work on a descriptive feature branch (e.g., `feat/...`, `fix/...`, `refactor/...`, `docs/...`) and open a PR (start as a draft PR when iterating or awaiting verification).
- **End-to-end proof required:** Every PR description must include concrete proof that the change works end-to-end — exact commands run, test output summary, and observed behavior (not just "tests pass").
- **Visual / UI changes require screenshots:** Any PR that touches templates, CSS, layout, PDF rendering, or browser behavior **must** include screenshots in the PR (and before/after comparison against `main` for refactors or visual fixes, covering desktop and mobile viewports when responsive layout is affected).
- **Merge strategy:** Use **squash merge** (`gh pr merge --squash --delete-branch`) once verified and approved, and delete the feature branch after merging.
