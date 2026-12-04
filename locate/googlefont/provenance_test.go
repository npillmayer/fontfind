package googlefont

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/fontregistry"
	"github.com/npillmayer/fontfind/locate"
	"github.com/npillmayer/schuko/schukonf/testconfig"
)

const provenanceFontURL = "https://fonts.example.test/selected-regular.ttf"

// All network traffic is fake. Local caches use the production systemIO DirFS;
// virtual caches replace every cache filesystem operation with an in-memory FS.
type cacheProvenanceIO struct {
	*fakeIO
	virtual fstest.MapFS
	opaque  bool
	creates int
	stats   int
	dirs    int
	fsCalls int
}

func (f *cacheProvenanceIO) key(path string) string {
	abs, err := filepath.Abs(path)
	if err != nil {
		panic(err)
	}
	rel, err := filepath.Rel(f.cacheDir, abs)
	if err != nil {
		panic(err)
	}
	return filepath.ToSlash(rel)
}

func (f *cacheProvenanceIO) DirFS(path string) fs.FS {
	f.fsCalls++
	if f.virtual != nil {
		sub, err := fs.Sub(f.virtual, f.key(path))
		if err != nil {
			panic(err)
		}
		return sub
	}
	if f.opaque {
		return f.fakeIO.DirFS(path) // Bare os.DirFS deliberately does not advertise its root.
	}
	return (systemIO{}).DirFS(path)
}

func (f *cacheProvenanceIO) Stat(path string) (os.FileInfo, error) {
	f.stats++
	if f.virtual != nil {
		return fs.Stat(f.virtual, f.key(path))
	}
	return f.fakeIO.Stat(path)
}

func (f *cacheProvenanceIO) MkdirAll(path string, mode fs.FileMode) error {
	f.dirs++
	if f.virtual != nil {
		f.virtual[f.key(path)] = &fstest.MapFile{Mode: fs.ModeDir | mode}
		return nil
	}
	return f.fakeIO.MkdirAll(path, mode)
}

func (f *cacheProvenanceIO) Create(path string) (io.WriteCloser, error) {
	f.creates++
	if f.virtual != nil {
		return &cacheWriter{commit: func(data []byte) {
			f.virtual[f.key(path)] = &fstest.MapFile{Data: bytes.Clone(data)}
		}}, nil
	}
	return f.fakeIO.Create(path)
}

type cacheWriter struct {
	bytes.Buffer
	commit func([]byte)
}

func (w *cacheWriter) Close() error { w.commit(w.Bytes()); return nil }

func (f *cacheProvenanceIO) counts() [5]int {
	return [5]int{len(f.requestedURL), f.creates, f.stats, f.dirs, f.fsCalls}
}

