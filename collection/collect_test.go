package collection

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/internal/fontcache"
	"github.com/npillmayer/fontfind/locate/systemfont"
	"github.com/npillmayer/fontfind/matching"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"gopkg.in/yaml.v3"
)

func fixture(t *testing.T) (Requirements, Options, *testIO) {
	t.Helper()
	h := &testIO{dirs: map[string]fs.FS{
		"inputs":        fstest.MapFS{"fonts.yaml": &fstest.MapFile{Data: []byte("default: {find: {name: [Example], weight: [regular], slant: [upright]}}\nfallbacks: [{path: assets/same.dat}]\nrules: [{family: serif, weight: 700, slant: normal, path: assets/bold.dat}]\n")}},
		"inputs/assets": fstest.MapFS{"same.dat": &fstest.MapFile{Data: goregular.TTF}, "bold.dat": &fstest.MapFile{Data: gobold.TTF}},
		"catalogs":      fstest.MapFS{"fonts.txt": &fstest.MapFile{Data: []byte("fontfind-fontconfig-v1\n/source/font.dat\tExample\t80\t0\t0\tFalse\n")}},
		"/source":       fstest.MapFS{"font.dat": &fstest.MapFile{Data: goregular.TTF}},
	}}
	r, err := LoadRequirements(nil, "inputs/fonts.yaml", h)
	if err != nil {
		t.Fatal(err)
	}
	o := Options{OutputDir: t.TempDir(), Catalogs: systemfont.MatchOptions{Catalogs: []systemfont.CatalogSource{{Provider: fontfind.ProviderFontconfig, Path: "catalogs/fonts.txt"}}}}
	return r, o, h
}
func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

// Freeze the consumer's schema independently of publication.go's encoder types.
// These fields are the contract of tyse/internal/typeset.readFontMapping.
type tyseMapping struct {
	Default   string     `yaml:"default"`
	Fallbacks []string   `yaml:"fallbacks"`
	Rules     []tyseRule `yaml:"rules"`
}
type tyseRule struct {
	Family string `yaml:"family"`
	Weight int    `yaml:"weight"`
	Slant  string `yaml:"slant"`
	Path   string `yaml:"path"`
}

func checkMapping(t *testing.T, result Result) tyseMapping {
	t.Helper()
	// This is TySE's existing path-only schema, decoded with its KnownFields
	// rule. No source choices or match/preparation metadata may enter the YAML.
	var m tyseMapping
	d := yaml.NewDecoder(bytes.NewReader(read(t, result.MappingPath)))
	d.KnownFields(true)
	if err := d.Decode(&m); err != nil {
		t.Fatal(err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		t.Fatal("mapping is not one YAML document", err)
	}
	paths := append([]string{m.Default}, m.Fallbacks...)
	for _, rule := range m.Rules {
		paths = append(paths, rule.Path)
	}
	for _, path := range paths {
		f := fontfind.ScalableFont{}
		f.SetFS(fontfind.LocalDirFS(filepath.Dir(result.MappingPath)), path)
		if _, err := fontfind.Obtain(nil, f); err != nil {
			t.Fatal("mapping references unusable bytes", err)
		}
	}
	return m
}

func TestCollectionPortableMappingDeduplicationAndUnchanged(t *testing.T) {
	r, o, h := fixture(t)
	write(t, filepath.Join(o.OutputDir, "document.html"), []byte("<html>prepared document</html>"))
	write(t, filepath.Join(o.OutputDir, "style.css"), []byte("body { font-family: serif; }"))
	first, err := Collect(nil, r, o, h)
	if err != nil {
		t.Fatal(err)
	}
	if first.Publication != Published || len(first.Created) != 2 || len(first.Reused) != 0 || len(first.Entries) != 3 || first.Entries[0].Path != first.Entries[1].Path {
		t.Fatalf("first %+v", first)
	}
	if first.Entries[0].Path != "fonts/fontfind-"+fontcache.Digest(goregular.TTF)+".ttf" || first.Entries[0].Match.Confidence != matching.High || first.Entries[1].Match != nil || first.Entries[0].Source.LocalPath != "" || first.Entries[0].Resource.LocalPath != "" {
		t.Fatalf("report %+v", first.Entries)
	}
	m := checkMapping(t, first)
	if !reflect.DeepEqual(m, tyseMapping{Default: first.Entries[0].Path, Fallbacks: []string{first.Entries[1].Path}, Rules: []tyseRule{{"serif", 700, "normal", first.Entries[2].Path}}}) {
		t.Fatalf("mapping %+v", m)
	}
	oldTime := time.Unix(1000000000, 0)
	paths := []string{first.MappingPath, filepath.Join(o.OutputDir, "fonts", ".fontfind-owned.json")}
	for _, p := range first.Created {
		paths = append(paths, filepath.Join(o.OutputDir, p))
	}
	for _, p := range paths {
		if err := os.Chtimes(p, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}
	}
	again, err := Collect(nil, r, o, h)
	if err != nil || again.Publication != Unchanged || len(again.Created) != 0 || len(again.Reused) != 2 {
		t.Fatal("repeat", again, err)
	}
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil || !info.ModTime().Equal(oldTime) {
			t.Fatal("unchanged file rewritten", p, err)
		}
	}
	if string(read(t, filepath.Join(o.OutputDir, "document.html"))) != "<html>prepared document</html>" || string(read(t, filepath.Join(o.OutputDir, "style.css"))) != "body { font-family: serif; }" {
		t.Fatal("document inputs changed")
	}
	// Copy only the project deliverables; discard all source/catalog access.
	relocated := t.TempDir()
	if err := os.Mkdir(filepath.Join(relocated, "fonts"), 0700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(relocated, "fonts.yaml"), read(t, first.MappingPath))
	for _, p := range first.Created {
		write(t, filepath.Join(relocated, p), read(t, filepath.Join(o.OutputDir, p)))
	}
	first.MappingPath = filepath.Join(relocated, "fonts.yaml")
	checkMapping(t, first)
}

