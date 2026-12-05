package fontfind

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"golang.org/x/image/font/gofont/goregular"
)

func TestManagedCacheSnapshotProvenanceAndReuse(t *testing.T) {
	c, err := NewCache(CacheOptions{Directory: filepath.Join(t.TempDir(), "new")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(c.Directory()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("construction wrote cache")
	}
	source := obtainSource(&obtainFS{data: goregular.TTF})
	for _, provider := range []Provider{ProviderFontconfig, ProviderGoogleFonts} {
		p := source.Provenance()
		p.Provider = provider
		source.SetFSWithProvenance(&obtainFS{data: goregular.TTF}, source.Path(), p)
		font, err := Obtain(nil, source)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 2 {
			got, err := c.Store(nil, font)
			if err != nil || got.Font.Size() != len(goregular.TTF) || (i == 1 && !got.Hit) {
				t.Fatalf("store: %+v, %v", got, err)
			}
			f := got.Font.Source()
			wantSource := SourceManagedCache
			if provider == ProviderGoogleFonts {
				wantSource = SourceDownloadCache
			}
			local, ok := f.LocalPath()
			if !ok || local != got.Path || !filepath.IsAbs(local) || f.Path() != filepath.Base(local) || f.Provenance().Provider != provider || f.Provenance().Source != wantSource || f.Provenance().Origin != p.Origin {
				t.Fatalf("cache provenance: %+v, %s", f.Provenance(), local)
			}
			data, err := f.ReadFontData()
			if err != nil || !bytes.Equal(data, goregular.TTF) {
				t.Fatal("wrong cached bytes", err)
			}
			original := font.Source()
			if _, ok := original.LocalPath(); ok {
				t.Fatal("inferred OS path for virtual input")
			}
			if original.Path() != source.Path() || original.Provenance() != p {
				t.Fatal("mutated input provenance")
			}
			data[0]++
			if !bytes.Equal(got.Font.Bytes(), goregular.TTF) {
				t.Fatal("snapshot aliased read buffer")
			}
		}
	}
}

func TestManagedCacheCorruptionCancellationAndConcurrentStores(t *testing.T) {
	c, _ := NewCache(CacheOptions{Directory: t.TempDir()})
	font := obtainedFixture(t)
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Store(nil, font); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got, err := c.Store(nil, font)
	if err != nil || !got.Hit {
		t.Fatal("reuse failed", err)
	}
	if err := os.WriteFile(got.Path, []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store(nil, font); !errors.Is(err, ErrInvalidCache) {
		t.Fatalf("corruption hidden: %v", err)
	}
	data, _ := os.ReadFile(got.Path)
	if string(data) != "partial" {
		t.Fatal("silently repaired corruption")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	canceled, _ := NewCache(CacheOptions{Directory: filepath.Join(t.TempDir(), "never")})
	if _, err := canceled.Store(ctx, font); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(canceled.Directory()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("canceled store created directory")
	}
	if err := os.Remove(got.Path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(t.TempDir(), "missing"), got.Path); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks unavailable")
		}
		t.Fatal(err)
	}
	if _, err := c.Store(nil, font); !errors.Is(err, ErrInvalidCache) {
		t.Fatalf("followed cache symlink: %v", err)
	}
}

func TestManagedCacheConfigurationAndReadFailure(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CACHE_HOME", root)
	t.Setenv("LOCALAPPDATA", root)
	base, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCache(CacheOptions{AppKey: "app"})
	if err != nil || c.Directory() != filepath.Join(base, "app", "fonts", "managed-v1") {
		t.Fatalf("default path: %v, %v", c, err)
	}
	for _, options := range []CacheOptions{{AppKey: "../escape"}, {AppKey: "app", Directory: "dir"}, {Directory: " "}, {Directory: "bad\x00dir"}} {
		if _, err := NewCache(options); !errors.Is(err, ErrInvalidRequest) {
			t.Fatal("invalid options accepted", err)
		}
	}
	if _, err := c.Obtain(nil, obtainSource(&obtainFS{err: fs.ErrPermission})); !errors.Is(err, fs.ErrPermission) {
		t.Fatal("read error lost", err)
	}
	if _, err := c.Obtain(nil, obtainSource(&obtainFS{data: []byte("ttcf collection")})); !errors.Is(err, ErrUnsupported) {
		t.Fatal("unsupported bytes cached", err)
	}
	if _, err := os.Stat(c.Directory()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("failed obtain wrote cache")
	}
	if _, err := c.Store(nil, nil); !errors.Is(err, ErrInvalidRequest) {
		t.Fatal(err)
	}
	var zero Cache
	if _, err := zero.Store(nil, obtainedFixture(t)); !errors.Is(err, ErrInvalidRequest) {
		t.Fatal(err)
	}
}

func TestManagedCacheRelativeDirectoryAndParentSymlink(t *testing.T) {
	root := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(cwd, filepath.Join(root, "relative-cache"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewCache(CacheOptions{Directory: rel})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Store(nil, obtainedFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	wantRoot, err := filepath.EvalSymlinks(filepath.Join(root, "relative-cache"))
	if err != nil || !strings.HasPrefix(got.Path, wantRoot+string(filepath.Separator)) {
		t.Fatal("relative cache misplaced", got.Path, err)
	}
	child := filepath.Join(root, "actual", "child")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(child, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks unavailable")
		}
		t.Fatal(err)
	}
	c, err = NewCache(CacheOptions{Directory: link + string(filepath.Separator) + ".." + string(filepath.Separator) + "cache"})
	if err != nil {
		t.Fatal(err)
	}
	got, err = c.Store(nil, obtainedFixture(t))
	wantRoot, pathErr := filepath.EvalSymlinks(filepath.Join(root, "actual", "cache"))
	if err != nil || pathErr != nil || !strings.HasPrefix(got.Path, wantRoot+string(filepath.Separator)) {
		t.Fatal("symlink traversal changed", got.Path, err, pathErr)
	}
}
