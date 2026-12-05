package systemfont

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

func matchRequest(names ...string) matching.Request {
	r := matching.Request{Weights: []matching.WeightPreference{{Value: 400}, {Label: "semi"}}, Slants: []fontfind.Slant{fontfind.SlantUpright, fontfind.SlantItalic}}
	for _, name := range names {
		r.Families = append(r.Families, matching.FamilyPreference{Name: name})
	}
	return r
}

func matchingFixture(t *testing.T, provider fontfind.Provider, faces ...faceFixture) *catalogIO {
	t.Helper()
	if provider != fontfind.ProviderWindows {
		return catalogFixture(provider, faces...)
	}
	var windows []windowsFace
	for _, face := range faces {
		windows = append(windows, windowsFixtureFace("C:"+face.file, face.family, face.weight, face.slant))
	}
	return windowsFixture(t, windows...)
}

func TestMatchingCatalogProvidersAndRetainedIO(t *testing.T) {
	faces := []faceFixture{
		{"/fonts/semi.ttf", "Helvetica", 600, fontfind.SlantUpright},
		{"/fonts/neue.ttf", "Helvetica Neue", 400, fontfind.SlantUpright},
		{"/fonts/arial.ttf", "Arial", 400, fontfind.SlantUpright},
		{"/other/unreadable.ttc", "Other", 700, fontfind.SlantItalic},
	}
	for _, provider := range []fontfind.Provider{fontfind.ProviderFontconfig, fontfind.ProviderMacOS, fontfind.ProviderWindows} {
		for _, openOnly := range []bool{false, true} {
			t.Run(string(provider)+map[bool]string{true: "/OpenOnly", false: "/ReadFile"}[openOnly], func(t *testing.T) {
				h := matchingFixture(t, provider, append(faces, faces[0])...) // duplicate must not cause ambiguity
				h.openOnly = openOnly
				got, err := MatchCatalogs(nil, matchRequest("Helvetica", "Arial"), MatchOptions{AppKey: "app"}, h)
				if err != nil || got.Confidence != matching.Moderate || got.Actual.Family != "Helvetica" || got.Actual.Weight != 600 || got.Font.Path() != "semi.ttf" {
					t.Fatalf("selection: %+v, %v", got, err)
				}
				if got.Font.Match() != (fontfind.MatchInfo{}) || got.Font.Provenance().Provider != provider || got.Font.Provenance().Source != fontfind.SourceFilesystem {
					t.Fatalf("bad provenance/strict info: %+v, %+v", got.Font.Provenance(), got.Font.Match())
				}
				if path, known := got.Font.LocalPath(); known || path != "" {
					t.Fatalf("inferred local path: %q", path)
				}
				for _, face := range faces {
					want := 0
					if provider == fontfind.ProviderMacOS && face.family != "Other" {
						want = 1
					}
					file := face.file
					if provider == fontfind.ProviderWindows {
						file = "C:" + file
					}
					if n := h.reads(file); n != want {
						t.Fatalf("reads of %s: %d, want %d", file, n, want)
					}
				}
				data, err := got.Font.ReadFontData()
				if err != nil || len(data) == 0 {
					t.Fatalf("retained read: %q, %v", data, err)
				}
			})
		}
	}
}

func TestMatchingExplicitSourceOrder(t *testing.T) {
	h := newCatalogIO(fontfind.ProviderFontconfig, nil)
	a := faceFixture{"/one/z.ttf", "Example", 400, fontfind.SlantUpright}
	b := faceFixture{"/two/a.ttf", "Example", 400, fontfind.SlantUpright}
	h.add("/catalogs/first.txt", catalogBytes(fontfind.ProviderFontconfig, []faceFixture{a}))
	h.add("/catalogs/second.txt", catalogBytes(fontfind.ProviderFontconfig, []faceFixture{b}))
	options := MatchOptions{Catalogs: []CatalogSource{{fontfind.ProviderFontconfig, "/catalogs/first.txt"}, {fontfind.ProviderFontconfig, "/catalogs/second.txt"}}}
	for _, want := range []string{a.file, b.file} {
		got, err := MatchCatalogs(nil, matchRequest("Example"), options, h)
		if err != nil || got.Confidence != matching.High || got.Font.Provenance().Origin != want {
			t.Fatalf("source order: %+v, %v", got, err)
		}
		slices.Reverse(options.Catalogs)
	}
	a.family = "Arial"
	b.family = "Helvetica"
	h.add("/catalogs/first.txt", catalogBytes(fontfind.ProviderFontconfig, []faceFixture{a}))
	h.add("/catalogs/second.txt", catalogBytes(fontfind.ProviderFontconfig, []faceFixture{b}))
	got, err := MatchCatalogs(nil, matchRequest("Helvetica", "Arial"), options, h)
	if err != nil || got.Font.Provenance().Origin != b.file {
		t.Fatalf("source priority overrode preferences: %+v, %v", got, err)
	}
	if h.config.count("fontconfig/fontlist.txt") != 0 {
		t.Fatal("explicit catalogs accessed app config")
	}
	_, err = got.Font.ReadFontData()
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing resource was hidden: %v", err)
	}
}

