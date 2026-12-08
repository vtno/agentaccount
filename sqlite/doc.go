// Package sqlite implements the persistence ports defined by accounting,
// party, and masterdata on top of embedded SQLite (modernc.org/sqlite) with
// versioned SQL migrations embedded from sqlite/migrations/.
//
// Entry point: Open(path) -> *Store.
//
// Boundary: hides all SQL schemas, transactions, and migration mechanics behind
// domain store interfaces.
package sqlite
