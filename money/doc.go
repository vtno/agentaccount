// Package money provides exact integer-backed monetary amounts (Money, minor
// units) and arbitrary-scale quantities (Decimal) with deterministic rounding.
//
// Invariants:
//   - No floating-point financial arithmetic anywhere in the codebase.
//   - Zero internal or external dependencies (stdlib only).
package money
