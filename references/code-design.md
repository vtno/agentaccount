# Go Code Design: Granular Domains Around a Global Registry

This document defines the implementation approach for [the product specification](../SPEC.md). The implementation language is Go.

## 1. Design decision

Build a **modular monolith with business-domain packages**. `accounting` is the company-wide registry and cross-domain coordination package; it is not a container for every business rule.

Use hexagonal architecture through code dependencies rather than a technical folder hierarchy:

- Domain packages own their models, invariants, calculations, and local use cases.
- Each package defines small ports for the external capabilities it consumes.
- `accounting` maintains the global catalog of business records and coordinates operations spanning domains.
- Adapters import domain packages and satisfy their ports.
- Domain packages do not import adapters, HTTP frameworks, database drivers, PDF libraries, OCR SDKs, or UI code.
- `main` constructs adapters and injects them into the use cases.

Do not create separate `domain`, `application`, `ports/in`, `ports/out`, `adapters/inbound`, and `adapters/outbound` trees. Go packages express the boundaries directly.

## 2. Domain map

Start with these business capabilities:

```text
go.mod
money/                  # Exact monetary and quantity values
tax/                    # VAT, withholding, tax treatments, rounding inputs
party/                  # Company, customer, supplier, membership identity
masterdata/             # Items, projects, categories, payment accounts
document/               # Shared document model, lines, snapshots, relationships
sales/                  # Quotations, invoices, receipts, sales adjustments
purchase/               # Purchase orders and goods receiving
expense/                # Supplier bills, categories, approval, OCR review
payment/                # Payments, allocations, settlement, reversals
accounting/             # Global registry, cross-domain workflows, reporting queries
cmd/agentaccount/
  main.go
```

Add adapter packages such as `sqlite`, `httpapi`, `agent`, `pdf`, `xlsxexport`, and `ocr` only when implementing those capabilities. This layout describes package responsibilities, not a required filename convention.

### Package responsibilities and allowed internal imports

| Package | Owns | May import from this module |
|---|---|---|
| `money` | `Money`, `Quantity`, exact arithmetic, minor-unit conversion | Nothing |
| `tax` | Tax treatments/rates, VAT and withholding calculations, rounding policy | `money` |
| `party` | Company/contact identity, roles, addresses, payment terms | Nothing |
| `masterdata` | Reusable items, projects, expense categories, payment accounts | `money`, `tax`, `party` |
| `document` | Document identity/type/status, lines, totals, snapshots, numbering rules, typed relationships, evidence references | `money`, `tax`, `party` |
| `sales` | Quotation/invoice/receipt behavior, conversion, sales adjustments | `document`, `money`, `tax`, `party` |
| `purchase` | Purchase-order behavior and receiving quantities | `document`, `money`, `tax`, `party` |
| `expense` | Supplier bill behavior, category allocation, approval, OCR suggestions/review | `document`, `money`, `tax`, `party` |
| `payment` | Incoming/outgoing payments, allocations, withholding settlement, reversals | `document`, `money` |
| `accounting` | Registry entries, cross-domain authorization/coordination, balances, dashboard and export queries | All domain packages above |

These are business packages, not microservices. They share one executable and one transaction boundary where required.

Rules:

1. A domain package does not import `accounting`; the dependency points toward the registry coordinator.
2. `sales`, `purchase`, `expense`, and `payment` do not import one another. They interact through document references and `accounting` workflows.
3. Shared code must represent a real shared business concept. Do not add `util`, `common`, or `shared` packages for unrelated helpers.
4. Keep package APIs focused. Other packages use exported domain operations rather than mutating exported structs field by field.
5. Do not create placeholder subpackages for future features. Add a capability package only when it has behavior to own.

## 3. The global accounting registry

“Global” means **one company-wide catalog of business records**, not a process-global Go variable, singleton, or service locator.

The registry gives the application a consistent way to answer:

- What documents, expenses, payments, receiving records, and adjustments exist?
- What is each record's current status and source revision?
- How are records related?
- Which records belong in a dashboard, outstanding-balance view, audit trail, or accountant export?

A logical registry entry contains at least:

```go
type Entry struct {
    ID            EntryID
    CompanyID     party.CompanyID
    RecordType    RecordType
    RecordID      string
    DocumentNumber string
    Status        string
    OccurredOn    time.Time
    SourceRevision uint64
}
```

The exact fields can evolve with query requirements. Registry entries contain catalog/search metadata and references, not a second mutable copy of every financial value. Issued snapshots and payment records remain the financial sources of truth.

The registry is **not**:

- A double-entry ledger or a claim of accounting compliance.
- An event-sourcing requirement; ordinary state plus audit events is sufficient.
- A reason to make reporting eventually consistent.
- A God object that implements calculations belonging to another domain.

