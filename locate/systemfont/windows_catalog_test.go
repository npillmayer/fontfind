package systemfont

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/fontregistry"
	"github.com/npillmayer/fontfind/locate"
)

func winPtr[T any](v T) *T { return &v }

func windowsFixtureFace(file, family string, weight float64, slant fontfind.Slant) windowsFace {
	return windowsFace{
		Name: "Misleading Bold (TrueType)", RegistryValue: file, File: file, Scope: "System",
		FamilyNames: []windowsFamilyName{{"en-US", family}}, Weight: weight, Slant: slant,
		Status: "supported", Format: "sfnt", FaceIndex: winPtr(0), FaceCount: winPtr(1), Variable: winPtr(false),
	}
}

func windowsFixture(t *testing.T, faces ...windowsFace) *catalogIO {
	t.Helper()
	if faces == nil {
		faces = []windowsFace{}
	}
	data, err := json.Marshal(windowsCatalog{Version: 1, Complete: winPtr(true), Fonts: faces})
	if err != nil {
		t.Fatal(err)
	}
	h := newCatalogIO(fontfind.ProviderWindows, data)
	for _, face := range faces {
		dir, name, ok := splitWindowsPath(face.File)
		if !ok {
			continue
		}
		dir = filepath.Clean(dir)
		if h.dirs[dir] == nil {
			h.dirs[dir] = track(fstest.MapFS{})
		}
		h.dirs[dir].fsys.(fstest.MapFS)[name] = &fstest.MapFile{Data: []byte(face.File)}
	}
	return h
}