func TestCollectionRetainsThenPrunesOnlyOwnedUnchangedFonts(t *testing.T) {
	r, o, h := fixture(t)
	first, err := Collect(nil, r, o, h)
	if err != nil {
		t.Fatal(err)
	}
	regular := first.Entries[0].Path
	r.Default = Source{Path: "assets/bold.dat"}
	r.Fallbacks = nil
	r.Rules = nil
	second, err := Collect(nil, r, o, h)
	if err != nil || second.Publication != Published || len(second.Pruned) != 0 {
		t.Fatal(second, err)
	}
	if !bytes.Equal(read(t, filepath.Join(o.OutputDir, regular)), goregular.TTF) {
		t.Fatal("old reader lost font")
	}
	write(t, filepath.Join(o.OutputDir, "fonts", "user.txt"), []byte("user file"))
	o.Prune = true
	third, err := Collect(nil, r, o, h)
	if err != nil || third.Publication != Unchanged || !reflect.DeepEqual(third.Pruned, []string{regular}) {
		t.Fatal(third, err)
	}
	if _, err := os.Stat(filepath.Join(o.OutputDir, regular)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("obsolete font retained", err)
	}
	if string(read(t, filepath.Join(o.OutputDir, "fonts", "user.txt"))) != "user file" {
		t.Fatal("unknown file pruned")
	}
	checkMapping(t, third)
}

func TestCollectionPrunesLargeOwnedFontAndChecksItsEntireContent(t *testing.T) {
	// Ordinary uncached Obtain accepts this static SFNT with trailing padding.
	// Use a sparse source so the fixture itself needs no large retained buffer.
	source := filepath.Join(t.TempDir(), "large.ttf")
	write(t, source, goregular.TTF)
	size := int64(fontcache.MaxFontBytes) + 1
	if err := os.Truncate(source, size); err != nil {
		t.Fatal(err)
	}
	req := Requirements{Default: Source{Path: source}}
	opts := Options{OutputDir: t.TempDir()}
	first, err := Collect(nil, req, opts, nil)
	if err != nil || first.Publication != Published || len(first.Created) != 1 {
		t.Fatal(first, err)
	}
	largePath := first.Entries[0].Path
	owned := filepath.Join(opts.OutputDir, largePath)
	info, err := os.Stat(owned)
	if err != nil || info.Size() != size {
		t.Fatal("large font was not collected intact", info, err)
	}
	setTail := func(value byte) {
		t.Helper()
		f, err := os.OpenFile(owned, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteAt([]byte{value}, size-1)
		if err = errors.Join(err, f.Close()); err != nil {
			t.Fatal(err)
		}
	}
	// A change beyond the old 64 MiB limit must prevent deletion, too.
	setTail(1)
	other := filepath.Join(t.TempDir(), "bold.ttf")
	write(t, other, gobold.TTF)
	req.Default.Path = other
	opts.Prune = true
	second, err := Collect(nil, req, opts, nil)
	if err != nil || second.Publication != Published || len(second.Pruned) != 0 {
		t.Fatal("changed large font was pruned", second, err)
	}
	if _, err := os.Stat(owned); err != nil {
		t.Fatal("changed owned file disappeared", err)
	}
	// Once its original contents are restored, an unchanged mapping can prune it.
	setTail(0)
	third, err := Collect(nil, req, opts, nil)
	if err != nil || third.Publication != Unchanged || !reflect.DeepEqual(third.Pruned, []string{largePath}) {
		t.Fatal("unchanged obsolete large font was not pruned", third, err)
	}
	if _, err := os.Stat(owned); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("pruned file still exists", err)
	}
	inv, _, err := readInventory(filepath.Join(opts.OutputDir, "fonts", ".fontfind-owned.json"))
	if err != nil || inv.Files[filepath.Base(largePath)] != "" {
		t.Fatal("pruned ownership record remains", inv, err)
	}
	if info, err := os.Stat(source); err != nil || info.Size() != size {
		t.Fatal("pruning modified the external source", info, err)
	}
	checkMapping(t, third)
}

