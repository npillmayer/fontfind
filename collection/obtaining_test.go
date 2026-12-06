package collection

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/googlefont"
	"github.com/npillmayer/fontfind/locate/systemfont"
	"github.com/npillmayer/fontfind/matching"
	"golang.org/x/image/font/gofont/goregular"
)

func prepFixture(t *testing.T, name string) []byte {
	t.Helper()
	return read(t, filepath.Join("..", "testdata", "preparation", name))
}
func intPointer(i int) *int { return &i }

func TestCollectionExplicitPreparationAndUnsupportedFaces(t *testing.T) {
	r, o, h := fixture(t)
	r.Default = Source{Path: "assets/collection.dat", Face: intPointer(1)}
	r.Fallbacks = nil
	r.Rules = nil
	h.dirs["inputs/assets"].(fstest.MapFS)["collection.dat"] = &fstest.MapFile{Data: prepFixture(t, "collection.ttc")}
	got, err := Collect(nil, r, o, h)
	if err == nil || got.Publication != NotPublished {
		t.Fatal("implicit preparation", got, err)
	}
	o.Prepare = true
	got, err = Collect(nil, r, o, h)
	if err != nil || got.Entries[0].Preparation == nil || got.Entries[0].Preparation.Face != 1 || *got.Entries[0].Preparation.Actual.Family != "Fixture Second" || got.Entries[0].Match != nil {
		t.Fatal(got, err)
	}
	if got.Entries[0].Source.Source != fontfind.SourceFilesystem || got.Entries[0].Resource.Source != fontfind.SourcePrepared || got.Entries[0].Source.LocalPath != "" {
		t.Fatal("preparation provenance", got.Entries[0])
	}
	checkMapping(t, got)
	for _, face := range []*int{nil, intPointer(999), intPointer(2)} {
		r.Default.Face = face
		failed, err := Collect(nil, r, o, h)
		if err == nil || failed.Publication != NotPublished {
			t.Fatal("missing face/backend accepted", failed, err)
		}
	}
	r.Default.Face = intPointer(3)
	cff, err := Collect(nil, r, o, h)
	if err != nil || filepath.Ext(cff.Entries[0].Path) != ".otf" {
		t.Fatal(cff, err)
	}
	checkMapping(t, cff)
}

func TestCollectionPreparationAwareCatalogAndControlledBackend(t *testing.T) {
	r, o, h := fixture(t)
	r.Fallbacks = nil
	r.Rules = nil
	r.Default = Source{Find: &matching.Request{Families: []matching.FamilyPreference{{Name: "Fixture Variable"}}, Weights: []matching.WeightPreference{{Label: "bold"}}}, Axes: map[string]float64{"wdth": 125}}
	h.dirs["catalogs"].(fstest.MapFS)["fonts.txt"].Data = []byte("fontfind-fontconfig-v1\n/source/collection.dat\tFixture Variable\t80\t0\t2\ttrue\n")
	h.dirs["/source"].(fstest.MapFS)["collection.dat"] = &fstest.MapFile{Data: prepFixture(t, "collection.ttc")}
	o.Prepare = true
	if got, err := Collect(nil, r, o, h); err == nil || got.Publication != NotPublished {
		t.Fatal("backend not explicit", got, err)
	}
	calls, versions := 0, 0
	o.FontTools = &fontfind.FontToolsBackend{Python: "controlled-python", Runner: func(_ context.Context, program string, args ...string) ([]byte, error) {
		if program != "controlled-python" {
			t.Fatal(program)
		}
		if slices.Contains(args, "--version") {
			versions++
			return []byte("4.51.0"), nil
		}
		calls++
		if len(args) != 8 || args[3] != "wdth=125" || args[4] != "wght=700" {
			t.Fatal(args)
		}
		return nil, os.WriteFile(args[6], prepFixture(t, "instance-700-125.ttf"), 0600)
	}}
	var err error
	o.Cache, err = fontfind.NewCache(fontfind.CacheOptions{Directory: filepath.Join(t.TempDir(), "cache")})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		got, err := Collect(nil, r, o, h)
		if err != nil || got.Entries[0].Match.Confidence != matching.High || *got.Entries[0].Match.Actual.Weight != 700 || got.Entries[0].Preparation.Face != 2 || *got.Entries[0].Preparation.Actual.Weight != 700 || *got.Entries[0].CacheHit != (i == 1) {
			t.Fatal(got, err)
		}
		if !bytes.Equal(read(t, filepath.Join(o.OutputDir, got.Entries[0].Path)), prepFixture(t, "instance-700-125.ttf")) {
			t.Fatal("wrong instance")
		}
	}
	if calls != 1 || versions != 2 {
		t.Fatal("preparation caching", calls, versions)
	}
	// An explicit axis cannot silently override an incompatible descriptor.
	r.Default.Axes["wght"] = 400
	got, err := Collect(nil, r, o, h)
	if !errors.Is(err, ErrNoMatch) || got.Publication != NotPublished || calls != 1 {
		t.Fatal("incompatible axes accepted", got, err, calls)
	}
}

