package storage_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"agentaccount/document"
	"agentaccount/storage"
)

func TestLocalSaveOpenAndNoOverwrite(t *testing.T) {
	ctx := context.Background()
	directory := filepath.Join(t.TempDir(), "private")
	store, err := storage.OpenLocal(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	content := []byte("synthetic evidence")
	stored, err := store.Save(ctx, "att_opaque-key", bytes.NewReader(content), 1024)
	if err != nil {
		t.Fatal(err)
	}
	if stored.ByteSize != int64(len(content)) || stored.SHA256 != fmt.Sprintf("%x", sha256.Sum256(content)) {
		t.Fatalf("stored metadata = %+v", stored)
	}
	file, err := store.Open(ctx, "att_opaque-key")
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, content) {
		t.Fatalf("content = %q", actual)
	}
	if _, err := store.Save(ctx, "att_opaque-key", bytes.NewReader([]byte("replacement")), 1024); err == nil {
		t.Fatal("existing key was overwritten")
	}
	info, err := os.Stat(filepath.Join(directory, "att_opaque-key"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %o", info.Mode().Perm())
	}
	rootInfo, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if rootInfo.Mode().Perm() != 0o700 {
		t.Fatalf("directory mode = %o", rootInfo.Mode().Perm())
	}
	matches, err := filepath.Glob(filepath.Join(directory, ".upload-*"))
	if err != nil || len(matches) != 0 {
		t.Fatalf("temporary files = %v, %v", matches, err)
	}
}

func TestLocalLimitsAndRejectsUnsafeFiles(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	store, err := storage.OpenLocal(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Save(ctx, "att_too-large", bytes.NewReader([]byte("12345")), 4); !errors.Is(err, document.ErrFileTooLarge) {
		t.Fatalf("oversize error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(directory, "att_too-large")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("oversize file remains: %v", err)
	}
	for _, key := range []string{"../escape", "short", "nested/key", "att key"} {
		if _, err := store.Save(ctx, key, bytes.NewReader(nil), 4); !errors.Is(err, storage.ErrInvalidKey) {
			t.Fatalf("key %q error = %v", key, err)
		}
	}
	if err := os.WriteFile(filepath.Join(directory, "target-file"), []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target-file", filepath.Join(directory, "att_symlink")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Open(ctx, "att_symlink"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("symlink error = %v", err)
	}
}

func TestLocalRemoveOnlyRemovesRegularStoredFile(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	store, err := storage.OpenLocal(directory)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err := store.Save(ctx, "att_cleanup", bytes.NewReader([]byte("data")), 4); err != nil {
		t.Fatal(err)
	}
	if err := store.Remove(ctx, "att_cleanup"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Open(ctx, "att_cleanup"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("removed file error = %v", err)
	}
	if err := store.Remove(ctx, "att_cleanup"); err != nil {
		t.Fatalf("repeated cleanup = %v", err)
	}
}