func TestCollectionReuseDoesNotEstablishOwnership(t *testing.T) {
	r, o, h := fixture(t)
	if err := os.Mkdir(filepath.Join(o.OutputDir, "fonts"), 0700); err != nil {
		t.Fatal(err)
	}
	name := "fontfind-" + fontcache.Digest(goregular.TTF) + ".ttf"
	write(t, filepath.Join(o.OutputDir, "fonts", name), goregular.TTF)
	first, err := Collect(nil, r, o, h)
	if err != nil || len(first.Reused) != 1 {
		t.Fatal(first, err)
	}
	r.Default = Source{Path: "assets/bold.dat"}
	r.Fallbacks = nil
	r.Rules = nil
	o.Prune = true
	second, err := Collect(nil, r, o, h)
	if err != nil || len(second.Pruned) != 0 {
		t.Fatal(second, err)
	}
	if !bytes.Equal(read(t, filepath.Join(o.OutputDir, "fonts", name)), goregular.TTF) {
		t.Fatal("unmanaged file removed")
	}
	inv, _, err := readInventory(filepath.Join(o.OutputDir, "fonts", ".fontfind-owned.json"))
	if err != nil || inv.Files[name] != "" {
		t.Fatal("ownership claimed", inv, err)
	}
}

func TestCollectionPruneRetainsChangedAndProtectedFiles(t *testing.T) {
	for _, mode := range []string{"changed", "symlink", "protected"} {
		t.Run(mode, func(t *testing.T) {
			r, o, h := fixture(t)
			first, err := Collect(nil, r, o, h)
			if err != nil {
				t.Fatal(err)
			}
			obsolete := filepath.Join(o.OutputDir, first.Entries[0].Path)
			switch mode {
			case "changed":
				write(t, obsolete, []byte("user changed file"))
			case "symlink":
				if err := os.Remove(obsolete); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(o.OutputDir, first.Entries[2].Path), obsolete); err != nil {
					t.Fatal(err)
				}
			case "protected":
				r.Filename = obsolete
				h.dirs[filepath.Dir(obsolete)] = fontfind.LocalDirFS(filepath.Dir(obsolete))
			}
			r.Default = Source{Path: "assets/bold.dat"}
			r.Fallbacks = nil
			r.Rules = nil
			o.Prune = true
			got, err := Collect(nil, r, o, h)
			if err != nil || len(got.Pruned) != 0 {
				t.Fatal(got, err)
			}
			if _, err := os.Lstat(obsolete); err != nil {
				t.Fatal("unsafe prune", err)
			}
		})
	}
}

