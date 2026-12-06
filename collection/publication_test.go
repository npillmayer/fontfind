package collection

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/gobold"
)

type faultyStage struct {
	stagedFile
	mode  string
	fault error
}

func (f faultyStage) Write(b []byte) (int, error) {
	if f.mode == "write" {
		return 0, f.fault
	}
	if f.mode == "short" {
		return 0, nil
	}
	return f.stagedFile.Write(b)
}
func (f faultyStage) Sync() error {
	if f.mode == "sync" {
		return f.fault
	}
	return f.stagedFile.Sync()
}
func (f faultyStage) Close() error {
	err := f.stagedFile.Close()
	if f.mode == "close" {
		return errors.Join(err, f.fault)
	}
	return err
}

func TestCollectionPublicationFailureBoundaries(t *testing.T) {
	for _, mode := range []string{"create-font", "write", "short", "sync", "close", "create-mapping", "link", "create-inventory", "rename-inventory", "rename-mapping", "cleanup", "unlock", "cancel-before", "cancel-after-font", "cancel-before-mapping", "cancel-after-mapping", "prune", "pruned-inventory"} {
		t.Run(mode, func(t *testing.T) {
			r, o, h := fixture(t)
			// Begin with just the regular font; the next run changes to bold.
			r.Fallbacks = nil
			r.Rules = nil
			old, err := Collect(nil, r, o, h)
			if err != nil {
				t.Fatal(err)
			}
			before := read(t, old.MappingPath)
			r.Default = Source{Path: "assets/bold.dat"}
			o.Prune = true
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			fault := errors.New("controlled " + mode)
			ops := diskOps()
			base := ops
			creates, inventoryRenames := 0, 0
			ops.create = func(dir, pattern string) (stagedFile, error) {
				creates++
				if (mode == "create-font" && creates == 1) || (mode == "create-mapping" && creates == 2) || (mode == "create-inventory" && creates == 3) {
					return nil, fault
				}
				file, err := base.create(dir, pattern)
				if err != nil {
					return nil, err
				}
				if creates == 1 && (mode == "write" || mode == "short" || mode == "sync" || mode == "close") {
					return faultyStage{file, mode, fault}, nil
				}
				return file, nil
			}
			ops.link = func(src, dst string) error {
				if mode == "link" {
					return fault
				}
				err := base.link(src, dst)
				if mode == "cancel-after-font" {
					cancel()
				}
				return err
			}
			ops.rename = func(src, dst string) error {
				if filepath.Base(dst) == ".fontfind-owned.json" {
					inventoryRenames++
					if mode == "rename-inventory" || (mode == "pruned-inventory" && inventoryRenames == 2) {
						return fault
					}
					if mode == "cancel-before-mapping" {
						err := base.rename(src, dst)
						cancel()
						return err
					}
				}
				if filepath.Base(dst) == "fonts.yaml" {
					if mode == "rename-mapping" {
						return fault
					}
					if mode == "cancel-after-mapping" {
						err := base.rename(src, dst)
						cancel()
						return err
					}
				}
				return base.rename(src, dst)
			}
			ops.remove = func(path string) error {
				if mode == "cleanup" && strings.HasSuffix(path, ".tmp") && filepath.Base(filepath.Dir(path)) == "fonts" {
					// Report a cleanup failure only after mapping publication, so it
					// exercises the result contract rather than inventory staging.
					if !bytes.Equal(read(t, old.MappingPath), before) {
						_ = base.remove(path)
						return fault
					}
				}
				if mode == "unlock" && filepath.Base(path) == ".fontfind-collect.lock" {
					_ = base.remove(path)
					return fault
				}
				if mode == "prune" && strings.HasSuffix(path, ".ttf") {
					return fault
				}
				return base.remove(path)
			}
			if mode == "cancel-before" {
				cancel()
			}
			got, err := collect(ctx, r, o, h, ops)
			want := fault
			if mode == "short" {
				want = io.ErrShortWrite
			}
			if strings.HasPrefix(mode, "cancel-") {
				want = context.Canceled
			}
			if !errors.Is(err, want) {
				t.Fatalf("lost cause %v: %v", want, err)
			}
			late := mode == "cleanup" || mode == "unlock" || mode == "cancel-after-mapping" || mode == "prune" || mode == "pruned-inventory"
			if late {
				if got.Publication != Published || !strings.Contains(err.Error(), "subsequent failure") {
					t.Fatal("late status", got, err)
				}
				checkMapping(t, got)
			} else {
				if got.Publication != NotPublished || !bytes.Equal(read(t, old.MappingPath), before) {
					t.Fatal("pre-commit changed mapping", got, err)
				}
				checkMapping(t, old)
			}
			// Every published font, referenced or not, is complete.
			files, e := os.ReadDir(filepath.Join(o.OutputDir, "fonts"))
			if e != nil {
				t.Fatal(e)
			}
			for _, file := range files {
				if strings.HasSuffix(file.Name(), ".tmp") {
					t.Fatal("temporary leaked", file.Name())
				}
				if strings.HasSuffix(file.Name(), ".ttf") && file.Name() != filepath.Base(old.Entries[0].Path) {
					if !bytes.Equal(read(t, filepath.Join(o.OutputDir, "fonts", file.Name())), gobold.TTF) {
						t.Fatal("partial new font")
					}
				}
			}
		})
	}
}

