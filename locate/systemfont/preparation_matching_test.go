package systemfont

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

func preparedFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "preparation", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func preparationCatalogFixture(t *testing.T, provider fontfind.Provider) (*catalogIO, string) {
	t.Helper()
	file := "/fonts/collection.ttc"
	var data []byte
	switch provider {
	case fontfind.ProviderFontconfig:
		data = []byte(fontconfigHeader + "\n" + file + "\tFixture First\t80\t0\t0\tfalse\n" + file + "\tFixture Second\t200\t0\t1\tfalse\n" + file + "\tFixture Variable\t80\t0\t2\tfalse\n" + file + "\tFixture Variable\t200\t0\t65538\tfalse\n" + file + "\tFixture Variable\t[0 210]\t0\t2147483650\ttrue\n/other/unused.ttc\tUnrelated\t80\t0\t0\tfalse\n")
	case fontfind.ProviderMacOS:
		data = []byte(`{"SPFontsDataType":[{"path":"/fonts/collection.ttc","enabled":"yes","valid":"yes","typefaces":[{"_name":"FixtureFirst","family":"Fixture First","enabled":"yes","valid":"yes"},{"_name":"FixtureSecond","family":"Fixture Second","enabled":"yes","valid":"yes"},{"_name":"FixtureVariable","family":"Fixture Variable","enabled":"yes","valid":"yes"}]},{"path":"/other/unused.ttc","enabled":"yes","valid":"yes","typefaces":[{"family":"Unrelated","enabled":"yes","valid":"yes"}]}]}`)
	case fontfind.ProviderWindows:
		file = "C:/fonts/collection.ttc"
		var faces []windowsFace
		for i, name := range []string{"Fixture First", "Fixture Second", "Fixture Variable"} {
			face := windowsFixtureFace(file, name, 400, fontfind.SlantUpright)
			index, count, variable := i, 4, i == 2
			face.FaceIndex, face.FaceCount, face.Variable = &index, &count, &variable
			face.Status, face.Format = "unsupported", "collection"
			if i == 1 {
				face.Weight = 700
			}
			if i == 2 {
				face.FamilyNames = append(face.FamilyNames, windowsFamilyName{Language: "zz", Name: "Localized Variable"})
			}
			faces = append(faces, face)
		}
		complete := true
		data, _ = json.Marshal(windowsCatalog{Version: 1, Complete: &complete, Fonts: faces})
	}
	h := newCatalogIO(provider, data)
	h.add(file, preparedFixture(t, "collection.ttc"))
	return h, file
}

