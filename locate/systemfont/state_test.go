package systemfont

import (
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
)

type fixtureIO struct {
	fsys         fs.FS
	catalogReads atomic.Int64
}

func (f *fixtureIO) UserConfigDir() (string, error) { return "/config", nil }
func (f *fixtureIO) DirFS(dir string) fs.FS {
	if filepath.Clean(dir) == filepath.Clean("/config/app") {
		f.catalogReads.Add(1)
	}
	return f.fsys
}
func (f *fixtureIO) ReadAll(r io.Reader) ([]byte, error) { return io.ReadAll(r) }
func fixture(name string) *fixtureIO {
	return &fixtureIO{fsys: fstest.MapFS{
		"fontconfig/fontlist.txt": &fstest.MapFile{Data: []byte(fmt.Sprintf("/fonts/%s.ttf: Probe:style=Regular\n", name))},
		name + ".ttf":             &fstest.MapFile{Data: []byte(name)},
	}}
}

func TestLocatorStateIsolation(t *testing.T) {
	for _, direct := range []bool{false, true} {
		t.Run(fmt.Sprint(direct), func(t *testing.T) {
			var wg sync.WaitGroup
			for i := range 8 {
				wg.Go(func() {
					name := fmt.Sprintf("client%d", i)
					host := fixture(name)
					lookup := Find("app", host)
					for range 4 {
						d := fontfind.Descriptor{Pattern: "Probe"}
						f, err := lookup(d)
						if direct {
							f, err = FindLocalFont("app", host, d.Pattern, d.Style, d.Weight)
						}
						if err != nil || f.Path() != name+".ttf" {
							t.Errorf("client %s got %q, %v", name, f.Path(), err)
						}
						if data, err := f.ReadFontData(); err != nil || string(data) != name {
							t.Errorf("client %s read %q, %v", name, data, err)
						}
					}
					if !direct && host.catalogReads.Load() != 1 {
						t.Errorf("catalog directory loaded %d times", host.catalogReads.Load())
					}
				})
			}
			wg.Wait()
		})
	}
}

func TestSharedLocatorConcurrentInitialization(t *testing.T) {
	host := fixture("shared")
	lookup := Find("app", host)
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			f, err := lookup(fontfind.Descriptor{Pattern: "Probe"})
			if err != nil || f.Path() != "shared.ttf" {
				t.Errorf("shared lookup: %q, %v", f.Path(), err)
			}
			if data, err := f.ReadFontData(); err != nil || string(data) != "shared" {
				t.Errorf("shared lookup read %q, %v", data, err)
			}
		})
	}
	wg.Wait()
	if host.catalogReads.Load() != 1 {
		t.Fatalf("loaded catalog directory %d times", host.catalogReads.Load())
	}
}
