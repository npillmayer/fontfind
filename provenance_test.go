package fontfind_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/fallbackfont"
)

type mappedFS struct {
	fs.FS
	path  string
	calls int
}

func (f *mappedFS) LocalPath(string) (string, bool) {
	f.calls++
	return f.path, true
}

func TestProvenanceReplacementAndAccessors(t *testing.T) {
	root := t.TempDir()
	name := "Chosen Font.ttf"
	localPath := filepath.Join(root, name)
	if err := os.WriteFile(localPath, []byte("host"), 0600); err != nil {
		t.Fatal(err)
	}
	virtual := fstest.MapFS{name: &fstest.MapFile{Data: []byte("virtual")}}
	want := fontfind.Provenance{Provider: fontfind.ProviderFontconfig, Origin: localPath}
	f := fontfind.ScalableFont{Name: "request pattern"}
	f.SetFSWithProvenance(fontfind.LocalDirFS(root), name, want)
	want.Source = fontfind.SourceLocalFile
	if p, ok := f.LocalPath(); !ok || p != localPath || f.Provenance() != want {
		t.Fatalf("initial provenance = %+v, local = %q, %v", f.Provenance(), p, ok)
	}
	copy := f.Provenance()
	copy.Origin = "changed by caller"
	if f.Provenance() != want {
		t.Fatal("accessor allowed mutation of the resource's provenance")
	}
	// An absolute origin and even an existing same-named host file do not
	// confer local provenance on a virtual or opaque filesystem.
	for _, fsys := range []fs.FS{virtual, os.DirFS(root)} {
		f.SetFSWithProvenance(fsys, name, fontfind.Provenance{
			Provider: fontfind.ProviderFontconfig, Origin: localPath,
		})
		if p, ok := f.LocalPath(); ok || p != "" || f.Provenance().Source != fontfind.SourceFilesystem {
			t.Fatalf("opaque FS inferred host provenance: %+v, %q, %v", f.Provenance(), p, ok)
		}
	}
	f.SetFSWithProvenance(fontfind.LocalDirFS(root), name, want)
	f.SetFS(virtual, name)
	if p, ok := f.LocalPath(); ok || p != "" || f.Provenance() != (fontfind.Provenance{Source: fontfind.SourceFilesystem}) {
		t.Fatalf("SetFS retained old provenance: %+v, %q, %v", f.Provenance(), p, ok)
	}
	if data, err := f.ReadFontData(); err != nil || string(data) != "virtual" {
		t.Fatalf("replacement bytes = %q, %v", data, err)
	}
	f.SetFS(nil, "")
	if f.Provenance() != (fontfind.Provenance{}) {
		t.Fatal("clearing resource retained provenance")
	}

	// Explicit capabilities are consulted once at binding; getters are pure.
	// A nil embedded FS would panic if binding or access tried to open a file.
	for _, path := range []string{localPath, name} {
		fsys := &mappedFS{path: path}
		f.SetFS(fsys, name)
		for range 3 {
			p, ok := f.LocalPath()
			if ok != filepath.IsAbs(path) || (ok && p != path) {
				t.Fatalf("capability path %q accepted incorrectly: %q, %v", path, p, ok)
			}
			_ = f.Provenance()
		}
		if fsys.calls != 1 {
			t.Fatalf("mapping invoked %d times, want one binding call", fsys.calls)
		}
	}
}

func TestLocalDirFSAnchorsRelativeRoot(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.Mkdir("fonts", 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("fonts/Chosen.ttf", []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	var f fontfind.ScalableFont
	f.SetFS(fontfind.LocalDirFS("fonts"), "Chosen.ttf")
	p, ok := f.LocalPath()
	if !ok || !filepath.IsAbs(p) {
		t.Fatalf("relative root has no absolute backing location: %q", p)
	}
	t.Chdir(t.TempDir())
	data, err := f.ReadFontData()
	if err != nil || string(data) != "original" {
		t.Fatalf("Chdir moved the resource: %q, %v", data, err)
	}
	if data, err := os.ReadFile(p); err != nil || string(data) != "original" {
		t.Fatalf("local path moved: %q, %v", data, err)
	}
}

func TestLocalDirFSPreservesSymlinkTraversal(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "actual", "child"), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "actual", "Font.ttf"), []byte("target"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "Font.ttf"), []byte("wrong lexical parent"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "actual", "child"), filepath.Join(root, "link")); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	// Deliberately do not filepath.Join away the symlink/.. components.
	dir := filepath.Join(root, "link") + string(filepath.Separator) + ".."
	var f fontfind.ScalableFont
	f.SetFS(fontfind.LocalDirFS(dir), "Font.ttf")
	p, ok := f.LocalPath()
	if !ok || p != dir+string(filepath.Separator)+"Font.ttf" {
		t.Fatalf("symlink spelling was lost: %q", p)
	}
	for _, read := range []func() ([]byte, error){f.ReadFontData, func() ([]byte, error) { return os.ReadFile(p) }} {
		if data, err := read(); err != nil || string(data) != "target" {
			t.Fatalf("symlink traversal returned %q, %v", data, err)
		}
	}
	got, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat(filepath.Join(root, "actual", "Font.ttf"))
	if err != nil || !os.SameFile(got, want) {
		t.Fatalf("local path identifies a different resource: %v", err)
	}
}

func TestEmbeddedProvenance(t *testing.T) {
	for _, lookup := range []func() (fontfind.ScalableFont, error){
		func() (fontfind.ScalableFont, error) { return fontfind.FallbackFont(), nil },
		fallbackfont.Default,
		func() (fontfind.ScalableFont, error) {
			return fallbackfont.Find()(fontfind.Descriptor{Pattern: "Go-Regular"})
		},
	} {
		f, err := lookup()
		if err != nil {
			t.Fatal(err)
		}
		p := f.Provenance()
		if p.Provider != fontfind.ProviderFallback || p.Source != fontfind.SourceEmbedded || p.Origin != f.Path() {
			t.Fatalf("embedded provenance = %+v", p)
		}
		if path, ok := f.LocalPath(); ok || path != "" {
			t.Fatalf("embedded resource has OS path %q", path)
		}
		if data, err := f.ReadFontData(); err != nil || len(data) == 0 {
			t.Fatalf("embedded resource unreadable: %v", err)
		}
	}
}
