#!/usr/bin/env bash
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT_DIR"

ADDR="${ADDR:-127.0.0.1:8080}"
DB_PATH="${DB_PATH:-$ROOT_DIR/agentaccount.db}"
STORAGE_DIR="${STORAGE_DIR:-$ROOT_DIR/storage}"
BIN_PATH="$ROOT_DIR/agentaccount"

go build -o "$BIN_PATH" ./cmd/agentaccount

if [ ! -f "$DB_PATH" ]; then
  "$BIN_PATH" seed -db "$DB_PATH" -storage-dir "$STORAGE_DIR"
fi

exec "$BIN_PATH" serve -addr "$ADDR" -db "$DB_PATH" -storage-dir "$STORAGE_DIR" "$@"