func TestPreparationCatalogProviders(t *testing.T) {
	for _, provider := range []fontfind.Provider{fontfind.ProviderFontconfig, fontfind.ProviderMacOS, fontfind.ProviderWindows} {
		for _, openOnly := range []bool{false, true} {
			t.Run(fmt.Sprint(provider, openOnly), func(t *testing.T) {
				h, file := preparationCatalogFixture(t, provider)
				h.openOnly = openOnly
				r := matchRequest("Fixture Second")
				r.Weights = []matching.WeightPreference{{Value: 700}}
				got, err := MatchCatalogsForPreparation(nil, r, MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
				if err != nil || got.Confidence != matching.High || got.Preparation == nil || got.Preparation.FaceIndex != 1 || got.Actual.Weight != 700 {
					t.Fatal(got, err)
				}
				if h.reads(file) != 1 || h.reads("/other/unused.ttc") != 0 {
					t.Fatal("not scoped", h.reads(file))
				}
				if p, ok := got.Font.LocalPath(); ok || p != "" {
					t.Fatal("inferred path", p)
				}
				if got.Font.Match() != (fontfind.MatchInfo{}) {
					t.Fatal("strict evidence attached")
				}
				prepared, err := got.Preparation.Prepare(nil, got.Font, nil, nil)
				if err != nil || prepared.Actual.Family != "Fixture Second" {
					t.Fatal(prepared, err)
				}
				concrete := prepared.Font.Source()
				if concrete.Provenance().Source != fontfind.SourcePrepared {
					t.Fatal(concrete.Provenance())
				}
				if _, err = fontfind.Obtain(nil, prepared.Font.Source()); err != nil {
					t.Fatal("unusable extracted output", err)
				}
				_, err = MatchCatalogs(nil, r, MatchOptions{AppKey: "app"}, h)
				if !errors.Is(err, fontfind.ErrUnsupported) {
					t.Fatal("ordinary admission changed", err)
				}
				_, err = FindLocalFontStrict(nil, "app", h, fontfind.Request{Family: "Fixture Second", Weight: 700, Slant: fontfind.SlantUpright})
				if !errors.Is(err, fontfind.ErrUnsupported) {
					t.Fatal("strict contract changed", err)
				}
				r.Families = []matching.FamilyPreference{{Name: "Fixture Variable"}}
				got, err = MatchCatalogsForPreparation(nil, r, MatchOptions{AppKey: "app"}, PreparationOptions{Axes: map[string]float64{"wdth": 125}}, h)
				if err != nil || got.Confidence != matching.High || got.Preparation.FaceIndex != 2 || got.Actual.Weight != 700 || len(got.Preparation.Axes) != 2 || got.Preparation.Axes[0].Value != 125 || got.Preparation.Axes[1].Value != 700 {
					t.Fatal(got, err)
				}
				if provider == fontfind.ProviderWindows {
					r.Families = []matching.FamilyPreference{{Name: "Localized Variable"}}
					alias, err := MatchCatalogsForPreparation(nil, r, MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
					if err != nil || alias.Confidence != matching.High || alias.Preparation.FaceIndex != 2 {
						t.Fatal(alias, err)
					}
				}
			})
		}
	}
}

func TestPreparationSourceChangesAndCache(t *testing.T) {
	h, _ := preparationCatalogFixture(t, fontfind.ProviderFontconfig)
	r := matchRequest("Fixture Variable")
	r.Weights = []matching.WeightPreference{{Label: "bold"}}
	got, err := MatchCatalogsForPreparation(nil, r, MatchOptions{AppKey: "app"}, PreparationOptions{Axes: map[string]float64{"wdth": 125}}, h)
	if err != nil {
		t.Fatal(err)
	}
	output := preparedFixture(t, "instance-700-125.ttf")
	calls := 0
	backend := &fontfind.FontToolsBackend{Python: "controlled-python", Runner: func(_ context.Context, program string, args ...string) ([]byte, error) {
		if slices.Contains(args, "--version") {
			return []byte("4.51.0"), nil
		}
		calls++
		if args[3] != "wdth=125" || args[4] != "wght=700" {
			t.Fatal(args)
		}
		return nil, os.WriteFile(args[6], output, 0600)
	}}
	cache, err := fontfind.NewCache(fontfind.CacheOptions{Directory: filepath.Join(t.TempDir(), "cache")})
	if err != nil {
		t.Fatal(err)
	}
	for _, hit := range []bool{false, true} {
		prepared, err := got.Preparation.Prepare(nil, got.Font, backend, cache)
		if err != nil || prepared.CacheHit != hit || prepared.Actual.Weight != 700 || !bytes.Equal(prepared.Font.Bytes(), output) {
			t.Fatal(prepared, err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	h.add("/fonts/collection.ttc", preparedFixture(t, "variable.ttf"))
	_, err = got.Preparation.Prepare(nil, got.Font, backend, cache)
	if !errors.Is(err, fontfind.ErrUnverified) || calls != 1 {
		t.Fatal("stale plan executed", err, calls)
	}
}

func TestPreparationScopeAndFailures(t *testing.T) {
	r := matchRequest("Fixture Variable")
	for _, tc := range []struct {
		name string
		row  string
		data []byte
		want error
	}{
		{"missing", "/fonts/v.ttf\tFixture Variable\t80\t0\t0\ttrue", nil, fs.ErrNotExist},
		{"wrong family", "/fonts/v.ttf\tFixture Variable\t80\t0\t1\ttrue", preparedFixture(t, "collection.ttc"), fontfind.ErrUnverified},
		{"wrong index", "/fonts/v.ttf\tFixture Variable\t80\t0\t19\ttrue", preparedFixture(t, "collection.ttc"), fontfind.ErrInvalidCatalog},
		{"malformed", "/fonts/v.ttf\tFixture Variable\t80\t0\t0\ttrue", []byte("broken"), fontfind.ErrInvalidFont},
		{"unverified", "/fonts/v.ttf\tFixture Variable\t80\t0\t?\ttrue", nil, fontfind.ErrUnverified},
		{"false variable claim", "/fonts/v.ttf\tFixture Variable\t80\t0\t0\ttrue", preparedFixture(t, "instance-default.ttf"), fontfind.ErrUnverified},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCatalogIO(fontfind.ProviderFontconfig, []byte(fontconfigHeader+"\n"+tc.row+"\n/fonts/good.ttf\tFixture Variable\t80\t0\t0\tfalse\n"))
			if tc.data != nil {
				h.add("/fonts/v.ttf", tc.data)
			}
			got, err := MatchCatalogsForPreparation(nil, r, MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
			if !errors.Is(err, tc.want) || got.Confidence != matching.None {
				t.Fatal(got, err)
			}
		})
	}
	// A recognized unsupported table must still block a supported sibling.
	data := preparedFixture(t, "variable.ttf")
	for i := 0; i < int(binary.BigEndian.Uint16(data[4:6])); i++ {
		record := data[12+i*16 : 28+i*16]
		if string(record[:4]) == "HVAR" {
			copy(record[:4], "VARC")
		}
	}
	h := newCatalogIO(fontfind.ProviderFontconfig, []byte(fontconfigHeader+"\n/fonts/v.ttf\tFixture Variable\t80\t0\t0\ttrue\n/fonts/good.ttf\tFixture Variable\t80\t0\t0\tfalse\n"))
	h.add("/fonts/v.ttf", data)
	_, err := MatchCatalogsForPreparation(nil, r, MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
	if !errors.Is(err, fontfind.ErrUnsupported) {
		t.Fatal("unsupported candidate hidden", err)
	}
	h, _ = preparationCatalogFixture(t, fontfind.ProviderFontconfig)
	unknown := matchRequest("sans-serif")
	_, err = MatchCatalogsForPreparation(nil, unknown, MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
	if !errors.Is(err, fontfind.ErrUnverified) || h.reads("/fonts/collection.ttc") != 0 {
		t.Fatal("unknown generic read", err)
	}
	got, err := MatchCatalogsForPreparation(nil, unknown, MatchOptions{AppKey: "app", Generics: map[string][]string{"Fixture First": {"sans-serif"}, "Fixture Second": {}, "Fixture Variable": {}, "Unrelated": {}}}, PreparationOptions{}, h)
	if err != nil || got.Confidence != matching.High || got.Preparation.FaceIndex != 0 {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	before := h.config.count("fontconfig/fontlist.txt")
	_, err = MatchCatalogsForPreparation(ctx, r, MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
	if !errors.Is(err, context.Canceled) || h.config.count("fontconfig/fontlist.txt") != before {
		t.Fatal(err)
	}
	_, err = MatchCatalogsForPreparation(nil, matching.Request{Weights: []matching.WeightPreference{{Value: 400}}}, MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
	if !errors.Is(err, fontfind.ErrInvalidRequest) {
		t.Fatal(err)
	}
}

func TestPreparationStaticCatalogsStayLazy(t *testing.T) {
	h := newCatalogIO(fontfind.ProviderFontconfig, []byte(fontconfigHeader+"\n/missing.ttf\tExample\t80\t0\t0\tfalse\n"))
	for _, axes := range []map[string]float64{nil, {"wdth": 100}} {
		got, err := MatchCatalogsForPreparation(nil, matchRequest("Example"), MatchOptions{AppKey: "app"}, PreparationOptions{Axes: axes}, h)
		want := matching.High
		if axes != nil {
			want = matching.None
		}
		if err != nil || got.Confidence != want || got.Preparation != nil || len(h.dirs) != 0 {
			t.Fatal(got, err)
		}
	}
	// Multiple family records in a macOS collection never become aliases of all
	// faces: an unrelated bold face cannot satisfy a regular family's weight.
	h, _ = preparationCatalogFixture(t, fontfind.ProviderMacOS)
	r := matchRequest("Fixture First")
	r.Weights = []matching.WeightPreference{{Value: 700}}
	got, err := MatchCatalogsForPreparation(nil, r, MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
	if err != nil || got.Confidence != matching.None {
		t.Fatal(got, err)
	}
	if strings.Contains(got.Explanation, "preparation required") {
		t.Fatal(got)
	}
}

func TestPreparationMacFamilyMembershipsAndCancellation(t *testing.T) {
	h, file := preparationCatalogFixture(t, fontfind.ProviderMacOS)
	options := MatchOptions{AppKey: "app", Generics: map[string][]string{"Fixture First": {"sans-serif"}, "Fixture Second": {"serif"}, "Fixture Variable": {}, "Unrelated": {}}}
	got, err := MatchCatalogsForPreparation(nil, matchRequest("sans-serif"), options, PreparationOptions{}, h)
	if err != nil || got.Confidence != matching.High || got.Preparation.FaceIndex != 0 || h.reads(file) != 1 {
		t.Fatal(got, err)
	}
	// Cancel during the retained read, before any successful selection.
	h, _ = preparationCatalogFixture(t, fontfind.ProviderMacOS)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.dirs["/fonts"].afterRead = func(string) { cancel() }
	got, err = MatchCatalogsForPreparation(ctx, matchRequest("Fixture First"), MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
	if !errors.Is(err, context.Canceled) || got.Confidence != matching.None {
		t.Fatal(got, err)
	}
}

func TestPreparationCFFAndWindowsCount(t *testing.T) {
	h := newCatalogIO(fontfind.ProviderFontconfig, []byte(fontconfigHeader+"\n/fonts/c.ttc\tGo\t80\t0\t3\tfalse\n"))
	h.add("/fonts/c.ttc", preparedFixture(t, "collection.ttc"))
	got, err := MatchCatalogsForPreparation(nil, matchRequest("Go"), MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
	if err != nil || got.Confidence != matching.High || got.Preparation.FaceIndex != 3 {
		t.Fatal(got, err)
	}
	if _, err = got.Preparation.Prepare(nil, got.Font, nil, nil); err != nil {
		t.Fatal(err)
	}
	h, file := preparationCatalogFixture(t, fontfind.ProviderWindows)
	face := windowsFixtureFace(file, "Fixture First", 400, fontfind.SlantUpright)
	index, count := 0, 5
	face.FaceIndex, face.FaceCount = &index, &count
	face.Status, face.Format = "unsupported", "collection"
	complete := true
	data, _ := json.Marshal(windowsCatalog{Version: 1, Complete: &complete, Fonts: []windowsFace{face}})
	h.config = newCatalogIO(fontfind.ProviderWindows, data).config
	_, err = MatchCatalogsForPreparation(nil, matchRequest("Fixture First"), MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
	if !errors.Is(err, fontfind.ErrUnverified) {
		t.Fatal("stale face count", err)
	}
}
