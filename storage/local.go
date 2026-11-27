package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"

	"agentaccount/document"
)

var (
	ErrInvalidKey = errors.New("invalid storage key")
	ErrNotFound   = errors.New("stored file not found")
)

var safeKey = regexp.MustCompile(`^[A-Za-z0-9_-]{8,160}$`)

var _ document.FileStore = (*Local)(nil)

type Local struct {
	root *os.Root
}

func OpenLocal(path string) (*Local, error) {
	if path == "" {
		return nil, fmt.Errorf("storage directory is required")
	}
	if info, err := os.Lstat(path); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("storage root must be a real directory")
		}
		if err := os.Chmod(path, 0o700); err != nil {
			return nil, err
		}
	} else if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(path, 0o700); err != nil {
			return nil, err
		}
		if err := os.Chmod(path, 0o700); err != nil {
			return nil, err
		}
	} else {
		return nil, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	return &Local{root: root}, nil
}

func (s *Local) Close() error { return s.root.Close() }

func (s *Local) Save(ctx context.Context, key string, source io.Reader, maxBytes int64) (document.StoredFile, error) {
	if !safeKey.MatchString(key) {
		return document.StoredFile{}, ErrInvalidKey
	}
	if maxBytes < 1 {
		return document.StoredFile{}, fmt.Errorf("maximum size must be positive")
	}
	random, err := randomKey()
	if err != nil {
		return document.StoredFile{}, err
	}
	temporary := ".upload-" + random
	file, err := s.root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return document.StoredFile{}, err
	}
	published := false
	defer func() {
		file.Close()
		if !published {
			_ = s.root.Remove(temporary)
		}
	}()
	hash := sha256.New()
	limited := &io.LimitedReader{R: &contextReader{ctx: ctx, reader: source}, N: maxBytes + 1}
	size, err := io.Copy(io.MultiWriter(file, hash), limited)
	if err != nil {
		return document.StoredFile{}, err
	}
	if size > maxBytes {
		return document.StoredFile{}, document.ErrFileTooLarge
	}
	if err := file.Sync(); err != nil {
		return document.StoredFile{}, err
	}
	if err := file.Close(); err != nil {
		return document.StoredFile{}, err
	}
	if err := s.root.Link(temporary, key); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return document.StoredFile{}, fmt.Errorf("storage key already exists: %w", err)
		}
		return document.StoredFile{}, err
	}
	if err := s.root.Remove(temporary); err != nil {
		_ = s.root.Remove(key)
		return document.StoredFile{}, err
	}
	published = true
	return document.StoredFile{ByteSize: size, SHA256: hex.EncodeToString(hash.Sum(nil))}, nil
}

func (s *Local) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	if !safeKey.MatchString(key) {
		return nil, ErrInvalidKey
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	info, err := s.root.Lstat(key)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrNotFound
	}
	file, err := s.root.Open(key)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() {
		file.Close()
		if err != nil {
			return nil, err
		}
		return nil, ErrNotFound
	}
	return file, nil
}

func (s *Local) Remove(ctx context.Context, key string) error {
	if !safeKey.MatchString(key) {
		return ErrInvalidKey
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	info, err := s.root.Lstat(key)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return ErrNotFound
	}
	return s.root.Remove(key)
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *contextReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(buffer)
}

func randomKey() (string, error) {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}