func TestMatchingCatalogPrecedenceAndFailures(t *testing.T) {
	r := matchRequest("Example")
	options := MatchOptions{AppKey: "app"}
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty authoritative", []byte(fontconfigHeader + "\n"), nil},
		{"malformed authoritative", []byte("broken catalog"), fontfind.ErrInvalidCatalog},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCatalogIO(fontfind.ProviderFontconfig, tc.data)
			h.config.fsys.(fstest.MapFS)["macos/fonts.json"] = &fstest.MapFile{Data: []byte("must not be read")}
			got, err := MatchCatalogs(nil, r, options, h)
			if !errors.Is(err, tc.want) || got.Confidence != matching.None || h.config.count("macos/fonts.json") != 0 {
				t.Fatalf("precedence: %+v, %v", got, err)
			}
		})
	}
	h := newCatalogIO(fontfind.ProviderFontconfig, nil)
	h.config.fsys = fstest.MapFS{}
	got, err := MatchCatalogs(nil, r, options, h)
	if !errors.Is(err, fontfind.ErrNotFound) || got.Font.Path() != "" || len(h.dirs) != 0 {
		t.Fatalf("missing catalogs did not stay catalog-only: %+v, %v", got, err)
	}
	h.config.errs["fontconfig/fontlist.txt"] = fs.ErrPermission
	got, err = MatchCatalogs(nil, r, options, h)
	if !errors.Is(err, fs.ErrPermission) || got.Confidence != matching.None {
		t.Fatalf("IO error concealed: %+v, %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := h.config.count("fontconfig/fontlist.txt")
	_, err = MatchCatalogs(ctx, r, options, h)
	if !errors.Is(err, context.Canceled) || h.config.count("fontconfig/fontlist.txt") != before {
		t.Fatalf("canceled lookup performed IO: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	delete(h.config.errs, "fontconfig/fontlist.txt")
	h.config.fsys = fstest.MapFS{"fontconfig/fontlist.txt": &fstest.MapFile{Data: []byte(fontconfigHeader + "\n")}}
	h.config.afterRead = func(string) { cancel() }
	_, err = MatchCatalogs(ctx, r, options, h)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation during catalog read lost: %v", err)
	}
}

func TestMatchingWindowsAliasesAndConflicts(t *testing.T) {
	face := windowsFixtureFace(`C:\Fonts\face.ttf`, "Base Family", 400, fontfind.SlantUpright)
	face.FamilyNames = append(face.FamilyNames, windowsFamilyName{"de", "Prüfschrift"})
	user := face
	user.Scope = "User"
	for _, faces := range [][]windowsFace{{face, user}, {user, face}} {
		h := windowsFixture(t, faces...)
		got, err := MatchCatalogs(nil, matchRequest("prüfschrift"), MatchOptions{AppKey: "app"}, h)
		if err != nil || got.Actual.Family != "Base Family" || got.Confidence != matching.High || got.Font.Provenance().Scope != fontfind.ScopeSystem|fontfind.ScopeUser {
			t.Fatalf("alias/duplicate handling: %+v, %v", got, err)
		}
	}
	user.Weight = 600
	got, err := MatchCatalogs(nil, matchRequest("Prüfschrift"), MatchOptions{AppKey: "app"}, windowsFixture(t, face, user))
	if !errors.Is(err, fontfind.ErrAmbiguous) || got.Font.Path() != "" {
		t.Fatalf("conflict disappeared: %+v, %v", got, err)
	}
}

func TestMatchingMissingMetadataVersusUnknownSupport(t *testing.T) {
	for _, tc := range []struct {
		name, row string
		want      error
	}{
		{"weight missing", "/fonts/face.ttf\tExample\t?\t0\t0\tFalse\n", nil},
		{"slant missing", "/fonts/face.ttf\tExample\t80\t?\t0\tFalse\n", nil},
		{"index missing", "/fonts/face.ttf\tExample\t80\t0\t?\tFalse\n", fontfind.ErrUnverified},
		{"variable unknown", "/fonts/face.ttf\tExample\t80\t0\t0\t?\n", fontfind.ErrUnverified},
		{"variable", "/fonts/face.ttf\tExample\t80\t0\t0\tTrue\n", fontfind.ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCatalogIO(fontfind.ProviderFontconfig, []byte(fontconfigHeader+"\n"+tc.row))
			got, err := MatchCatalogs(nil, matchRequest("Example"), MatchOptions{AppKey: "app"}, h)
			if !errors.Is(err, tc.want) || (err == nil && got.Confidence != matching.Low) || (err != nil && got.Font.Path() != "") {
				t.Fatalf("metadata/support: %+v, %v", got, err)
			}
		})
	}
	h := newCatalogIO(fontfind.ProviderFontconfig, []byte("/fonts/face.ttf: Example:style=Regular\n"))
	_, err := MatchCatalogs(nil, matchRequest("Example"), MatchOptions{AppKey: "app"}, h)
	if !errors.Is(err, fontfind.ErrUnverified) {
		t.Fatalf("legacy row admitted without support metadata: %v", err)
	}
	face := windowsFixtureFace(`C:\Fonts\face.ttf`, "Example", 0, fontfind.SlantUpright)
	got, err := MatchCatalogs(nil, matchRequest("Example"), MatchOptions{AppKey: "app"}, windowsFixture(t, face))
	if err != nil || got.Confidence != matching.Low || got.Actual.Weight != 0 {
		t.Fatalf("Windows partial metadata: %+v, %v", got, err)
	}
	face.Variable = nil
	_, err = MatchCatalogs(nil, matchRequest("Example"), MatchOptions{AppKey: "app"}, windowsFixture(t, face))
	if !errors.Is(err, fontfind.ErrUnverified) {
		t.Fatalf("Windows unknown support admitted: %v", err)
	}
}

func TestMatchingUnsupportedStillBlocksRequestedFamily(t *testing.T) {
	faces := []faceFixture{{"/fonts/good.ttf", "Example", 400, fontfind.SlantUpright}, {"/fonts/bad.ttc", "Example", 400, fontfind.SlantUpright}}
	for _, provider := range []fontfind.Provider{fontfind.ProviderFontconfig, fontfind.ProviderMacOS, fontfind.ProviderWindows} {
		h := matchingFixture(t, provider, faces...)
		got, err := MatchCatalogs(nil, matchRequest("Example"), MatchOptions{AppKey: "app"}, h)
		if !errors.Is(err, fontfind.ErrUnsupported) || got.Confidence != matching.None || got.Font.Path() != "" {
			t.Fatalf("%s: unsupported candidate bypassed: %+v, %v", provider, got, err)
		}
		strict, err := FindLocalFontStrict(nil, "app", h, fontfind.Request{Family: "Example", Weight: 400, Slant: fontfind.SlantUpright})
		if !errors.Is(err, fontfind.ErrUnsupported) || strict.Path() != "" {
			t.Fatalf("strict behavior changed: %+v, %v", strict, err)
		}
	}
}

func TestMatchingMacOSScopeAndGenericAssignments(t *testing.T) {
	face := faceFixture{"/fonts/face.ttf", "Example", 400, fontfind.SlantUpright}
	other := faceFixture{"/other/unreadable.ttf", "Unclassified", 400, fontfind.SlantUpright}
	h := catalogFixture(fontfind.ProviderMacOS, face, other)
	h.dirs["/other"].errs["unreadable.ttf"] = fs.ErrPermission
	options := MatchOptions{AppKey: "app", Generics: map[string][]string{"Example": {"sans-serif", "monospace"}}}
	r := matchRequest("sans-serif")
	got, err := MatchCatalogs(nil, r, options, h)
	if err != nil || got.Confidence != matching.High || got.Actual.Family != "Example" || h.reads(other.file) != 0 || h.reads(face.file) != 1 {
		t.Fatalf("generic scope: %+v, %v", got, err)
	}
	options.Generics = nil
	_, err = MatchCatalogs(nil, r, options, h)
	if !errors.Is(err, fontfind.ErrUnverified) || h.reads(other.file) != 0 || h.reads(face.file) != 1 {
		t.Fatalf("unknown generics caused broad inspection: %v", err)
	}
	_, err = MatchCatalogs(nil, matching.Request{Weights: r.Weights}, options, h)
	if !errors.Is(err, fontfind.ErrInvalidRequest) {
		t.Fatalf("unscoped macOS read allowed: %v", err)
	}
	for _, tc := range []struct {
		data []byte
		want error
	}{
		{metadataFont(3, 400, 1), nil}, // static, but italic vs oblique unknown
		{[]byte("ttcf"), fontfind.ErrUnsupported},
		{[]byte{0, 1}, fontfind.ErrInvalidFont},
	} {
		h.add(face.file, tc.data)
		got, err = MatchCatalogs(nil, matchRequest("Example"), options, h)
		if !errors.Is(err, tc.want) || (err == nil && (got.Confidence != matching.Low || got.Actual.Slant != fontfind.SlantUnknown)) {
			t.Fatalf("macOS metadata/support: %+v, %v", got, err)
		}
	}
	h.dirs["/fonts"].errs["face.ttf"] = fs.ErrPermission
	_, err = MatchCatalogs(nil, matchRequest("Example"), options, h)
	if !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("macOS read error lost: %v", err)
	}
	delete(h.dirs["/fonts"].errs, "face.ttf")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.dirs["/fonts"].afterRead = func(string) { cancel() }
	_, err = MatchCatalogs(ctx, matchRequest("Example"), options, h)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation during invalid metadata read lost: %v", err)
	}
}

