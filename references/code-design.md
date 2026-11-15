# Hexagonal Architecture and Code Design

This document defines the engineering boundaries for [the product specification](../SPEC.md). Choose concrete languages and frameworks before implementation; the dependency rules and verification requirements are stack-independent.

## 1. Architectural goal

Use **hexagonal architecture (ports and adapters)** so accounting rules can be tested without a browser, database, PDF library, OCR provider, or agent framework. The domain defines what a valid financial operation means. Application use cases coordinate it. Adapters translate external protocols and services.

The web UI and agent MUST call the same application use cases. Neither may implement a second version of financial rules or bypass authorization.

## 2. Module layout

Adapt names to the selected stack while preserving these boundaries:

```text
src/
  domain/
    model/                 # Aggregates, value objects, states, snapshots
    services/              # Document math, balances, allocation invariants
    policies/              # Transition and relationship rules
    errors/
  application/
    ports/in/              # Use-case interfaces and commands/queries
    ports/out/             # Repository, storage, PDF, OCR, clock, ID ports
    use-cases/             # Transactional application operations
    queries/               # Dashboard/list/export read models
    dto/
  adapters/
    inbound/
      http/                # JSON API, authentication, request validation
      agent/               # Typed agent tools mapped to use cases
    outbound/
      persistence/         # Repository implementations and migrations
      storage/             # Private evidence/object storage
      pdf/                 # Snapshot-to-PDF renderer
      ocr/                 # Optional provider behind an OCR port
      csv/                 # RFC 4180 CSV and package writer
  composition/             # Dependency wiring and runtime configuration
web/                       # Browser presentation; calls the public API only
scripts/
  check-architecture       # Single executable architecture-check entry point
```

`shared` is not a dumping ground. Only dependency-free primitives such as a decimal wrapper or result type may be shared; business concepts belong in `domain`.

## 3. Dependency rules

The architecture checker MUST enforce at least these rules:

| Module | May import | Must not import |
|---|---|---|
| `domain` | Domain modules and approved decimal/value libraries | Application, adapters, composition, web, framework/database/HTTP/OCR/PDF packages |
| `application` | Domain and its own ports/DTOs | Concrete adapters, composition, web, framework controllers, provider SDKs |
| Inbound adapters | Application input ports/DTOs and domain value objects where necessary | Outbound adapters, repositories, provider SDKs |
| Outbound adapters | Application output ports and domain/application DTOs | Inbound adapters, controllers, web |
| `web` | Public API client and presentation utilities | Domain internals, repositories, outbound adapters |
| `composition` | All modules for dependency injection | Business rules |

Additional rules:

1. Dependencies point inward. Adapters depend on ports; ports never depend on adapters.
2. One adapter MUST NOT import another. Composition wires collaboration.
3. Domain entities MUST NOT contain ORM annotations, serialization decorators, HTTP statuses, or UI state.
4. Agent and HTTP DTOs are validated at the boundary and mapped to explicit commands. Do not pass framework request objects into use cases.
5. Cross-module access uses declared public entry points; deep imports into another module's internals fail the check.
6. Generated code, migrations, and third-party vendored files may be narrowly excluded with a documented reason. Broad wildcard exclusions are not acceptable.

## 4. Domain design

### 4.1 Value objects

Use typed values for `CompanyId`, `DocumentId`, `DocumentNumber`, `Money`, `Quantity`, `TaxRate`, `LocalDate`, and relationship types. `Money` encapsulates decimal arithmetic and rejects implicit binary floating-point input.

Document totals are calculated by a domain service from lines, discounts, tax treatments, withholding, and a versioned rounding policy. Persist its output in the issued/approved calculation snapshot. UI calculations are previews only and MUST agree with backend fixtures.

### 4.2 Aggregates and invariants

- A document aggregate owns its lines, snapshots, status, and valid transitions.
- Payment creation/allocation enforces payment and document limits in one transactional use case.
- Goods receipt enforces line quantity limits against previously recorded receipts.
- Number assignment occurs only in the issue use case and uses atomic sequence advancement plus a uniqueness constraint.
- State methods reject invalid actions with typed domain errors; handlers do not silently repair financial records.
- Correction and reversal operations create traceable history rather than hard deletion.

### 4.3 Application ports

Initial input ports include:

- Manage contacts, items, projects, categories, and company settings.
- Create/update drafts, preview totals, issue/void documents, and convert quotations.
- Submit/approve/reject expenses and record receiving.
- Record/reverse payments and issue receipts from allocations.
- Request document PDF, dashboard/list queries, and accountant exports.
- Start OCR extraction and review suggestions when the bonus adapter is enabled.

Initial output ports include repositories/unit-of-work, private file storage, PDF renderer, OCR extractor, export writer, clock, ID generator, and audit/event recording. Port DTOs belong to the application and are not provider response types.

## 5. Use-case transaction rules

Each command MUST define its authorization, validation, transaction, idempotency, and audit behavior.