Draft creation, issuance, approval, payment, void/reversal, and other registered mutations update the source record and its registry entry atomically. The initial SQL adapter should use one database transaction for this. Dashboard and export queries can use the registry and read models, but their totals must reconcile with source records.

## 4. Business behavior stays in its domain

Use meaningful Go types and exact financial arithmetic. Keep finalized THB amounts in integer minor units or an exact decimal type; never use `float64` for financial values.

Examples of domain ownership:

```go
// document
func CalculateTotals(lines []Line, policy tax.RoundingPolicy) (Totals, error)
func (d *Document) ValidateForIssue() error

// sales
func (i *Invoice) Issue(input IssueInput) error
func NewInvoiceFromQuotation(q Quotation, input ConversionInput) (Invoice, error)

// expense
func (e *Expense) Submit(actor party.Actor) error
func (e *Expense) Approve(actor party.Actor) error

// payment
func (p *Payment) Allocate(target document.Ref, amount money.Money) error
```

These operations validate state and return typed errors. They do not write SQL, render JSON, call a provider, or know about HTTP status codes.

`payment` allocates against a typed `document.Ref`; it does not import `sales` or `expense`. An `accounting` use case loads the target, verifies that its type/status can accept payment, invokes the payment behavior, and registers the result atomically.

## 5. Ports and use cases

### Ports belong to their consumer

Define small interfaces next to the package and use case that needs them. Illustrative ports include:

- `sales.Store`: load/save sales drafts and retrieve source quotations for conversion.
- `purchase.Store`: persist purchase orders and receiving records.
- `expense.Store`: persist expense drafts, approval decisions, and OCR review provenance.
- `payment.Store`: load payment history needed to validate allocations.
- `document.NumberSource`: allocate company/type document numbers under concurrency.
- `document.FileStore`: store and open private evidence.
- `document.PDFRenderer`: render a frozen document snapshot.
- `expense.OCRExtractor`: turn supplier evidence into untrusted suggestions.
- `accounting.RegistryStore`: atomically persist a source mutation, registry entry/revision, and audit event.
- `accounting.ExportReader`: read complete, deterministic report rows for selected filters.

Use core domain types in these contracts. Provider-specific request/response structs never cross a port.

A single SQL adapter type MAY satisfy several small store interfaces. `main` can inject the same SQL store into sales, payment, and registry use cases without creating a generic repository or leaking a SQL transaction handle into domain code.

### Prefer focused use-case types

Avoid one large `Service` containing every dependency. Use cohesive types or functions for workflows such as:

- `sales.IssueInvoice`
- `sales.ConvertQuotation`
- `expense.SubmitExpense`
- `accounting.RecordPayment`
- `accounting.IssueReceipt`
- `accounting.CreateExport`

Constructor injection provides exactly the ports each workflow needs:

```go
type RecordPayment struct {
    registry RegistryStore
    payments payment.Store
}

func NewRecordPayment(registry RegistryStore, payments payment.Store) *RecordPayment
```

Do not build a global registry of services, a plugin system, a service locator, or a dependency-injection framework. Pass `context.Context` to I/O-bound use cases and port methods. Pure calculations do not need a context.

### Adapters satisfy ports implicitly

Add compile-time assertions next to concrete implementations:

```go
var _ document.PDFRenderer = (*Renderer)(nil)
var _ expense.OCRExtractor = (*Extractor)(nil)
```

The compiler proves interface satisfaction; adapter tests prove behavior. Adapters should not import one another. `main` wires collaborations through core use cases.

## 6. Transaction and consistency rules

Each command defines its authorization, validation, transaction, idempotency, and audit behavior:

1. Authenticate the user and resolve company membership at the inbound adapter.
2. Authorize the exact action in the core use case. Agent identity adds context; it never grants permission.
3. Load required records and check source revisions where concurrent edits are possible.
4. Execute validation and state transitions in the owning domain package.
5. Through one business-oriented store operation, atomically persist the source mutation, registry update, number/payment effects, and audit event.
6. Run external PDF/OCR work outside the financial database transaction.

Issue, payment, and conversion commands accept a company-scoped idempotency key. Repeating a key with the same payload returns the original result; reusing it with a different payload returns a conflict.

Database constraints remain the final protection for unique document numbers, registry record identity, idempotency, relationships, and payment limits. A stale edit returns a conflict rather than overwriting another user's work.

Avoid generic `Repository[T]`, CRUD interfaces for every entity, `UnitOfWork`, event buses, and separate DTO hierarchies unless a concrete requirement justifies one.

## 7. Adapter responsibilities

### Persistence

Start with the simplest suitable SQL database and `database/sql` unless another choice is justified. Keep SQL, rows, migrations, and driver errors inside the persistence adapter. Use store contract tests against the real database for atomic registration, unique numbering, idempotent payment, company isolation, and concurrency.

### HTTP and agent