func TestMatchingOptionsAndConcurrentCalls(t *testing.T) {
	h := catalogFixture(fontfind.ProviderFontconfig, faceFixture{"/fonts/face.ttf", "Example", 400, fontfind.SlantUpright})
	for _, options := range []MatchOptions{
		{}, {AppKey: "app", Catalogs: []CatalogSource{{fontfind.ProviderFontconfig, "catalog"}}},
		{Catalogs: []CatalogSource{{fontfind.ProviderGoogleFonts, "catalog"}}},
		{AppKey: "app", Generics: map[string][]string{"Example": nil}},
		{AppKey: "app", Generics: map[string][]string{"Example": {"cursive"}}},
		{AppKey: "app", Generics: map[string][]string{"Example": {"serif"}, " EXAMPLE ": {"sans-serif"}}},
	} {
		got, err := MatchCatalogs(nil, matchRequest("Example"), options, h)
		if !errors.Is(err, fontfind.ErrInvalidRequest) || got.Font.Path() != "" {
			t.Fatalf("invalid options: %+v, %v", got, err)
		}
	}
	if h.config.count("fontconfig/fontlist.txt") != 0 {
		t.Fatal("invalid options performed IO")
	}
	options := MatchOptions{AppKey: "app", Generics: map[string][]string{"Example": {" MONOSPACE ", "sans serif"}}}
	before, _ := json.Marshal(options)
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := MatchCatalogs(context.Background(), matchRequest("sans-serif"), options, h)
			if err != nil || got.Confidence != matching.High {
				t.Errorf("concurrent MatchCatalogs: %+v, %v", got, err)
			}
		}()
	}
	wg.Wait()
	after, _ := json.Marshal(options)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("mutated configuration")
	}
	// An explicitly empty membership differs from a missing assignment.
	options.Generics["Example"] = []string{}
	got, err := MatchCatalogs(nil, matchRequest("sans-serif"), options, h)
	if err != nil || got.Confidence != matching.None {
		t.Fatalf("known no memberships: %+v, %v", got, err)
	}
	options.Generics = nil
	got, err = MatchCatalogs(nil, matchRequest("sans-serif"), options, h)
	if err != nil || got.Confidence != matching.Low {
		t.Fatalf("unknown memberships: %+v, %v", got, err)
	}
	// Ensure this test's explicit sources can also be opened through Open/ReadAll.
	h.openOnly = true
	h.add(filepath.Join("catalogs", "saved.txt"), []byte(fontconfigHeader+"\n/fonts/face.ttf\tExample\t80\t0\t0\tFalse\n"))
	got, err = MatchCatalogs(nil, matchRequest("Example"), MatchOptions{Catalogs: []CatalogSource{{fontfind.ProviderFontconfig, "catalogs/saved.txt"}}}, h)
	if err != nil || !strings.Contains(got.Explanation, "exactly") {
		t.Fatalf("explicit Open/ReadAll: %+v, %v", got, err)
	}
}