func TestCollectionFailedCommitConservativeInventory(t *testing.T) {
	r, o, h := fixture(t)
	r.Fallbacks = nil
	r.Rules = nil
	old, err := Collect(nil, r, o, h)
	if err != nil {
		t.Fatal(err)
	}
	r.Default = Source{Path: "assets/bold.dat"}
	ops := diskOps()
	rename := ops.rename
	fault := errors.New("mapping commit failed")
	ops.rename = func(src, dst string) error {
		if filepath.Base(dst) == "fonts.yaml" {
			return fault
		}
		return rename(src, dst)
	}
	got, err := collect(context.Background(), r, o, h, ops)
	if !errors.Is(err, fault) || got.Publication != NotPublished {
		t.Fatal(got, err)
	}
	inv, _, err := readInventory(filepath.Join(o.OutputDir, "fonts", ".fontfind-owned.json"))
	if err != nil || len(inv.Files) != 2 {
		t.Fatal("prior ownership lost", inv, err)
	}
	checkMapping(t, old)
	// Retrying may now reuse the new object and safely prune the old one.
	o.Prune = true
	retry, err := Collect(nil, r, o, h)
	if err != nil || len(retry.Reused) != 1 || len(retry.Pruned) != 1 {
		t.Fatal(retry, err)
	}
}

func TestCollectionLockConcurrencyAndExplicitRecovery(t *testing.T) {
	r, o, h := fixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	ops := diskOps()
	create := ops.create
	first := true
	ops.create = func(dir, pattern string) (stagedFile, error) {
		if first {
			first = false
			close(entered)
			<-release
		}
		return create(dir, pattern)
	}
	type outcome struct {
		r   Result
		err error
	}
	done := make(chan outcome, 1)
	go func() { got, err := collect(context.Background(), r, o, h, ops); done <- outcome{got, err} }()
	<-entered
	// The losing operation must fail before reading sources or catalogs.
	busy, err := Collect(nil, r, o, &testIO{})
	if !errors.Is(err, ErrBusy) || busy.Publication != NotPublished {
		close(release)
		t.Fatal(busy, err)
	}
	close(release)
	finished := <-done
	if finished.err != nil {
		t.Fatal(finished.err)
	}
	lock := filepath.Join(o.OutputDir, ".fontfind-collect.lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := Collect(nil, r, o, h); !errors.Is(err, ErrBusy) {
		t.Fatal("stole stale lock", err)
	}
	// Explicit operator recovery, after confirming the prior writer is gone.
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	got, err := Collect(nil, r, o, h)
	if err != nil || got.Publication != Unchanged {
		t.Fatal(got, err)
	}
}

func TestCollectionLateCancellationWithoutPruneDoesNotUndoCommit(t *testing.T) {
	r, o, h := fixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ops := diskOps()
	rename := ops.rename
	ops.rename = func(src, dst string) error {
		err := rename(src, dst)
		if filepath.Base(dst) == "fonts.yaml" {
			cancel()
		}
		return err
	}
	got, err := collect(ctx, r, o, h, ops)
	if err != nil || got.Publication != Published {
		t.Fatal(got, err)
	}
	checkMapping(t, got)
}

func TestCollectionFailedRunDoesNotClaimUntrackedObjects(t *testing.T) {
	r, o, h := fixture(t)
	ops := diskOps()
	link := ops.link
	calls := 0
	fault := errors.New("second link failed")
	ops.link = func(src, dst string) error {
		calls++
		if calls == 2 {
			return fault
		}
		return link(src, dst)
	}
	got, err := collect(context.Background(), r, o, h, ops)
	if !errors.Is(err, fault) || len(got.Created) != 1 {
		t.Fatal(got, err)
	}
	if _, err := os.Stat(filepath.Join(o.OutputDir, "fonts.yaml")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("mapping committed", err)
	}
	firstCreated := filepath.Base(got.Created[0])
	retry, err := Collect(nil, r, o, h)
	if err != nil || len(retry.Reused) != 1 {
		t.Fatal(retry, err)
	}
	inv, _, err := readInventory(filepath.Join(o.OutputDir, "fonts", ".fontfind-owned.json"))
	if err != nil || inv.Files[firstCreated] != "" {
		t.Fatal("uncertain ownership claimed", inv, err)
	}
}

func TestCollectionRejectsUnrecognizedInventory(t *testing.T) {
	for _, data := range []string{`null`, `{}`, `{"files":{}}`, `{"version":1}`, `{"version":1,"files":null}`, `{"version":2,"files":{}}`, `{"version":1,"files":{},"extra":true}`} {
		t.Run(data, func(t *testing.T) {
			r, o, h := fixture(t)
			if err := os.Mkdir(filepath.Join(o.OutputDir, "fonts"), 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(o.OutputDir, "fonts", ".fontfind-owned.json")
			write(t, path, []byte(data))
			got, err := Collect(nil, r, o, h)
			if err == nil || got.Publication != NotPublished || string(read(t, path)) != data {
				t.Fatal(got, err)
			}
		})
	}
}