type transport func(*http.Request) (*http.Response, error)

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) { return t(r) }

const googleCatalog = `{"items":[{"family":"Example","category":"sans-serif","version":"v1","variants":["regular"],"files":{"regular":"https://fonts.gstatic.com/s/example/regular.ttf"}}]}`

func TestCollectionGoogleDownloadCacheAndProjectProvenance(t *testing.T) {
	r, o, h := fixture(t)
	r.Fallbacks = nil
	r.Rules = nil
	h.dirs["catalogs"].(fstest.MapFS)["google.json"] = &fstest.MapFile{Data: []byte(googleCatalog)}
	o.Catalogs = systemfont.MatchOptions{Catalogs: []systemfont.CatalogSource{{Provider: fontfind.ProviderGoogleFonts, Path: "catalogs/google.json"}}}
	calls := 0
	o.Download.Client = &http.Client{Transport: transport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != "https://fonts.gstatic.com/s/example/regular.ttf" {
			t.Fatal("unexpected network", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(goregular.TTF))}, nil
	})}
	if got, err := Collect(nil, r, o, h); err == nil || got.Publication != NotPublished || calls != 0 {
		t.Fatal("missing cache accepted", got, err)
	}
	var err error
	o.Cache, err = fontfind.NewCache(fontfind.CacheOptions{Directory: filepath.Join(t.TempDir(), "cache")})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := Collect(nil, r, o, h); !errors.Is(err, googlefont.ErrDownloadRequired) || got.Publication != NotPublished || calls != 0 {
		t.Fatal("implicit download", got, err)
	}
	o.Download.AllowDownload = true
	first, err := Collect(nil, r, o, h)
	if err != nil || calls != 1 {
		t.Fatal(first, err, calls)
	}
	e := first.Entries[0]
	if e.Source.Source != fontfind.SourceRemote || e.Source.LocalPath != "" || e.Resource.Source != fontfind.SourceDownloadCache || e.Resource.Provider != fontfind.ProviderGoogleFonts || e.Resource.LocalPath != e.CachePath || *e.CacheHit {
		t.Fatalf("Google provenance %+v", e)
	}
	cacheBytes := read(t, e.CachePath)
	o.Download.AllowDownload = false
	o.Download.Client.Transport = transport(func(*http.Request) (*http.Response, error) {
		t.Fatal("offline reuse used network")
		return nil, fs.ErrPermission
	})
	second, err := Collect(nil, r, o, h)
	if err != nil || second.Publication != Unchanged || !*second.Entries[0].CacheHit {
		t.Fatal(second, err)
	}
	// Pruning the project never deletes shared cache objects.
	r.Default = Source{Path: "assets/bold.dat"}
	o.Prune = true
	third, err := Collect(nil, r, o, h)
	if err != nil || len(third.Pruned) != 1 || !bytes.Equal(read(t, e.CachePath), cacheBytes) {
		t.Fatal(third, err)
	}
	checkMapping(t, third)
}

func TestCollectionUnsupportedCatalogSiblingStillBlocksSelection(t *testing.T) {
	r, o, h := fixture(t)
	h.dirs["catalogs"].(fstest.MapFS)["fonts.txt"].Data = append(h.dirs["catalogs"].(fstest.MapFS)["fonts.txt"].Data, []byte("/source/bad.ttc\tExample\t80\t0\t1\tFalse\n")...)
	got, err := Collect(nil, r, o, h)
	if !errors.Is(err, fontfind.ErrUnsupported) || got.Publication != NotPublished {
		t.Fatal("unsupported sibling bypassed", got, err)
	}
	if _, err := os.Stat(filepath.Join(o.OutputDir, "fonts.yaml")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
}