func TestGoogleCacheProvenance(t *testing.T) {
	for _, storage := range []string{"local", "virtual", "opaque"} {
		for _, layout := range []string{"default", "configured", "relative configured"} {
			t.Run(storage+"/"+layout, func(t *testing.T) {
				host := &cacheProvenanceIO{fakeIO: newFakeIO(t), opaque: storage == "opaque"}
				host.webfontsJSON = []byte(`{"items":[{"family":"Selected Family","variants":["regular"],"files":{"regular":"` + provenanceFontURL + `"}}]}`)
				if storage == "virtual" {
					host.virtual = fstest.MapFS{}
				}
				conf := testconfig.Conf{"app-key": "fixture-app"}
				const name = "Selected Family-regular.ttf"
				cacheDir := filepath.Join(host.cacheDir, "fixture-app", "fonts", "S")
				if layout != "default" {
					configured := filepath.Join(host.cacheDir, "configured cache")
					cacheDir = filepath.Join(configured, "S")
					if layout == "relative configured" {
						t.Chdir(host.cacheDir)
						configured = "configured cache"
						// Use Getwd's canonical spelling for comparison with LocalDirFS.
						cwd, err := os.Getwd()
						if err != nil {
							t.Fatal(err)
						}
						cacheDir = filepath.Join(cwd, configured, "S")
					}
					conf["fonts-cache-dir"] = configured
				}
				localPath := filepath.Join(cacheDir, name)
				if storage == "virtual" {
					// A tempting same-named host file must not affect virtual cache
					// misses, selected bytes, provenance or cache writes.
					if err := os.MkdirAll(cacheDir, 0750); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(localPath, []byte("host collision"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				lookup := Find(conf, host)
				desc := fontfind.Descriptor{Pattern: "Selected"} // Approximate family request.
				check := func(f fontfind.ScalableFont) {
					t.Helper()
					before := host.counts()
					want := fontfind.Provenance{
						Provider: fontfind.ProviderGoogleFonts, Source: fontfind.SourceDownloadCache, Origin: provenanceFontURL,
					}
					for range 3 {
						if f.Path() != name || f.Provenance() != want {
							t.Fatalf("cached provenance = %+v, Path = %q", f.Provenance(), f.Path())
						}
						p, ok := f.LocalPath()
						if ok != (storage == "local") || (ok && p != localPath) || (!ok && p != "") {
							t.Fatalf("local path = %q, %v; storage=%s, want %q", p, ok, storage, localPath)
						}
					}
					if host.counts() != before {
						t.Fatal("provenance access performed I/O")
					}
					if data, err := f.ReadFontData(); err != nil || !bytes.Equal(data, host.fontBytes) {
						t.Fatalf("cached bytes = %q, %v", data, err)
					}
					if storage == "local" {
						if data, err := os.ReadFile(localPath); err != nil || !bytes.Equal(data, host.fontBytes) {
							t.Fatalf("local cache path reads %q, %v", data, err)
						}
					}
				}
				// Fresh download, same-locator file hit, and a new locator's file hit.
				for pass := range 3 {
					if pass == 2 {
						lookup = Find(conf, host)
					}
					f, err := lookup(desc)
					if err != nil {
						t.Fatal(err)
					}
					check(f)
				}
				if host.creates != 1 || len(host.requestedURL) != 3 {
					t.Fatalf("want one download and two directories: creates=%d, HTTP=%v", host.creates, host.requestedURL)
				}
				reg := fontregistry.New()
				calls := 0
				pipeline := locate.NewResolverPipeline(reg, func(_ context.Context, d fontfind.Descriptor) (fontfind.ScalableFont, error) {
					calls++
					return lookup(d)
				})
				for range 2 {
					f, err := pipeline.Resolve(context.Background(), desc).Font()
					if err != nil {
						t.Fatal(err)
					}
					check(f)
				}
				if calls != 1 || host.creates != 1 || len(host.requestedURL) != 3 {
					t.Fatal("registry cache hit repeated discovery or download")
				}
				if storage == "virtual" {
					if data, err := os.ReadFile(localPath); err != nil || string(data) != "host collision" {
						t.Fatalf("virtual cache modified host file: %q, %v", data, err)
					}
				}
			})
		}
	}
}

func TestGoogleSystemIOProvenance(t *testing.T) {
	fixture := newFakeIO(t)
	fixture.webfontsJSON = []byte(`{"items":[{"family":"Selected Family","variants":["regular"],"files":{"regular":"` + provenanceFontURL + `"}}]}`)
	old := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = old })
	http.DefaultTransport = directoryTransport(func(r *http.Request) (*http.Response, error) {
		return fixture.HTTPGet(r.URL.String())
	})
	conf := testconfig.Conf{"google-fonts-api-key": "fixture-key", "fonts-cache-dir": fixture.cacheDir}
	for _, lookup := range []locate.FontLocator{
		Find(conf, nil),
		func(d fontfind.Descriptor) (fontfind.ScalableFont, error) {
			return FindGoogleFont(conf, d.Pattern, d.Style, d.Weight)
		},
	} {
		f, err := lookup(fontfind.Descriptor{Pattern: "Selected"})
		if err != nil {
			t.Fatal(err)
		}
		p, ok := f.LocalPath()
		if !ok || p != filepath.Join(fixture.cacheDir, "S", "Selected Family-regular.ttf") {
			t.Fatalf("system IO cache path = %q, %v", p, ok)
		}
		if f.Provenance().Provider != fontfind.ProviderGoogleFonts || f.Provenance().Source != fontfind.SourceDownloadCache {
			t.Fatalf("system IO provenance = %+v", f.Provenance())
		}
		if data, err := os.ReadFile(p); err != nil || !bytes.Equal(data, fixture.fontBytes) {
			t.Fatalf("system IO cache bytes = %q, %v", data, err)
		}
	}
	downloads := 0
	for _, url := range fixture.requestedURL {
		if !strings.HasPrefix(url, defaultGoogleFontsAPI) {
			downloads++
		}
	}
	if downloads != 1 {
		t.Fatalf("existing cache file downloaded again: %d downloads", downloads)
	}
}