- Translate transport input into domain/use-case commands and return stable, typed errors.
- Encode money as decimal strings and dates unambiguously.
- Validate upload media types and request sizes at the edge.
- Keep authorization and business rules in the core rather than duplicating them in handlers or agent tools.
- HTTP and agent entry points call the same domain or `accounting` use cases.
- Follow [usage.md](usage.md) for confirmations and agent behavior.

Transport structs are allowed where JSON or tool schemas need a different representation. Do not create parallel DTOs solely to move data between domain packages.

### PDF and XLSX

PDF rendering consumes an issued `document.Snapshot`; it never rereads mutable contacts or recomputes historical totals. Follow [pdf-document-spec.md](../../pdf-document-spec.md).

XLSX output uses a mature pure-Go workbook library selected through an implementation spike. Do not hand-write Office Open XML. The adapter consumes the reconciled export read model and writes every worksheet according to the self-contained schema in [data.md](data.md). It must preserve identifiers as text, prevent untrusted strings from becoming formulas, and produce deterministic rows at satang precision. CSV output is out of scope for the MVP.

### OCR

Keep OCR behind `expense.OCRExtractor`. Normalize provider responses into suggestions with provenance and optional confidence. Tests use synthetic recorded responses, not live AI output. Provider failure returns a typed unavailable/invalid-result error and leaves manual entry usable.

## 8. Architecture integrity without a structural linter

Verify **Go package dependencies and behavior**, not folder names.

### Ordinary Go architecture test

Add `architecture_test.go` as a normal Go test. Use `go list -json ./...` to build the module's package-import graph and assert the rules in Section 2:

- `money` and `party` have no internal domain dependencies.
- Domain packages import only their allowed business packages.
- No domain package imports `accounting`, an adapter, `cmd`, or a provider SDK.
- `sales`, `purchase`, `expense`, and `payment` do not import one another.
- Non-standard-library external dependencies are explicitly allowlisted per package, such as an approved decimal package for `money`.

Keep the allowed-import graph in the test next to a short explanation of each external exception. The test checks import paths and package behavior, not filenames or directory depth, and requires no third-party architecture linter.

Compile-time port assertions and tests with handwritten in-memory fakes provide the other checks: adapters satisfy contracts, and business use cases run without concrete infrastructure.

### Pre-commit hook

Add executable `.githooks/pre-commit`:

```sh
#!/bin/sh
set -eu
go test ./...
```

Configure the hook locally with:

```sh
git config core.hooksPath .githooks
```

The architecture test runs as part of the normal Go test command; there is no separate `scripts/check-architecture` tool. CI runs the same `go test ./...` command so an uninstalled or bypassed hook cannot skip the check.

## 9. Testing strategy

- **Domain unit tests:** exact money/tax calculations, document totals, sales/expense/payment transitions, receiving quantities, and registry invariants. Use table-driven tests.
- **Use-case tests:** authorization, idempotency, stale revisions, snapshots, relationships, and atomic port calls with small handwritten fakes.
- **Registry tests:** unique record identity, source revision/status agreement, relationship queries, and no duplicate sale/expense recognition.
- **Adapter tests:** real-database contracts, private file access, PDF text/layout, XLSX workbook structure/cell types/spreadsheet safety, and deterministic OCR normalization.
- **Integration tests:** concurrent numbering/payments, source-plus-registry atomicity, cross-company isolation, and export/report reconciliation across pagination.
- **End-to-end tests:** the acceptance scenarios in `SPEC.md`, including representative HTTP and agent operations.
- **Architecture test:** package imports, run automatically with `go test ./...` locally and in CI.

Tests MUST use fictional Thai/English fixtures. Do not commit confidential examples or require live OCR for deterministic builds. Verify XLSX files by parsing them again and opening representative fixtures in Excel and LibreOffice.

## 10. Implementation order

1. Initialize the Go module. Implement `money` and `tax` with table-driven arithmetic and rounding tests.
2. Add `party` and `document` identities, lines, snapshots, totals, relationships, and issue validation.
3. Implement the first domain behaviors in `sales`, `expense`, and `payment`, using handwritten in-memory port fakes.
4. Define the `accounting` registry and cross-domain issue/payment workflows; test registry/source consistency before adding infrastructure.
5. Add the package-import architecture test and pre-commit hook.
6. Implement the SQL adapter and prove atomic registration, unique numbering, payment idempotency, and company isolation.
7. Deliver invoice and expense vertical slices, followed by PDF and XLSX adapters.
8. Add HTTP and agent entry points over the same use cases, then complete purchasing, receiving, and adjustment workflows.
9. Add OCR behind `expense.OCRExtractor` after manual entry and review work end to end.

New behavior should first be placed in its owning business package. `accounting` should grow only where company-wide registration, coordination, or reporting genuinely crosses domain boundaries.
