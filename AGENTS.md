# Agent Instructions

Repository conventions and workflow rules for coding agents working on `agentaccount`.

## Architecture & References

Read the relevant reference docs before making non-trivial changes:

- [SPEC.md](SPEC.md) — product requirements and accounting rules
- [STATUS.md](STATUS.md) — current implementation status
- [references/code-design.md](references/code-design.md) — package boundaries and dependency rules (enforced by `architecture_test.go`)
- [references/tech-stack.md](references/tech-stack.md) — Go single-binary stack, `html/template`, htmx, plain CSS (no Node build step)
- [references/style.md](references/style.md) — design tokens and UI guidelines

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
