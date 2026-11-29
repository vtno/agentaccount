# Visual Style

This document translates the visual direction of [`ui-sample.jpg`](../../ui-sample.jpg) into a responsive accounting product. The reference supplies a mood—not a screen to copy. Preserve its soft surfaces, oversized rounded forms, bold numerals, black pills, and acid-lime accent while supporting dense financial information and accessible workflows.

## 1. Design principles

1. **Soft canvas, crisp records.** Use a cool light-gray workspace with white or charcoal cards and restrained borders.
2. **One vivid accent.** Lime marks the primary action, active selection, and small data highlights. It is not a wash behind every section.
3. **Numbers lead.** Balances and document totals use large, tightly tracked type; labels and accounting basis remain visible.
4. **Rounded, not toy-like.** Large card radii and pill controls coexist with aligned tables, precise decimals, and clear status language.
5. **Calm financial workflows.** Avoid decorative gradients, glass effects, excessive shadows, and playful motion around approvals or payments.
6. **Evidence before decoration.** OCR review, document relationships, validation, and totals take priority over promotional cards or illustrations.

## 2. Design tokens

These are initial tokens; verify final contrast in implementation.

```css
:root {
  color-scheme: light;

  --color-canvas: #f2f4ef;
  --color-surface: #ffffff;
  --color-surface-subtle: #f7f8f5;
  --color-ink: #181a17;
  --color-ink-muted: #62675f;
  --color-border: #dfe3da;
  --color-accent: #b7f500;
  --color-accent-soft: #efffcf;
  --color-dark-surface: #191b18;
  --color-on-dark: #ffffff;
  --color-danger: #b42318;
  --color-warning: #87510d;
  --color-success: #267548;
  --color-info: #315f9b;

  --radius-sm: 10px;
  --radius-md: 16px;
  --radius-lg: 24px;
  --radius-xl: 32px;
  --radius-pill: 999px;

  --space-1: 4px;
  --space-2: 8px;
  --space-3: 12px;
  --space-4: 16px;
  --space-5: 24px;
  --space-6: 32px;
  --space-7: 48px;

  --shadow-card: 0 8px 24px rgb(24 26 23 / 5%);
  --shadow-overlay: 0 20px 60px rgb(24 26 23 / 18%);
}
```

### Color usage

- Body text uses `--color-ink`; muted text still meets contrast requirements on its actual surface.
- Primary lime buttons use charcoal text, never white text on lime.
- Dark cards use white text and may include a restrained lime highlight.
- Red, amber, green, and blue communicate semantic status together with an icon or text label. Lime alone does not mean “paid” or “approved.”
- Borders and grouping do most of the structural work. Shadows are subtle and reserved for elevation or overlays.
- Do not introduce multiple competing neon colors or use the reference image's dark outer backdrop as the default application background.

## 3. Typography

Use a clean, highly legible sans-serif with tabular numeric support. A system-font stack is acceptable for the MVP; if a branded font is added, verify its license and Thai glyph coverage. Use a Thai-capable fallback without changing numeric alignment.

Set the root font size to 12px and express all component typography in rem units so the scale can change consistently.

| Role | Scale on a 12px root | Weight and treatment |
|---|---|---|
| Page title | 2.667–3.333rem | 650–700, tight letter spacing |
| Hero financial value | 3–4.667rem | 650–750, tabular numbers, responsive clamp |
| Card title / section heading | 1.5–2rem | 600–650 |
| Body / form value | 1–1.333rem | 400–500, comfortable line height |
| Table / supporting label | 1–1.167rem | 450–600; avoid low-contrast microtype |
| Button / status | 1–1.25rem | 600, concise labels |

- Use tabular lining numerals for tables, totals, quantities, tax, and payments.
- Align monetary decimals consistently and show `THB` or an approved `฿` treatment unambiguously.
- Use sentence case. Avoid all-cap headings except small, sparing overlines.
- Never rely on bold alone to distinguish an error or financial sign.

## 4. Application layout

### Desktop

- Persistent 224–256 px navigation rail, a fluid content area, and optional 320–400 px contextual/agent panel.
- Maximum readable content width around 1440 px; dense tables may use the full available workspace.
- Page header contains title, period/context, primary action, and secondary actions. Keep the primary action visually singular.
- Dashboard cards use a 12-column grid. Group related measures rather than filling every cell with a chart.
- Document detail and OCR review use split views where space allows. Evidence and totals should not compete for the same narrow column.

### Mobile and tablet

- Collapse navigation into a compact bar/drawer and move the agent into a full-height sheet.
- Stack summary cards and editor/totals panels; keep the main action reachable without covering content.
- Convert wide record tables into labeled cards when necessary. Do not hide financial columns without an accessible detail view.
- Preserve source evidence and OCR fields as switchable panes on small screens.

## 5. Core components

### Buttons and controls

