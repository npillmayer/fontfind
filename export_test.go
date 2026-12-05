package fontfind

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
)

func canonicalDir(t *testing.T, dir string) string {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

func assertNoFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("unexpected export artifacts: %v, %v", entries, err)
	}
}

func TestExportRetainedSnapshot(t *testing.T) {
	fsys := &obtainFS{data: bytes.Clone(goregular.TTF)}
	source := obtainSource(fsys)
	font, err := Obtain(nil, source)
	if err != nil {
		t.Fatal(err)
	}
	fsys.data[0] = 0xff
	fsys.err = fs.ErrNotExist
	dir := t.TempDir()
	file, err := font.Export(nil, filepath.Join(dir, "chosen.dat"))
	if err != nil || file != filepath.Join(canonicalDir(t, dir), "chosen.dat") {
		t.Fatalf("export: %q, %v", file, err)
	}
	data, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(data, goregular.TTF) || fsys.reads.Load() != 1 {
		t.Fatalf("export did not use snapshot: %v, reads=%d", err, fsys.reads.Load())
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("unexpected mode: %s", info.Mode())
	}
	if font.Source().provenance != source.Provenance() || font.Source().path != source.Path() || font.Source().localPath != "" {
		t.Fatal("export changed original provenance or inferred a source local path")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 || entries[0].Name() != "chosen.dat" {
		t.Fatalf("temporary file leaked: %v", entries)
	}
	// Identical contents still collide; exporting is not an implicit cache hit.
	if path, err := font.Export(nil, file); path != "" || !errors.Is(err, fs.ErrExist) {
		t.Fatalf("existing export overwritten: %q, %v", path, err)
	}
}

func TestExportProtectsExistingFilesAndSource(t *testing.T) {
	dir := t.TempDir()
	sourcePath := filepath.Join(dir, "source.ttf")
	if err := os.WriteFile(sourcePath, goregular.TTF, 0644); err != nil {
		t.Fatal(err)
	}
	var source ScalableFont
	source.SetFSWithProvenance(LocalDirFS(dir), "source.ttf", Provenance{Provider: ProviderFontconfig, Origin: sourcePath})
	font, err := Obtain(nil, source)
	if err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(dir, "existing.ttf")
	if err := os.WriteFile(existing, []byte("keep me"), 0644); err != nil {
		t.Fatal(err)
	}
	destinations := []string{sourcePath, existing, dir}
	hardlink := filepath.Join(dir, "source-alias.ttf")
	if err := os.Link(sourcePath, hardlink); err != nil {
		t.Fatal(err)
	}
	destinations = append(destinations, hardlink)
	for _, target := range []string{sourcePath, filepath.Join(dir, "absent.ttf")} {
		link := filepath.Join(dir, filepath.Base(target)+".link")
		if err := os.Symlink(target, link); err == nil {
			destinations = append(destinations, link)
		} else if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
	}
	for _, dest := range destinations {
		if path, err := font.Export(nil, dest); path != "" || !errors.Is(err, fs.ErrExist) {
			t.Fatalf("existing destination %q not rejected: %q, %v", dest, path, err)
		}
	}
	if data, _ := os.ReadFile(sourcePath); !bytes.Equal(data, goregular.TTF) {
		t.Fatal("source bytes changed")
	}
	if data, _ := os.ReadFile(existing); string(data) != "keep me" {
		t.Fatal("unrelated destination overwritten")
	}
	if local, known := source.LocalPath(); !known || local != sourcePath {
		t.Fatal("source path changed")
	}
}

func TestExportRelativePathsAndSymlinkTraversal(t *testing.T) {
	font := obtainedFixture(t)
	dir := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(cwd, filepath.Join(dir, "relative.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	path, err := font.Export(nil, rel)
	if err != nil || path != filepath.Join(canonicalDir(t, dir), "relative.ttf") {
		t.Fatalf("relative export: %q, %v", path, err)
	}
	child := filepath.Join(dir, "actual", "child")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(child, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("directory symlink unavailable")
		}
		t.Fatal(err)
	}
	// Do not use filepath.Join here: cleaning link/.. would change the target.
	destination := link + string(filepath.Separator) + ".." + string(filepath.Separator) + "linked.ttf"
	path, err = font.Export(nil, destination)
	if err != nil || path != filepath.Join(canonicalDir(t, filepath.Join(dir, "actual")), "linked.ttf") {
		t.Fatalf("symlink traversal changed: %q, %v", path, err)
	}
}

type interceptedExportFile struct {
	*os.File
	write func([]byte) (int, error)
	sync  func() error
	close func() error
}

func (f *interceptedExportFile) Write(data []byte) (int, error) {
	if f.write != nil {
		return f.write(data)
	}
	return f.File.Write(data)
}
func (f *interceptedExportFile) Sync() error {
	if f.sync != nil {
		return f.sync()
	}
	return f.File.Sync()
}
func (f *interceptedExportFile) Close() error {
	if f.close != nil {
		return f.close()
	}
	return f.File.Close()
}

func TestExportFailuresLeaveNoPartialDestination(t *testing.T) {
	font := obtainedFixture(t)
	broken := errors.New("controlled IO failure")
	for _, stage := range []string{"create", "write", "short write", "sync", "close", "publish", "cancel create", "cancel write", "cancel sync", "cancel close"} {
		t.Run(stage, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ops := diskExportOps()
			ops.createTemp = func(dir, pattern string) (exportFile, error) {
				if stage == "create" {
					return nil, broken
				}
				f, err := os.CreateTemp(dir, pattern)
				if err != nil {
					return nil, err
				}
				wrapped := &interceptedExportFile{File: f}
				switch stage {
				case "write":
					wrapped.write = func(data []byte) (int, error) { n, _ := f.Write(data[:20]); return n, broken }
				case "short write":
					wrapped.write = func(data []byte) (int, error) { return f.Write(data[:20]) }
				case "sync":
					wrapped.sync = func() error { return broken }
				case "close":
					wrapped.close = func() error { return errors.Join(f.Close(), broken) }
				case "cancel create":
					cancel()
				case "cancel write":
					wrapped.write = func(data []byte) (int, error) { n, err := f.Write(data); cancel(); return n, err }
				case "cancel sync":
					wrapped.sync = func() error { err := f.Sync(); cancel(); return err }
				case "cancel close":
					wrapped.close = func() error { err := f.Close(); cancel(); return err }
				}
				return wrapped, nil
			}
			ops.link = func(_, _ string) error {
				if stage != "publish" {
					t.Fatal("published after an earlier failure")
				}
				return broken
			}
			want := broken
			if stage == "short write" {
				want = io.ErrShortWrite
			} else if strings.HasPrefix(stage, "cancel") {
				want = context.Canceled
			}
			path, err := font.export(ctx, filepath.Join(dir, "face.ttf"), ops)
			if path != "" || !errors.Is(err, want) {
				t.Fatalf("failure result: %q, %v; want %v", path, err, want)
			}
			assertNoFiles(t, dir)
		})
	}
}

func TestExportPublicationAndCleanupErrors(t *testing.T) {
	font := obtainedFixture(t)
	for _, afterPublish := range []bool{false, true} {
		dir := t.TempDir()
		ops := diskExportOps()
		ops.remove = func(string) error { return fs.ErrPermission }
		if !afterPublish {
			ops.link = func(string, string) error { return fs.ErrInvalid }
		}
		path, err := font.export(nil, filepath.Join(dir, "face.ttf"), ops)
		if !errors.Is(err, fs.ErrPermission) || (path != "") != afterPublish {
			t.Fatalf("cleanup failure missing/ambiguous: %q, %v", path, err)
		}
		if afterPublish {
			data, readErr := os.ReadFile(path)
			if readErr != nil || !bytes.Equal(data, font.Bytes()) || !strings.Contains(err.Error(), "font exported") {
				t.Fatalf("published output not reported: %v", err)
			}
		} else if !errors.Is(err, fs.ErrInvalid) {
			t.Fatalf("publication error lost: %v", err)
		}
	}

	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ops := diskExportOps()
	ops.link = func(temp, destination string) error {
		data, err := os.ReadFile(temp)
		if err != nil || !bytes.Equal(data, font.Bytes()) {
			t.Fatal("publishing incomplete bytes")
		}
		if _, err := os.Stat(destination); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("destination visible before publication")
		}
		if err := os.Link(temp, destination); err != nil {
			return err
		}
		cancel() // too late to cancel a successful publication
		return nil
	}
	path, err := font.export(ctx, filepath.Join(dir, "face.ttf"), ops)
	if err != nil || path == "" {
		t.Fatalf("late cancellation hid completed output: %q, %v", path, err)
	}
}

