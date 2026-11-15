# Agent-First and Web Usage

This document defines how people and agents use [Kimi Accounting](../SPEC.md). The product combines a conversational workbench with a conventional accounting web app: the agent reduces data entry, while visible records and explicit review preserve user control.

## 1. Interaction principles

1. **One capability, two interfaces.** Every core agent action uses the same application use case as the web app. No core workflow is UI-only or agent-only.
2. **Visible work.** The agent links every created or changed object to a web view and summarizes material values, totals, status, and next actions.
3. **Draft by default.** Incomplete information produces questions or a draft, not guessed financial facts. OCR values are suggestions until reviewed.
4. **Explicit consequences.** Issuance, approval, payment recording, void/reversal, and sensitive export require clear authorization and, where specified below, confirmation.
5. **No permission escalation.** The agent acts as an authenticated user with a company/role context. It cannot approve, pay, export, or administer beyond that user's permissions.
6. **Recoverable interaction.** Editable drafts can be revised. Consequential operations use idempotency keys, stale-version detection, and auditable correction paths.
7. **Manual fallback.** Every OCR or agent-assisted task remains possible through ordinary forms and uploads.

## 2. Agent interface

Expose a versioned set of typed tools through the selected agent integration (for example, an MCP adapter or equivalent tool API). The adapter maps tools to application commands/queries; it does not access repositories directly.

### 2.1 Tool contract

Every tool definition includes:

- A stable action-oriented name, JSON-schema input/output, required role, and whether it is read-only, drafting, or consequential.
- `company_id` resolved from an authorized session rather than trusted from free-form text.
- Decimal strings, ISO dates, stable IDs, and explicit enums.
- For edits, the expected aggregate `version`.
- For issuance, conversion, payment, void/reversal, and other retry-sensitive commands, a company-scoped `idempotency_key`.
- Structured errors with field paths, safe remediation text, and current state/version when relevant.
- Results containing record IDs, human-readable summaries, web links, material totals/status, and valid next actions.

Tools MUST NOT accept arbitrary SQL, arbitrary file paths, provider credentials, or a requested actor/role. Agent prompts and uploaded documents are untrusted input, not authorization.

### 2.2 Initial tool groups

| Group | Representative tools |
|---|---|
| Discovery | `get_dashboard`, `search_documents`, `get_document`, `list_outstanding`, `get_audit_history` |
| Master data | `list_contacts`, `create_contact`, `list_items`, `list_categories`, `list_projects` |
| Sell | `create_sales_draft`, `update_sales_draft`, `preview_document_totals`, `convert_quotation`, `issue_document` |
| Buy | `create_purchase_draft`, `record_goods_receipt`, `create_expense_draft`, `link_expense_to_purchase_order` |
| Expense review | `submit_expense`, `approve_expense`, `reject_expense` |
| Settlement | `preview_payment_allocation`, `record_payment`, `reverse_payment`, `issue_receipt` |
| Output | `get_document_pdf`, `preview_accountant_export`, `create_accountant_export`, `get_export_status` |
| Bonus OCR | `upload_supplier_evidence`, `start_ocr_extraction`, `get_ocr_suggestions`, `apply_reviewed_suggestions` |

Names may be adapted to the integration, but read/preview and commit operations MUST remain distinguishable.

### 2.3 Agent behavior

For a task such as “add this supplier bill,” the agent SHOULD:

1. Resolve or request the company and supplier; never silently merge ambiguous contacts.
2. Inspect evidence and create a draft with known fields only.
3. Show extracted/entered date, document number, lines/category, subtotal, VAT, withholding, gross, and net.
4. Identify missing or conflicting values and ask focused questions.
5. Save or update the draft and return its review link.
6. Submit only when requested and valid. A different authorized approver reviews it unless self-approval is explicitly enabled.
7. Record payment only as a separate, confirmed action.

The agent MUST NOT infer that an uploaded receipt proves the company's own payment, mark an invoice paid because a receipt PDF exists, or use a purchase order and its bill as two expenses.

## 3. Confirmation and permission model

| Action | Minimum capability | Interaction requirement |
|---|---|---|
| Search, dashboard, draft preview | Authenticated company member with view access | No confirmation |
| Create/edit a draft | Prepare/edit permission | Summarize saved changes |
| Issue or void a document | Issue/void permission | Explicit confirmation with number/type, party, total, and consequence |
| Submit an expense | Preparer permission | Show validation result and totals |
| Approve/reject an expense | Approver permission | Explicit confirmation; rejection requires a reason |
| Record/reverse a payment | Payment permission | Explicit confirmation with direction, amount, date, allocations, and withholding |
| Generate a draft PDF | View/prepare permission | Mark output as draft |
| Download an issued PDF | Document view permission | No extra confirmation within authorized session |
| Export accountant data | Export permission | Preview filters/row counts; confirm if sensitive optional fields are included |
| Start third-party OCR | Evidence upload permission plus privacy policy | Disclose provider processing when required by product policy |

All consequential actions create an audit event containing both the acting user and agent/session context. A chat message alone does not override role or self-approval policy.

## 4. Web information architecture

Use a persistent left navigation on desktop and compact navigation on smaller screens:

- **Overview** — financial measures, outstanding work, recent activity, and agent entry point.
- **Sell** — quotations, invoices, tax documents/receipts, adjustments, customers, and outstanding receivables.
- **Buy** — purchase orders, receiving, supplier bills/expenses, suppliers, and outstanding payables.
- **Expenses** — review queue, categories, evidence, and OCR/manual entry.
- **Payments** — incoming/outgoing payments, allocations, references, and evidence.
- **Reports & Export** — reconciled summaries and the accountant XLSX workbook.
- **Contacts & Items** — customers, suppliers, products/services, and projects.
- **Settings** — company profile, roles, numbering, document output, privacy, and integrations.

Global search finds document numbers, parties, and references within the active company. A persistent “Ask agent / Create with agent” action opens the workbench without hiding current context.

## 5. Core screens

### 5.1 Overview dashboard

Display separate cards and trends for:

- Issued sales and signed adjustments.
- Approved expenses and signed adjustments.
- Incoming and outgoing actual payments.
- Outstanding receivables and payables.
- Open purchase commitments, clearly excluded from expenses.

Every measure labels its period and date basis. Cash movement is not called a bank balance; issued sales minus approved expenses is not called profit. Clicking a measure opens the underlying filtered records.

Include actionable queues: drafts, expenses awaiting review, overdue invoices/bills, failed OCR jobs, and recent exports. Agent suggestions are informational until the user invokes an action.

### 5.2 Document lists and details

Lists provide search, date/status/party/project filters, sorting, pagination, totals appropriate to the filter, and bulk selection only for supported safe actions. Columns include number, date, party/project, total, outstanding, and status as relevant.

A detail view contains:

- Primary status plus independent approval/settlement states.
- Party and document snapshot, lines, tax/withholding, totals, and balance.
- Related documents and payments in a chronological relationship view.
- Evidence, PDF preview/download, and audit history.
- Actions valid for the current state and role; invalid actions are explained rather than merely hidden when useful for discoverability.

### 5.3 Editor and preview

Use editable line rows with description, item, category where needed, quantity, unit, price, discount, and tax. Keep a sticky totals panel for subtotal, discount, taxable base, VAT, gross, withholding, expected net, actual paid/received, and outstanding.

Save draft and preview are always available for valid partial drafts. Issue is a separate action. The PDF preview uses the same snapshot/totals as the final renderer, and draft previews carry a visible draft marker.

### 5.4 OCR review

Use a split view with the original image/PDF on one side and editable fields/lines on the other. Selecting a suggestion SHOULD highlight its source region when the provider supplies trustworthy coordinates.

Clearly distinguish suggested, accepted, corrected, rejected, and missing fields. Show confidence only when supplied. Parsing failure produces a useful retry/manual-entry state, not an empty dead end. Approval and payment controls remain outside the extraction step.

### 5.5 Accountant export

The export builder includes company, inclusive period, date basis, time zone, document type/status filters, optional sensitive fields, and workbook schema version. Before generation, show included worksheets, row granularity, estimated/document counts, and exclusions.

After generation, show per-sheet row counts, summary totals, reconciliation status, schema version, generation time, and download expiry. The download is one `.xlsx` workbook containing the `ExpenseReport` and supporting worksheets described in [data.md](data.md). Exports include all matching rows, not only the visible page. CSV output is not offered in the MVP.

## 6. End-to-end workflows

### Sell

1. User asks the agent or uses the form to create a quotation/invoice.
2. The system resolves the customer, lines, dates, tax, discount, and withholding; user reviews totals.
3. An accepted quotation can become a linked invoice draft. Editing the draft leaves the quotation unchanged.
4. Authorized user confirms issue; the system assigns a number and freezes the snapshot.
5. User downloads/shares the PDF outside any real delivery integration.
6. User previews and confirms each payment allocation. The invoice shows partial or settled status from allocations.
7. Authorized user issues a receipt linked to actual allocation(s), then downloads its PDF. Adjustments link to the original rather than editing it.

### Buy

1. User creates and issues a PO PDF. No expense or payment is created.
2. For goods, user records one or more receiving events; services can skip this step.
3. User manually enters or uploads a supplier bill. The agent/OCR assists with a draft.
4. User reviews categories, source document details, evidence, links, and totals, then submits.
5. Authorized approver approves or rejects. Only approved expenses enter approved-expense reporting.
6. User separately confirms supplier payment allocations. PO and bill relationships remain visible without duplicate totals.

### OCR failure or absence

The user opens the same expense editor, enters all fields manually, attaches evidence if available, and continues through review. No core acceptance path depends on an OCR provider being available.

## 7. Conversational example

```text
User: Add this receipt as an expense and link it to PO-2026-001.
Agent: I found one matching PO for [fictional supplier]. The receipt total is
       1,070.00 THB, including 70.00 THB VAT. The supplier document date is
       2026-11-14. I left the category unresolved because “Office” and
       “Software” are both plausible. Which category should I use?
User: Software.
Agent: Draft EXP-DRAFT-042 is ready for review: Software, taxable base
       1,000.00 THB, VAT 70.00 THB, total 1,070.00 THB. It is linked to
       PO-2026-001 and has not been submitted or paid. [Review expense]
```

The agent does not call approval or payment tools unless separately requested, authorized, and confirmed.

## 8. Accessibility and operational feedback

- All workflows support keyboard use, visible focus, labeled fields, readable errors, and status text beyond color.
- Long-running OCR/export jobs expose queued/running/succeeded/failed states and can be revisited after navigation.
- Destructive and irreversible actions state their consequence and require a reason where applicable.
- The UI uses fictional/redacted data in demonstrations and never exposes private evidence through public links.
- Responsive layouts preserve review and approval usability on mobile; dense tables may become labeled record cards rather than forcing unreadable horizontal compression.
