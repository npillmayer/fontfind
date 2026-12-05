package fontcache

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

type failedFile struct {
	*os.File
	stage  string
	broken error
	cancel context.CancelFunc
}

func (f *failedFile) Write(p []byte) (int, error) {
	if f.stage == "short" {
		return f.File.Write(p[:1])
	}
	if f.stage == "write" {
		n, _ := f.File.Write(p[:1])
		return n, f.broken
	}
	return f.File.Write(p)
}
func (f *failedFile) Sync() error {
	if f.stage == "sync" {
		return f.broken
	}
	return f.File.Sync()
}
func (f *failedFile) Close() error {
	err := f.File.Close()
	if f.stage == "close" {
		return errors.Join(err, f.broken)
	}
	if f.stage == "cancel" {
		f.cancel()
	}
	return err
}

func TestCachePublicationFailuresAndCleanup(t *testing.T) {
	for _, stage := range []string{"create", "write", "short", "sync", "close", "link", "cleanup", "cancel"} {
		t.Run(stage, func(t *testing.T) {
			root := t.TempDir()
			path := filepath.Join(root, "object")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			broken := errors.New("controlled failure")
			ops := diskOps()
			ops.create = func(dir, pattern string) (stagedFile, error) {
				if stage == "create" {
					return nil, broken
				}
				f, err := os.CreateTemp(dir, pattern)
				if err != nil {
					return nil, err
				}
				return &failedFile{File: f, stage: stage, broken: broken, cancel: cancel}, nil
			}
			if stage == "link" || stage == "cleanup" {
				ops.link = func(string, string) error { return broken }
			}
			if stage == "cleanup" {
				ops.remove = func(string) error { return fs.ErrPermission }
			}
			_, err := publishWith(ctx, path, []byte("complete data"), ops)
			want := broken
			if stage == "short" {
				want = io.ErrShortWrite
			}
			if stage == "cancel" {
				want = context.Canceled
			}
			if !errors.Is(err, want) {
				t.Fatalf("lost %s cause: %v", stage, err)
			}
			if stage == "cleanup" && !errors.Is(err, fs.ErrPermission) {
				t.Fatal("cleanup cause lost", err)
			}
			if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("failed publication created object")
			}
			entries, _ := os.ReadDir(root)
			if stage != "cleanup" && len(entries) != 0 {
				t.Fatal("temporary artifacts", entries)
			}
		})
	}
}

func TestCacheReferencesAndIntegrity(t *testing.T) {
	root := t.TempDir()
	ctx := context.Background()
	data := []byte("validated by caller")
	if _, _, err := Lookup(root, "url-version"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	path, hit, err := Store(ctx, root, data)
	if err != nil || hit {
		t.Fatal(err)
	}
	if err := Remember(ctx, root, "url-version", data); err != nil {
		t.Fatal(err)
	}
	got, location, err := Lookup(root, "url-version")
	if err != nil || string(got) != string(data) || path != location {
		t.Fatal("reference mismatch", err)
	}
	if err := Remember(ctx, root, "url-version", []byte("different")); !errors.Is(err, ErrCorrupt) {
		t.Fatal("conflicting reference accepted", err)
	}
	if err := os.WriteFile(path, []byte("modified"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Lookup(root, "url-version"); !errors.Is(err, ErrCorrupt) {
		t.Fatal("corruption accepted", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Lookup(root, "url-version"); !errors.Is(err, ErrCorrupt) || errors.Is(err, fs.ErrNotExist) {
		t.Fatal("dangling ref treated as ordinary miss", err)
	}
	if err := os.WriteFile(referencePath(root, "url-version"), []byte("../escape"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Lookup(root, "url-version"); !errors.Is(err, ErrCorrupt) {
		t.Fatal("unsafe reference accepted", err)
	}
}