func TestExportConcurrentCollision(t *testing.T) {
	font := obtainedFixture(t)
	dir := t.TempDir()
	destination := filepath.Join(dir, "face.ttf")
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			path, err := font.Export(nil, destination)
			if err == nil && path != "" {
				successes.Add(1)
			} else if !errors.Is(err, fs.ErrExist) || path != "" {
				t.Errorf("unexpected collision: %q, %v", path, err)
			}
		}()
	}
	wg.Wait()
	data, err := os.ReadFile(destination)
	entries, _ := os.ReadDir(dir)
	if successes.Load() != 1 || err != nil || !bytes.Equal(data, font.Bytes()) || len(entries) != 1 {
		t.Fatalf("concurrent export: successes=%d, entries=%v, error=%v", successes.Load(), entries, err)
	}
	// A competing writer between the initial check and publication wins without
	// its bytes being replaced or removed by the failed export.
	otherDir := t.TempDir()
	ops := diskExportOps()
	ops.link = func(temp, dest string) error {
		if err := os.WriteFile(dest, []byte("competing writer"), 0600); err != nil {
			return err
		}
		return os.Link(temp, dest)
	}
	path, err := font.export(nil, filepath.Join(otherDir, "face.ttf"), ops)
	data, _ = os.ReadFile(filepath.Join(otherDir, "face.ttf"))
	entries, _ = os.ReadDir(otherDir)
	if path != "" || !errors.Is(err, fs.ErrExist) || string(data) != "competing writer" || len(entries) != 1 {
		t.Fatalf("competing file overwritten/removed: %q, %v", path, err)
	}
}

func TestExportInvalidInputAndEarlyCancellation(t *testing.T) {
	font := obtainedFixture(t)
	dir := t.TempDir()
	for _, f := range []*ObtainedFont{nil, {}} {
		if f.Size() != 0 || f.Bytes() != nil || f.Source().path != "" {
			t.Fatal("zero-value accessors")
		}
		if path, err := f.Export(nil, filepath.Join(dir, "face.ttf")); path != "" || !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("empty obtained font exported: %q, %v", path, err)
		}
	}
	for _, dest := range []string{"", " ", ".", "..", dir + string(filepath.Separator)} {
		if path, err := font.Export(nil, dest); path != "" || !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("invalid destination %q: %q, %v", dest, path, err)
		}
	}
	if path, err := font.Export(nil, filepath.Join(dir, "missing", "face.ttf")); path != "" || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing parent created: %q, %v", path, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if path, err := font.Export(ctx, filepath.Join(dir, "face.ttf")); path != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled export: %q, %v", path, err)
	}
	assertNoFiles(t, dir)
}