func TestCollectionDestinationValidationAndPriorMapping(t *testing.T) {
	for _, mode := range []string{"corrupt-font", "font-directory", "font-symlink", "fonts-symlink", "mapping-unrelated", "mapping-symlink", "inventory-invalid", "inventory-duplicate", "inventory-symlink", "input-alias"} {
		t.Run(mode, func(t *testing.T) {
			r, o, h := fixture(t)
			first, err := Collect(nil, r, o, h)
			if err != nil {
				t.Fatal(err)
			}
			mappingBefore := read(t, first.MappingPath)
			font := filepath.Join(o.OutputDir, first.Entries[0].Path)
			inv := filepath.Join(o.OutputDir, "fonts", ".fontfind-owned.json")
			switch mode {
			case "corrupt-font":
				write(t, font, []byte("broken"))
			case "font-directory":
				os.Remove(font)
				os.Mkdir(font, 0700)
			case "font-symlink":
				os.Remove(font)
				os.Symlink(filepath.Join(o.OutputDir, first.Entries[2].Path), font)
			case "fonts-symlink":
				target := filepath.Join(t.TempDir(), "fonts")
				os.Rename(filepath.Join(o.OutputDir, "fonts"), target)
				os.Symlink(target, filepath.Join(o.OutputDir, "fonts"))
			case "mapping-unrelated":
				mappingBefore = []byte("user mapping")
				write(t, first.MappingPath, mappingBefore)
			case "mapping-symlink":
				target := filepath.Join(t.TempDir(), "mapping")
				write(t, target, mappingBefore)
				os.Remove(first.MappingPath)
				os.Symlink(target, first.MappingPath)
			case "inventory-invalid":
				write(t, inv, []byte(`{"version":1,"files":{"../outside":"digest"}}`))
			case "inventory-duplicate":
				write(t, inv, []byte(`{"version":1,"version":1,"files":{}}`))
			case "inventory-symlink":
				target := filepath.Join(t.TempDir(), "inventory")
				os.Rename(inv, target)
				os.Symlink(target, inv)
			case "input-alias":
				r.Filename = filepath.Join(t.TempDir(), "requirements")
				os.Link(first.MappingPath, r.Filename)
				h.dirs[filepath.Dir(r.Filename)] = fontfind.LocalDirFS(filepath.Dir(r.Filename))
			}
			got, err := Collect(nil, r, o, h)
			if err == nil || got.Publication != NotPublished {
				t.Fatal("unsafe destination accepted", got, err)
			}
			if !bytes.Equal(read(t, first.MappingPath), mappingBefore) {
				t.Fatal("prior mapping changed")
			}
		})
	}
}

func TestCollectionResolutionFailuresDoNotPublishOrPrune(t *testing.T) {
	for _, mode := range []string{"missing", "unsupported", "unmatched", "invalid-programmatic", "relative-no-base", "prepare-not-enabled"} {
		t.Run(mode, func(t *testing.T) {
			r, o, h := fixture(t)
			old, err := Collect(nil, r, o, h)
			if err != nil {
				t.Fatal(err)
			}
			before := read(t, old.MappingPath)
			o.Prune = true
			switch mode {
			case "missing":
				r.Rules[0].Source.Path = "assets/missing.ttf"
			case "unsupported":
				h.dirs["inputs/assets"].(fstest.MapFS)["bold.dat"].Data = []byte("ttcf fake")
			case "unmatched":
				r.Rules[0].Source = Source{Find: &matching.Request{Families: []matching.FamilyPreference{{Name: "Missing"}}}}
			case "invalid-programmatic":
				r.Rules[0].Weight = -1
			case "relative-no-base":
				r.BaseDir = ""
			case "prepare-not-enabled":
				face := 0
				r.Rules[0].Source.Face = &face
			}
			got, err := Collect(nil, r, o, h)
			if err == nil || got.Publication != NotPublished || len(got.Pruned) != 0 {
				t.Fatal(got, err)
			}
			if mode == "unmatched" && !errors.Is(err, ErrNoMatch) {
				t.Fatal(err)
			}
			if !bytes.Equal(before, read(t, old.MappingPath)) {
				t.Fatal("old mapping changed")
			}
			checkMapping(t, old)
		})
	}
}

func TestCollectionChangedSourcesAndCatalogsAreNotPinned(t *testing.T) {
	r, o, h := fixture(t)
	first, err := Collect(nil, r, o, h)
	if err != nil {
		t.Fatal(err)
	}
	h.dirs["/source"].(fstest.MapFS)["font.dat"].Data = gobold.TTF
	second, err := Collect(nil, r, o, h)
	if err != nil || second.Entries[0].Path == first.Entries[0].Path || second.Publication != Published {
		t.Fatal(second, err)
	}
	h.dirs["catalogs"].(fstest.MapFS)["fonts.txt"].Data = []byte("fontfind-fontconfig-v1\n/source/font.dat\tAnother\t80\t0\t0\tFalse\n")
	third, err := Collect(nil, r, o, h)
	if !errors.Is(err, ErrNoMatch) || third.Publication != NotPublished {
		t.Fatal(third, err)
	}
}

func TestCollectionCFFExtensionAndConfidence(t *testing.T) {
	r, o, h := fixture(t)
	cff := fontfind.FallbackFont()
	data, err := cff.ReadFontData()
	if err != nil {
		t.Fatal(err)
	}
	h.dirs["/source"].(fstest.MapFS)["font.dat"].Data = data
	r.Fallbacks = nil
	r.Rules = nil
	r.Default.Find.Families[0].Name = "Exam"
	got, err := Collect(nil, r, o, h)
	if err != nil || !strings.HasSuffix(got.Entries[0].Path, ".otf") || got.Entries[0].Match.Confidence != matching.Moderate {
		t.Fatal(got, err)
	}
	checkMapping(t, got)
}
