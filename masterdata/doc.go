// Package masterdata owns reference catalogs for Items, Projects, Categories,
// and PaymentAccounts, each behind a narrow caller-defined store interface.
//
// Entry points: Items, Projects, Categories, and PaymentAccounts services.
//
// Boundary: imports only stdlib, money, tax, and party.
package masterdata