func TestWindowsCatalogVariantsAliasesAndCache(t *testing.T) {
	const family = "Fixture [Sans]+(A)."
	var faces []windowsFace
	for _, slant := range []fontfind.Slant{fontfind.SlantUpright, fontfind.SlantItalic, fontfind.SlantOblique} {
		for _, weight := range []float64{400, 600, 700} {
			file := `C:\Fonts with spaces\` + string(slant) + fontfind.WeightLabel(weight) + ".ttf"
			face := windowsFixtureFace(file, family, weight, slant)
			face.FamilyNames = append(face.FamilyNames, windowsFamilyName{"de-DE", "Prüfschrift"}, windowsFamilyName{"fr-FR", family})
			faces = append(faces, face)
		}
	}
	// Unrelated unsupported files do not poison a requested family.
	other := windowsFixtureFace(`C:\Other\Collection.ttc`, "Other", 400, fontfind.SlantUpright)
	for _, openOnly := range []bool{false, true} {
		h := windowsFixture(t, append(faces, other)...)
		h.openOnly = openOnly
		lookup := FindStrict("app", h)
		calls := 0
		pipeline := locate.NewStrictResolverPipeline(fontregistry.New(), func(ctx context.Context, r fontfind.Request) (fontfind.ScalableFont, error) {
			calls++
			return lookup(ctx, r)
		})
		for range 2 {
			for _, alias := range []string{family, "  PRÜFSCHRIFT "} {
				for _, face := range faces {
					r := fontfind.Request{Family: alias, Weight: face.Weight, Slant: face.Slant}
					f, err := pipeline.Resolve(nil, r).Font()
					if err != nil || !f.Match().IsExact(r) || f.Match().Evidence != fontfind.EvidenceWindows {
						t.Fatalf("match: %+v, %v", f.Match(), err)
					}
					_, name, _ := splitWindowsPath(face.File)
					want := fontfind.Provenance{Provider: fontfind.ProviderWindows, Source: fontfind.SourceFilesystem, Origin: face.File, Scope: fontfind.ScopeSystem}
					if f.Path() != name || f.Provenance() != want {
						t.Fatalf("resource: %s, %+v", f.Path(), f.Provenance())
					}
					if p, ok := f.LocalPath(); ok || p != "" {
						t.Fatalf("inferred virtual local path: %q", p)
					}
					if b, err := f.ReadFontData(); err != nil || string(b) != face.File {
						t.Fatalf("bytes: %q, %v", b, err)
					}
					if face.Weight == 600 && fontfind.WeightLabel(f.Match().Actual.Weight) != "semibold" {
						t.Fatal("label overrode numeric weight")
					}
				}
			}
		}
		if calls != len(faces)*2 {
			t.Fatalf("strict cache missed: %d calls", calls)
		}
		if h.config.count("windows/fonts.json") != 1 {
			t.Fatal("catalog not cached")
		}
		for _, face := range faces {
			dir, name, _ := splitWindowsPath(face.File)
			if n := h.dirs[filepath.Clean(dir)].count(name); n != 4 {
				t.Fatalf("unexpected metadata reads: %d", n)
			}
		}
		dir, name, _ := splitWindowsPath(other.File)
		if h.dirs[filepath.Clean(dir)].count(name) != 0 {
			t.Fatal("opened unrelated family")
		}
		for _, r := range []fontfind.Request{{Family: family, Weight: 500, Slant: fontfind.SlantUpright}, {Family: "Fixture .*", Weight: 400, Slant: fontfind.SlantUpright}, {Family: "Missing", Weight: 400, Slant: fontfind.SlantItalic}} {
			f, err := lookup(nil, r)
			if !errors.Is(err, fontfind.ErrNotFound) || f.Match().IsExact(r) {
				t.Fatalf("missing match: %+v, %v", f.Match(), err)
			}
		}
	}
}

func TestWindowsUnsupportedCandidateBlocksStrict(t *testing.T) {
	good := windowsFixtureFace(`C:\Fonts\Regular.ttf`, "Requested", 400, fontfind.SlantUpright)
	r := fontfind.Request{Family: "Requested", Weight: 400, Slant: fontfind.SlantUpright}
	for _, tc := range []struct {
		name   string
		mutate func(*windowsFace)
		cause  error
	}{
		{"collection extension", func(f *windowsFace) { f.File = `C:\Fonts\Other.OTC` }, fontfind.ErrUnsupported},
		{"hidden collection", func(f *windowsFace) { f.Format = "collection" }, fontfind.ErrUnsupported},
		{"multiple faces", func(f *windowsFace) { f.FaceCount = winPtr(2) }, fontfind.ErrUnsupported},
		{"nonzero index", func(f *windowsFace) { f.FaceIndex = winPtr(1) }, fontfind.ErrUnsupported},
		{"variable", func(f *windowsFace) { f.Variable = winPtr(true) }, fontfind.ErrUnsupported},
		{"container", func(f *windowsFace) { f.Format = "woff" }, fontfind.ErrUnsupported},
		{"explicit unsupported", func(f *windowsFace) { f.Status = "unsupported" }, fontfind.ErrUnsupported},
		{"missing index", func(f *windowsFace) { f.FaceIndex = nil }, fontfind.ErrUnverified},
		{"missing count", func(f *windowsFace) { f.FaceCount = nil }, fontfind.ErrUnverified},
		{"missing variable", func(f *windowsFace) { f.Variable = nil }, fontfind.ErrUnverified},
		{"missing format", func(f *windowsFace) { f.Format = "" }, fontfind.ErrUnverified},
		{"missing status", func(f *windowsFace) { f.Status = "" }, fontfind.ErrUnverified},
		{"missing weight", func(f *windowsFace) { f.Weight = 0 }, fontfind.ErrUnverified},
		{"unknown slant", func(f *windowsFace) { f.Slant = "sloped" }, fontfind.ErrUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := good
			bad.File = `C:\Fonts\Bad.ttf`
			tc.mutate(&bad)
			for _, records := range [][]windowsFace{{good, bad}, {bad, good}, {bad}} {
				h := windowsFixture(t, records...)
				f, err := FindStrict("app", h)(nil, r)
				if !errors.Is(err, tc.cause) || f.Path() != "" || f.Match().IsExact(r) {
					t.Fatalf("strict accepted candidate: %+v, %v", f.Match(), err)
				}
				if tc.cause == fontfind.ErrUnsupported {
					f, err = FindLocalFont("app", h, r.Family, 0, 0)
					if len(records) == 1 {
						if !errors.Is(err, tc.cause) || f.Path() != "" {
							t.Fatalf("unsupported-only best effort: %s %v", f.Path(), err)
						}
					} else if err != nil || f.Path() != "Regular.ttf" {
						t.Fatalf("best effort lost usable font: %s %v", f.Path(), err)
					}
				}
			}
		})
	}
}

func TestWindowsDuplicateScopeAndAmbiguity(t *testing.T) {
	face := windowsFixtureFace(`\\server\share\fonts\Face.ttf`, "Requested", 400, fontfind.SlantUpright)
	r := fontfind.Request{Family: "Requested", Weight: 400, Slant: fontfind.SlantUpright}
	for _, kind := range []string{"same file", "different file", "conflict"} {
		other := face
		other.Scope = "User"
		other.Name = "Different registry label"
		if kind == "different file" {
			other.File = `C:\User\Face.ttf`
		}
		if kind == "conflict" {
			other.Weight = 700
		}
		var diagnostic string
		for _, records := range [][]windowsFace{{face, other}, {other, face}} {
			f, err := FindStrict("app", windowsFixture(t, records...))(nil, r)
			if kind == "same file" {
				if err != nil || !f.Match().IsExact(r) || f.Provenance().Scope != fontfind.ScopeSystem|fontfind.ScopeUser {
					t.Fatalf("lost registrations: %+v, %v", f.Provenance(), err)
				}
			} else {
				if !errors.Is(err, fontfind.ErrAmbiguous) || f.Match().Quality != fontfind.MatchAmbiguous {
					t.Fatalf("ambiguity: %+v, %v", f.Match(), err)
				}
				if diagnostic != "" && diagnostic != err.Error() {
					t.Fatal("order changed diagnostic")
				}
				diagnostic = err.Error()
			}
		}
	}
}

func TestWindowsSchemaAndPrecedence(t *testing.T) {
	r := fontfind.Request{Family: "Requested", Weight: 400, Slant: fontfind.SlantUpright}
	face := windowsFixtureFace(`C:\Fonts\Face.ttf`, r.Family, r.Weight, r.Slant)
	for _, missing := range []fontfind.Request{{Family: r.Family, Weight: 700, Slant: r.Slant}, {Family: r.Family, Weight: 400, Slant: fontfind.SlantItalic}, {Family: r.Family, Weight: 400, Slant: fontfind.SlantOblique}} {
		f, err := FindStrict("app", windowsFixture(t, face))(nil, missing)
		if !errors.Is(err, fontfind.ErrNotFound) || f.Match().IsExact(missing) {
			t.Fatalf("missing variant substituted: %+v, %v", f.Match(), err)
		}
	}
	for _, cause := range []error{fs.ErrPermission, context.Canceled} {
		h := windowsFixture(t, face)
		h.config.errs["windows/fonts.json"] = cause
		f, err := FindStrict("app", h)(nil, r)
		if !errors.Is(err, cause) || f.Match().IsExact(r) {
			t.Fatalf("catalog read failure lost: %v", err)
		}
	}
	for _, tc := range []struct {
		name, data string
		cause      error
	}{
		{"empty", `{"Version":1,"Complete":true,"Fonts":[]}`, fontfind.ErrNotFound},
		{"legacy", `[{"Name":"Requested","File":"face.ttf","Scope":"System"}]`, fontfind.ErrInvalidCatalog},
		{"unknown version", `{"Version":2,"Complete":true,"Fonts":[]}`, fontfind.ErrInvalidCatalog},
		{"missing array", `{"Version":1,"Complete":true}`, fontfind.ErrInvalidCatalog},
		{"incomplete", `{"Version":1,"Complete":false,"Fonts":[]}`, fontfind.ErrUnverified},
		{"missing completeness", `{"Version":1,"Fonts":[]}`, fontfind.ErrUnverified},
		{"broken", `{`, fontfind.ErrInvalidCatalog},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := FindStrict("app", newCatalogIO(fontfind.ProviderWindows, []byte(tc.data)))(nil, r)
			if !errors.Is(err, tc.cause) || f.Match().IsExact(r) {
				t.Fatalf("schema: %+v, %v", f.Match(), err)
			}
			var detail *fontfind.LookupError
			if !errors.As(err, &detail) || detail.Provider != fontfind.ProviderWindows {
				t.Fatalf("lost provider: %v", err)
			}
		})
	}
	for _, prefix := range []string{"", "\xef\xbb\xbf"} {
		h := windowsFixture(t, face)
		data := h.config.fsys.(fstest.MapFS)["windows/fonts.json"]
		data.Data = append([]byte(prefix), data.Data...)
		if f, err := FindStrict("app", h)(nil, r); err != nil || !f.Match().IsExact(r) {
			t.Fatalf("BOM: %v", err)
		}
	}
	for _, prior := range []string{"fontconfig/fontlist.txt", "macos/fonts.json"} {
		for _, unreadable := range []bool{false, true} {
			h := windowsFixture(t, face)
			h.config.fsys.(fstest.MapFS)[prior] = &fstest.MapFile{Data: []byte("malformed")}
			cause := fontfind.ErrInvalidCatalog
			if unreadable {
				h.config.errs[prior] = fs.ErrPermission
				cause = fs.ErrPermission
			}
			_, err := FindStrict("app", h)(nil, r)
			if !errors.Is(err, cause) || h.config.count("windows/fonts.json") != 0 {
				t.Fatalf("precedence bypassed: %v", err)
			}
		}
		h := windowsFixture(t, face)
		empty := []byte(fontconfigHeader + "\n")
		if prior == "macos/fonts.json" {
			empty = []byte(`{"SPFontsDataType":[]}`)
		}
		h.config.fsys.(fstest.MapFS)[prior] = &fstest.MapFile{Data: empty}
		if _, err := FindStrict("app", h)(nil, r); !errors.Is(err, fontfind.ErrNotFound) || h.config.count("windows/fonts.json") != 0 {
			t.Fatalf("empty predecessor bypassed: %v", err)
		}
	}
	for _, mutate := range []func(*windowsFace){func(f *windowsFace) { f.FamilyNames = nil }, func(f *windowsFace) { f.FamilyNames[0].Name = " " }, func(f *windowsFace) { f.Scope = "Unknown" }, func(f *windowsFace) { f.File = "Face.ttf" }} {
		bad := windowsFixtureFace(face.File, r.Family, r.Weight, r.Slant)
		mutate(&bad)
		f, err := FindStrict("app", windowsFixture(t, bad, face))(nil, r)
		if err == nil || f.Match().IsExact(r) {
			t.Fatal("invalid/incomplete record was discarded")
		}
	}
}

func TestWindowsIncompleteOrUnreadableCannotRepairSelection(t *testing.T) {
	good := windowsFixtureFace(`C:\Fonts\Good.ttf`, "Requested", 400, fontfind.SlantUpright)
	bad := windowsFixtureFace(`C:\Fonts\Bad.ttf`, "Requested", 400, fontfind.SlantUpright)
	bad.Status, bad.Reason = "unreadable", "source access denied at export"
	r := fontfind.Request{Family: "Requested", Weight: 400, Slant: fontfind.SlantUpright}
	f, err := FindStrict("app", windowsFixture(t, good, bad))(nil, r)
	if err == nil || !strings.Contains(err.Error(), bad.Reason) || f.Match().IsExact(r) {
		t.Fatalf("unreadable candidate discarded: %v", err)
	}
	var pathErr *fs.PathError
	if !errors.As(err, &pathErr) || pathErr.Path != bad.File {
		t.Fatalf("exported read failure lost its path: %v", err)
	}
	data, err := json.Marshal(windowsCatalog{Version: 1, Complete: winPtr(false), Fonts: []windowsFace{good}})
	if err != nil {
		t.Fatal(err)
	}
	f, err = FindStrict("app", newCatalogIO(fontfind.ProviderWindows, data))(nil, r)
	if !errors.Is(err, fontfind.ErrUnverified) || f.Match().IsExact(r) {
		t.Fatalf("incomplete export certified exact selection: %v", err)
	}
}

type windowsSourceIO struct {
	*catalogIO
	dir       string
	source    fs.FS
	afterBind func()
}

func (h *windowsSourceIO) DirFS(dir string) fs.FS {
	if dir == h.dir {
		if h.afterBind != nil {
			h.afterBind()
		}
		return h.source
	}
	return h.catalogIO.DirFS(dir)
}

func TestWindowsRetainedIOProvenanceAndCancellation(t *testing.T) {
	face := windowsFixtureFace(`C:\Fonts\Face.ttf`, "Requested", 400, fontfind.SlantUpright)
	r := fontfind.Request{Family: "Requested", Weight: 400, Slant: fontfind.SlantUpright}
	dir, name, _ := splitWindowsPath(face.File)
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, name), []byte("host bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"host", "virtual", "missing", "unreadable", "open-only"} {
		t.Run(kind, func(t *testing.T) {
			probe := track(fstest.MapFS{name: &fstest.MapFile{Data: []byte("virtual bytes")}})
			var source fs.FS = probe
			var cause error
			switch kind {
			case "host":
				source = fontfind.LocalDirFS(root)
			case "missing":
				probe.fsys = fstest.MapFS{}
				cause = fs.ErrNotExist
			case "unreadable":
				probe.errs[name] = fs.ErrPermission
				cause = fs.ErrPermission
			case "open-only":
				source = struct{ fs.FS }{probe}
			}
			h := &windowsSourceIO{catalogIO: windowsFixture(t, face), dir: dir, source: source}
			lookup := FindStrict("app", h)
			f, err := lookup(nil, r)
			if err != nil || !f.Match().IsExact(r) || probe.count(name) != 0 {
				t.Fatalf("catalog was not trusted: %v", err)
			}
			local, ok := f.LocalPath()
			if kind == "host" {
				if !ok || local != filepath.Join(root, name) || f.Provenance().Source != fontfind.SourceLocalFile {
					t.Fatalf("host provenance: %+v, %q", f.Provenance(), local)
				}
			} else if ok || local != "" || f.Provenance().Source != fontfind.SourceFilesystem {
				t.Fatal("virtual path inferred")
			}
			// Mutating the router does not change the retained resource.
			h.source = fstest.MapFS{}
			data, err := f.ReadFontData()
			want := "virtual bytes"
			if kind == "host" {
				want = "host bytes"
			}
			if !errors.Is(err, cause) || (cause == nil && string(data) != want) {
				t.Fatalf("bytes = %q, %v", data, err)
			}
			if cause != nil {
				var pe *fs.PathError
				if !errors.As(err, &pe) {
					t.Fatalf("lost file error: %v", err)
				}
			}
		})
	}
	for _, phase := range []string{"catalog", "binding"} {
		ctx, cancel := context.WithCancel(context.Background())
		h := &windowsSourceIO{catalogIO: windowsFixture(t, face), dir: dir, source: fstest.MapFS{}}
		if phase == "catalog" {
			h.config.afterRead = func(string) { cancel() }
		} else {
			h.afterBind = cancel
		}
		lookup := FindStrict("app", h)
		f, err := lookup(ctx, r)
		cancel()
		if !errors.Is(err, context.Canceled) || f.Match().IsExact(r) {
			t.Fatalf("cancellation lost: %v", err)
		}
		if f, err := lookup(nil, r); err != nil || !f.Match().IsExact(r) {
			t.Fatalf("locator poisoned: %v", err)
		}
	}
}

func TestWindowsAbsolutePathGrammar(t *testing.T) {
	for _, path := range []string{`C:\Fonts\A.ttf`, `c:/Fonts/é.ttf`, `\\server\share\A.ttf`, `//server/share/Fonts/A.ttf`} {
		dir, name, ok := splitWindowsPath(path)
		if !ok || dir+name != path || !fs.ValidPath(name) {
			t.Fatalf("valid path rejected: %q", path)
		}
	}
	for _, path := range []string{`A.ttf`, `C:A.ttf`, `\Fonts\A.ttf`, `C:\Fonts\..\A.ttf`, `\\server\A.ttf`, `\\?\C:\Fonts\A.ttf`, `C:\Fonts\A.ttf:stream`, "C:\\Fonts\\", "C:\\Fonts\\\x00.ttf"} {
		if _, _, ok := splitWindowsPath(path); ok {
			t.Fatalf("invalid path accepted: %q", path)
		}
	}
}

func TestWindowsSavedFixture(t *testing.T) {
	data, err := os.ReadFile("testdata/windows/fonts.json")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := parseWindowsCatalog(data)
	if err != nil || len(entries) != 3 {
		t.Fatalf("saved schema fixture: %d, %v", len(entries), err)
	}
	if !strings.Contains(entries[0].attributes.Family, "Go") {
		t.Fatal("fixture family changed")
	}
}