- **Primary:** lime fill, charcoal text, pill shape; one primary action per local region.
- **Secondary:** white/subtle fill, charcoal text, thin border, pill shape.
- **Dark action:** charcoal fill and white text for major navigation/action bars, echoing the reference.
- **Destructive:** restrained danger treatment; never lime. Confirmation states use explicit wording such as “Void invoice.”
- Inputs have 12–16 px radii rather than fully pill-shaped multi-line fields. Labels remain visible; placeholders are examples, not labels.
- Desktop inputs and controls use a compact 36 × 36 CSS px minimum; mobile/touch controls retain a 44 × 44 CSS px minimum. All have clear hover, active, focus-visible, disabled, loading, and error states.

### Cards and summary values

Use 24–32 px radii and generous internal padding. A dashboard may include one charcoal feature card among mostly white cards. Large values always include a plain-language label and period/date basis.

Do not copy the reference's credit-card artwork. Translate its layered cards into sales, expense, outstanding, and cash-movement summaries with real accounting definitions.

### Tables and lists

- Use a quiet header, 44–52 px rows, clear alignment, and sticky headers for long datasets.
- Right-align quantities and money; left-align parties, descriptions, and document numbers.
- Display status as compact text/icon chips with accessible semantic colors.
- Filters are pill controls or compact fields above the table. Active filters are visible and removable.
- Pagination, selected filters, result count, and export scope are explicit. Export always includes all matching pages.

### Document editor

- Arrange party/date metadata in a calm top section, lines in an editable grid, and totals in a sticky summary card.
- Group tax, discount, withholding, and settlement under clear labels; do not visually merge expected net with actual payment.
- Show related-document chips near the header and provide a chronological relationship panel.
- Use inline validation next to fields and a summary at the top after failed submission/issue.

### Agent workbench

The agent panel resembles a focused review surface, not an unconstrained chat feed:

- Current task and company context at the top.
- Concise messages with linked records and structured field/total summaries.
- Proposed changes shown as a diff before material edits where practical.
- Consequential actions presented in a distinct confirmation card with exact amounts and consequences.
- Tool activity described in user terms (“Created expense draft”), not raw provider payloads or stack traces.
- Suggested next actions remain secondary to the web record and its normal controls.

### OCR and evidence review

Use equal visual weight for source evidence and editable data when space permits. Suggestions use a subtle accent-soft background; corrected/uncertain states use text and icons. Confidence, when present, is supporting metadata rather than a large score.

Zoom, rotate, page controls, and keyboard-accessible field navigation are required. Never cover receipt content with floating decorative elements.

### PDF preview

Present the preview on a neutral workspace with a white paper sheet and restrained page controls. Draft watermark, original/copy selection, and download status are unambiguous.

Generated PDFs prioritize legal/business readability over app styling: white paper, black text, compact tables, embedded Thai fonts, and limited accent use. Large mobile-style pills and dark app cards do not belong in printable financial documents.

## 6. Data visualization

- Use lime for the current/primary series and charcoal/gray for comparison. Semantic negative and positive values also carry signs and labels.
- Prefer simple bars, lines, and outstanding-balance lists. Avoid donut charts for values requiring precise comparison.
- Always label period, date basis, units, and whether values are issued, approved, or actual cash.
- Provide accessible text/table equivalents for charts.
- Keep open purchase commitments visually separate from approved expenses.

## 7. Iconography and imagery

Use a consistent simple outline icon set with rounded joins. Pair unfamiliar icons with labels. Company logos, stamps, signatures, and evidence images appear only in their functional contexts.

Avoid stock photography, coin illustrations, credit-card graphics, and decorative avatars as substitutes for accounting content. Empty states should offer a useful action such as “Create invoice” or “Add expense manually.”

## 8. Motion and feedback

- Use short 120–200 ms transitions for hover, panels, and tabs; respect reduced-motion preferences.
- Toasts confirm low-risk saves but do not replace persistent status on the record.
- Consequential operations show progress in place and prevent duplicate submission while preserving idempotent retry behavior.
- OCR and export jobs use honest queued/running/failed states, not fake progress percentages.
- Relationship changes and recalculated totals may use a brief subtle highlight; avoid celebratory animation for debt, rejection, or payment.

## 9. Accessibility acceptance

Target WCAG 2.2 AA:

- Verify text, icon, control, and focus contrast on every actual token combination.
- Provide full keyboard operation, logical focus order, visible focus, and accessible dialogs/sheets.
- Use semantic tables, headings, forms, status announcements, and error associations.
- Do not use color, position, or motion as the only carrier of meaning.
- Support 200% zoom and responsive reflow without loss of actions or financial information.
- Verify Thai and English wrapping, font rendering, screen-reader labels, and long counterparty names.

## 10. Visual review checklist

Review at minimum the dashboard, dense invoice editor, partial-payment state, expense approval, OCR correction, related-document history, and export builder. Test desktop and mobile, long Thai/English text, zero/negative adjustment values, empty/loading/error states, and keyboard-only operation.

The result should feel as bold and polished as `ui-sample.jpg`, but quieter, denser, and more explicit wherever financial interpretation matters.