1. Authenticate the user and resolve company membership at the inbound boundary.
2. Authorize the exact action in the application layer. Agent identity adds context; it never grants permission.
3. Load and lock/versions-check aggregates as needed. Use optimistic version checks for editing and database constraints for final integrity.
4. Execute domain validation and state transitions.
5. Commit state, number/payment effects, and audit event atomically.
6. Perform retry-safe side effects through explicit jobs where atomicity with an external provider is impossible.

Issue, payment, and conversion commands accept a company-scoped idempotency key. A repeated key with the same payload returns the original outcome; the same key with a different payload is a conflict.

External OCR and PDF generation MUST NOT hold a financial database transaction open. Save issued snapshots first; generated artifacts are reproducible from those snapshots and a renderer version.

## 6. Adapter contracts

### HTTP

- Expose versioned, typed JSON endpoints and stable error codes.
- Represent decimals as strings and dates/timestamps unambiguously.
- Enforce company scope and request-size/media-type limits.
- Support idempotency keys on consequential commands.

### Agent

- Expose small, typed tools with the same command/query DTOs as HTTP.
- Return structured results, validation details, record version, and available next actions.
- Require the confirmation semantics in [usage.md](usage.md).

### Persistence

- Enforce company-scoped unique numbers, idempotency identities, foreign keys, and payment/line consistency constraints where practical.
- Use migrations and repository contract tests. ORM entities remain inside the persistence adapter.

### PDF

- Input is a frozen render model derived from an issued snapshot, plus language/original-copy options.
- Embed Thai-capable fonts, paginate predictably, and mark drafts clearly.
- Invoice, receipt, and PO output requirements follow [pdf-document-spec.md](../../pdf-document-spec.md).

### OCR

- OCR is optional and replaceable. Unsupported provider fields remain null.
- Normalize provider output into suggestions; never return provider-specific payloads to the domain.
- Enforce upload/privacy policy and retain provenance. Tests use recorded synthetic fixtures, not live AI output as an oracle.

### CSV

- Produce UTF-8 with BOM, RFC 4180 quoting, CRLF, ISO dates, exact decimal strings, stable headers, and deterministic rows.
- Neutralize spreadsheet formula interpretation for untrusted text without altering valid numeric cells.
- Follow [accounting-export.md](../../accounting-export.md) for granularity and reconciliation.

## 7. Error and concurrency semantics

Use a stable error taxonomy: validation failed, unauthenticated, forbidden, not found (without leaking cross-company existence), invalid transition, conflict/stale version, duplicate idempotency payload, provider unavailable, and internal error.

Users and agents receive actionable field details where safe. Internal provider secrets, private paths, stack traces, and confidential attachment content never appear in errors.

A stale edit returns a conflict and a fresh version/diff opportunity; it MUST NOT silently overwrite another user's work. Concurrent numbering and payments require integration tests against the real database, not only an in-memory repository.

## 8. Automated architecture integrity check

Architecture verification is a required project gate, not an optional lint suggestion.

### Versioned hook

Once the application toolchain exists, add executable `.githooks/pre-commit` with this behavior:

```sh
#!/bin/sh
set -eu
scripts/check-architecture
```

Provide the repository's standard setup command to run:

```sh
git config core.hooksPath .githooks
```

`scripts/check-architecture` MUST invoke the stack's import-boundary/static architecture tests against the whole current source tree, not only staged files. It exits nonzero on any forbidden dependency or public-entry-point violation. Setup documentation MUST make hook installation a required onboarding step.

### CI and local parity

CI MUST run the same `scripts/check-architecture` command on every pull request and main-branch build. This catches uninstalled hooks and bypassed local checks. The command should also run as part of the normal test task so contributors do not need to remember a separate invocation.

Select the concrete import-graph tool after choosing the implementation stack. Configure explicit allowed/denied module paths from Section 3, fail on new unclassified source modules, and keep exclusions minimal and reviewed. A naming-convention check alone is insufficient.

## 9. Verification strategy

- **Domain unit tests:** decimal math, discounts, VAT/withholding, rounding, allocation balances, duplicate recognition, and every valid/invalid state transition.
- **Application tests:** authorization, transactions, idempotency, optimistic conflicts, snapshot creation, and use-case behavior with fake ports.
- **Adapter contract tests:** repositories against the real database; private storage authorization; OCR normalization; PDF text/layout fixtures; CSV standards-parser round trips and spreadsheet-injection cases.
- **Integration tests:** concurrent unique numbering, payment retries, cross-company isolation, and export/report reconciliation across pagination.
- **End-to-end tests:** the seven acceptance scenarios in `SPEC.md`, through both HTTP and agent entry points for representative operations.
- **Architecture check:** local hook, normal test task, and CI as described above.

Tests MUST use fictional Thai/English fixtures. Do not commit the confidential examples or depend on a live OCR service for deterministic builds.

## 10. Implementation order

1. Select the stack and encode the architecture check before adding business modules.
2. Build decimal values, document math, state machines, and in-memory application tests.
3. Add persistence, company isolation, numbering, idempotency, and audit events.
4. Deliver the sell/buy vertical slices with PDF and CSV through the same use cases.
5. Add web and agent adapters, then receiving and adjustments required by the target flow.
6. Add OCR behind its port only after manual entry and review work end to end.
