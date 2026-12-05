package matching_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

func entry(path, family string, weight float64) matching.Entry {
	var f fontfind.ScalableFont
	f.SetFSWithProvenance(fstest.MapFS{path: &fstest.MapFile{Data: []byte(path)}}, path,
		fontfind.Provenance{Provider: fontfind.ProviderTest, Origin: path})
	return matching.Entry{Font: f, Actual: fontfind.Attributes{Family: family, Weight: weight, Slant: fontfind.SlantUpright}}
}

func families(names ...string) matching.Request {
	r := matching.Request{}
	for _, name := range names {
		r.Families = append(r.Families, matching.FamilyPreference{Name: name})
	}
	return r
}

// Every permutation must produce the same selection; catalog enumeration order
// is not a tie breaker. These small fixtures contain at most three entries.
func assertSelection(t *testing.T, r matching.Request, entries []matching.Entry, wantPath string, confidence matching.Confidence) {
	t.Helper()
	var permute func([]matching.Entry, int)
	permute = func(order []matching.Entry, start int) {
		if start < len(order) {
			for i := start; i < len(order); i++ {
				order[start], order[i] = order[i], order[start]
				permute(order, start+1)
				order[start], order[i] = order[i], order[start]
			}
			return
		}
		got, err := matching.Match(context.Background(), r, order)
		if err != nil {
			t.Fatalf("Match: %v", err)
		}
		if got.Font.Path() != wantPath || got.Confidence != confidence {
			t.Fatalf("got %q/%s, want %q/%s (%s)", got.Font.Path(), got.Confidence, wantPath, confidence, got.Explanation)
		}
		if got.Explanation == "" {
			t.Fatal("missing explanation")
		}
		for _, e := range entries {
			if e.Font.Path() == wantPath && got.Actual != e.Actual {
				t.Fatalf("actual metadata changed: got %+v, want %+v", got.Actual, e.Actual)
			}
		}
		if confidence == matching.None && got.Actual != (fontfind.Attributes{}) {
			t.Fatalf("no match contains actual metadata: %+v", got.Actual)
		}
	}
	permute(slices.Clone(entries), 0)
}

func TestAgreedRankingExamples(t *testing.T) {
	r := families("Helvetica", "Arial", "sans-serif")
	r.Weights = []matching.WeightPreference{{Value: 400}, {Label: "semi"}}
	r.Slants = []fontfind.Slant{fontfind.SlantUpright, fontfind.SlantItalic}
	h400 := entry("helvetica-400.ttf", "Helvetica", 400)
	h600 := entry("helvetica-600.ttf", "Helvetica", 600)
	hItalic := entry("helvetica-italic.ttf", "Helvetica", 400)
	hItalic.Actual.Slant = fontfind.SlantItalic
	hUnknown := entry("helvetica-unknown.ttf", "Helvetica", 0)
	neue400 := entry("neue-400.ttf", "Helvetica Neue", 400)
	neue600 := entry("neue-600.ttf", "Helvetica Neue", 600)
	arial := entry("arial.ttf", "Arial", 400)
	for _, tc := range []struct {
		name       string
		entries    []matching.Entry
		path       string
		confidence matching.Confidence
	}{
		{"exact before substring", []matching.Entry{h400, neue400}, h400.Font.Path(), matching.High},
		{"family tier before weight", []matching.Entry{h600, neue400}, h600.Font.Path(), matching.Moderate},
		{"substring before next family", []matching.Entry{neue600, arial}, neue600.Font.Path(), matching.Moderate},
		{"slant before weight", []matching.Entry{hItalic, h600}, h600.Font.Path(), matching.Moderate},
		{"known alternative before unknown", []matching.Entry{hUnknown, arial}, arial.Font.Path(), matching.Moderate},
		{"unknown remains unknown", []matching.Entry{hUnknown}, hUnknown.Font.Path(), matching.Low},
		{"outside listed weights", []matching.Entry{entry("bold.ttf", "Helvetica", 700)}, "", matching.None},
		{"empty catalog", nil, "", matching.None},
	} {
		t.Run(tc.name, func(t *testing.T) { assertSelection(t, r, tc.entries, tc.path, tc.confidence) })
	}
}

func TestFamilyMatching(t *testing.T) {
	for _, tc := range []struct {
		name, requested, actual string
		aliases                 []string
		confidence              matching.Confidence
	}{
		{"normalized", "  Cafe\u0301\tSans ", "CAFÉ\u2003SANS", nil, matching.High},
		{"unicode simple fold", "οσ", "ΟΣ", nil, matching.High},
		{"final sigma substring", "οσ", "Foundry ος Text", nil, matching.Moderate},
		{"substring anywhere", "Times", "Foundry Times New Roman", nil, matching.Moderate},
		{"substring direction", "Times New Roman", "Times", nil, matching.None},
		{"literal punctuation", "A+B", "AB", nil, matching.None},
		{"literal punctuation substring", "A+B", "Foundry A+B Text", nil, matching.Moderate},
		{"no regex", "A.*", "Arial", nil, matching.None},
		{"no punctuation removal", "A-B", "A B", nil, matching.None},
		{"catalog alias", "Helvetica", "Localized Name", []string{"Helvetica Neue", "Helvetica"}, matching.High},
		{"substring alias", "Helvetica", "Localized Name", []string{"Helvetica Neue"}, matching.Moderate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := entry("face.ttf", tc.actual, 400)
			e.Aliases = tc.aliases
			path := e.Font.Path()
			if tc.confidence == matching.None {
				path = ""
			}
			assertSelection(t, families(tc.requested), []matching.Entry{e}, path, tc.confidence)
		})
	}
}

func TestGenericMembership(t *testing.T) {
	for _, tc := range []struct {
		name       string
		request    matching.Request
		actual     string
		members    []string
		confidence matching.Confidence
	}{
		{"known", families("sans-serif"), "Example", []string{"sans-serif"}, matching.High},
		{"normalized alias", families(" SANS  SERIF "), "Example", []string{"Sans Serif"}, matching.High},
		{"overlap serif", families("serif"), "Example", []string{"serif", "monospace"}, matching.High},
		{"overlap monospace", families("monospace"), "Example", []string{"serif", "monospace"}, matching.High},
		{"generic alternative", families("Helvetica", "sans-serif"), "Example", []string{"sans-serif"}, matching.Moderate},
		{"known outside", families("sans-serif"), "Example", []string{"serif"}, matching.None},
		{"known no memberships", families("sans-serif"), "Example Sans", []string{}, matching.None},
		{"unknown classification", families("sans-serif"), "Example Sans", nil, matching.Low},
		{"keyword is not a literal name", families("sans-serif"), "sans-serif", nil, matching.Low},
		{"literal override", matching.Request{Families: []matching.FamilyPreference{{Name: "sans-serif", Literal: true}}}, "sans-serif", []string{}, matching.High},
		{"known later before uncertain first", families("sans-serif", "Example"), "Example", nil, matching.Moderate},
		{"known generic with unknown family", families("serif"), "", []string{"serif"}, matching.High},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := entry("face.ttf", tc.actual, 400)
			e.Generics = tc.members
			path := e.Font.Path()
			if tc.confidence == matching.None {
				path = ""
			}
			assertSelection(t, tc.request, []matching.Entry{e}, path, tc.confidence)
		})
	}
	unknown := entry("unknown.ttf", "Example Sans", 400)
	known := entry("known.ttf", "Other", 600)
	known.Generics = []string{"sans-serif"}
	r := families("sans-serif")
	r.Weights = []matching.WeightPreference{{Value: 400}, {Value: 600}}
	assertSelection(t, r, []matching.Entry{unknown, known}, "known.ttf", matching.Moderate)
}

func TestWeightBucketsAndNumericPrecision(t *testing.T) {
	for _, tc := range []struct {
		label     string
		low, high float64
	}{
		{"thin", 1, 150}, {"extra-light", 150, 250}, {"light", 250, 350},
		{"regular", 350, 450}, {"medium", 450, 550}, {"semibold", 550, 650},
		{"bold", 650, 750}, {"extra-bold", 750, 850}, {"black", 850, 950},
		{"extra-black", 950, 1000},
	} {
		t.Run(tc.label, func(t *testing.T) {
			r := matching.Request{Weights: []matching.WeightPreference{{Label: tc.label}}}
			for _, w := range []float64{tc.low, tc.low + 0.25, math.Nextafter(tc.high, 0)} {
				t.Run(fmt.Sprint(w), func(t *testing.T) {
					assertSelection(t, r, []matching.Entry{entry("face.ttf", "Example", w)}, "face.ttf", matching.High)
				})
			}
			if tc.low > 1 {
				assertSelection(t, r, []matching.Entry{entry("face.ttf", "Example", math.Nextafter(tc.low, 0))}, "", matching.None)
			}
			wantPath, confidence := "", matching.None
			if tc.high == 1000 {
				wantPath, confidence = "face.ttf", matching.High
			}
			assertSelection(t, r, []matching.Entry{entry("face.ttf", "Example", tc.high)}, wantPath, confidence)
		})
	}
	for _, tc := range []struct {
		label string
		value float64
	}{
		{"normal", 400}, {"Semi", 580.25}, {"Semi Bold", 580.25},
		{"semi-bold", 580.25}, {"SEMIBOLD", 580.25}, {" Extra\u2003Light ", 200},
	} {
		t.Run(tc.label, func(t *testing.T) {
			assertSelection(t, matching.Request{Weights: []matching.WeightPreference{{Label: tc.label}}},
				[]matching.Entry{entry("face.ttf", "Example", tc.value)}, "face.ttf", matching.High)
		})
	}
	for _, tc := range []struct {
		name       string
		choices    []matching.WeightPreference
		value      float64
		confidence matching.Confidence
	}{
		{"fraction exact", []matching.WeightPreference{{Value: 580.25}}, 580.25, matching.High},
		{"no numeric tolerance", []matching.WeightPreference{{Value: 580.25}}, math.Nextafter(580.25, 600), matching.None},
		{"no numeric approximation", []matching.WeightPreference{{Value: 600}}, 580, matching.None},
		{"second bucket", []matching.WeightPreference{{Value: 600}, {Label: "semi"}}, 580, matching.Moderate},
		{"first bucket", []matching.WeightPreference{{Label: "semi"}, {Value: 600}}, 580, matching.High},
		{"unknown", []matching.WeightPreference{{Label: "semi"}}, 0, matching.Low},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := "face.ttf"
			if tc.confidence == matching.None {
				path = ""
			}
			assertSelection(t, matching.Request{Weights: tc.choices}, []matching.Entry{entry("face.ttf", "Example", tc.value)}, path, tc.confidence)
		})
	}
}

func TestPreferenceOrderAndTieBreaks(t *testing.T) {
	italic := entry("italic.ttf", "Example", 600)
	italic.Actual.Slant = fontfind.SlantItalic
	upright := entry("upright.ttf", "Example", 400)
	r := families("Example")
	r.Weights = []matching.WeightPreference{{Value: 400}, {Value: 600}}
	r.Slants = []fontfind.Slant{fontfind.SlantItalic, fontfind.SlantUpright}
	assertSelection(t, r, []matching.Entry{upright, italic}, "italic.ttf", matching.Moderate)
	r.Slants = nil
	r.Weights = []matching.WeightPreference{{Value: 600}, {Value: 400}}
	assertSelection(t, r, []matching.Entry{upright, italic}, "italic.ttf", matching.High)

	a, b := entry("a.ttf", "Example", 580), entry("b.ttf", "Example", 600)
	b.SourceOrder = 1
	r = matching.Request{Weights: []matching.WeightPreference{{Label: "semi"}}}
	assertSelection(t, r, []matching.Entry{a, b}, "b.ttf", matching.High) // bucket center before source
	b.Actual.Weight = 620
	a.SourceOrder, b.SourceOrder = 1, 0
	assertSelection(t, r, []matching.Entry{a, b}, "b.ttf", matching.High) // source before path
	a.SourceOrder = 0
	a.Actual.Family, b.Actual.Family = "  zeta  ", "alpha"
	assertSelection(t, r, []matching.Entry{a, b}, "b.ttf", matching.High) // normalized family before path
	a.Actual.Family = "ALPHA"
	assertSelection(t, r, []matching.Entry{a, b}, "a.ttf", matching.High) // path breaks equal family and distance

	// Identical relative paths can still have distinct recorded origins. Neither
	// origin is interpreted as an OS path or used to change the retained resource.
	a, b = entry("same.ttf", "Example", 400), entry("same.ttf", "Example", 400)
	for i, e := range []*matching.Entry{&a, &b} {
		origin := []string{"https://example.test/a.ttf", "https://example.test/b.ttf"}[i]
		e.Font.SetFSWithProvenance(fstest.MapFS{"same.ttf": &fstest.MapFile{Data: []byte(origin)}}, "same.ttf",
			fontfind.Provenance{Provider: fontfind.ProviderGoogleFonts, Source: fontfind.SourceDownloadCache, Origin: origin})
	}
	for _, entries := range [][]matching.Entry{{a, b}, {b, a}} {
		got, err := matching.Match(nil, families("Example"), entries)
		if err != nil || got.Font.Provenance() != a.Font.Provenance() {
			t.Fatalf("origin tie break: %+v, %v", got, err)
		}
		data, err := got.Font.ReadFontData()
		if err != nil || string(data) != a.Font.Provenance().Origin {
			t.Fatalf("selected wrong resource: %q, %v", data, err)
		}
	}
}

func TestUnknownMetadataAndContradictions(t *testing.T) {
	e := entry("face.ttf", "", 0)
	e.Actual.Slant = fontfind.SlantUnknown
	// Misleading legacy/filename data must not supply catalog attributes.
	e.Font.Name, e.Font.Weight, e.Font.Style = "Helvetica", fontfind.WeightBold, fontfind.StyleItalic
	r := families("Helvetica")
	r.Weights = []matching.WeightPreference{{Value: 400}}
	r.Slants = []fontfind.Slant{fontfind.SlantUpright}
	assertSelection(t, r, []matching.Entry{e}, "face.ttf", matching.Low)
	got, err := matching.Match(nil, r, []matching.Entry{e})
	if err != nil || !strings.Contains(got.Explanation, "family name unknown") || !strings.Contains(got.Explanation, "weight unknown") || !strings.Contains(got.Explanation, "slant unknown") {
		t.Fatalf("missing uncertainty explanation: %q, %v", got.Explanation, err)
	}
	for _, change := range []func(*matching.Entry){
		func(e *matching.Entry) { e.Actual.Family = "Other" },
		func(e *matching.Entry) { e.Actual.Weight = 700 },
		func(e *matching.Entry) { e.Actual.Slant = fontfind.SlantOblique },
	} {
		contradiction := e
		change(&contradiction)
		assertSelection(t, r, []matching.Entry{contradiction}, "", matching.None)
	}
	e.Actual.Weight = 400
	assertSelection(t, matching.Request{Weights: r.Weights}, []matching.Entry{e}, "face.ttf", matching.High)
	e.Actual = fontfind.Attributes{Family: "Helvetica"}
	assertSelection(t, families("Helvetica"), []matching.Entry{e}, "face.ttf", matching.High)
}

func TestInvalidRequestsAndEntries(t *testing.T) {
	requests := []matching.Request{
		{}, families(" \t"), {Slants: []fontfind.Slant{fontfind.SlantUnknown}}, {Slants: []fontfind.Slant{"normal"}},
		{Weights: []matching.WeightPreference{{Label: "heavy"}}},
		{Weights: []matching.WeightPreference{{Label: "semi", Value: 600}}},
	}
	for _, w := range []float64{0, -1, 0.5, 1001, math.NaN(), math.Inf(1), math.Inf(-1)} {
		requests = append(requests, matching.Request{Weights: []matching.WeightPreference{{Value: w}}})
	}
	for i, r := range requests {
		got, err := matching.Match(nil, r, []matching.Entry{entry("face.ttf", "Example", 400)})
		assertError(t, fmt.Sprintf("request %d", i), got, err, fontfind.ErrInvalidRequest)
	}
	entries := []matching.Entry{{}}
	for _, change := range []func(*matching.Entry){
		func(e *matching.Entry) { e.SourceOrder = -1 },
		func(e *matching.Entry) { e.Actual.Slant = "normal" },
		func(e *matching.Entry) { e.Aliases = []string{" "} },
		func(e *matching.Entry) { e.Generics = []string{"cursive"} },
	} {
		e := entry("bad.ttf", "Other", 400)
		change(&e)
		entries = append(entries, e)
	}
	for _, w := range []float64{-1, 0.5, 1001, math.NaN(), math.Inf(1), math.Inf(-1)} {
		entries = append(entries, entry("bad.ttf", "Other", w))
	}
	for i, e := range entries {
		// Invalid metadata is still an error beside an otherwise selectable row.
		got, err := matching.Match(nil, families("Example"), []matching.Entry{entry("good.ttf", "Example", 400), e})
		assertError(t, fmt.Sprintf("entry %d", i), got, err, fontfind.ErrInvalidCatalog)
	}
}

func assertError(t *testing.T, name string, got matching.Result, err, want error) {
	t.Helper()
	if !errors.Is(err, want) || got.Font.Path() != "" || got.Actual != (fontfind.Attributes{}) || got.Confidence != matching.None {
		t.Fatalf("%s: result %+v, error %v; want %v and no selection", name, got, err, want)
	}
}

func TestUnresolvedIdentityCollision(t *testing.T) {
	a := entry("same.ttf", "Example", 400)
	b := entry("same.ttf", "Example", 400) // separate filesystem, same visible identity
	for _, rows := range [][]matching.Entry{{a, b}, {b, a}, {a, a}} {
		got, err := matching.Match(nil, families("Example"), rows)
		assertError(t, "tied winning rows", got, err, fontfind.ErrAmbiguous)
	}
	better := entry("better.ttf", "Example", 400)
	a.SourceOrder, b.SourceOrder = 1, 1
	assertSelection(t, families("Example"), []matching.Entry{a, b, better}, "better.ttf", matching.High)
}

type trackedFS struct {
	reads atomic.Int32
	err   error
}

func (s *trackedFS) Open(name string) (fs.File, error) {
	s.reads.Add(1)
	return nil, fmt.Errorf("unexpected Open(%q)", name)
}

func (s *trackedFS) ReadFile(name string) ([]byte, error) {
	s.reads.Add(1)
	if s.err != nil {
		return nil, s.err
	}
	return []byte("virtual selected bytes for " + name), nil
}

func TestRetainedIOProvenanceAndStrictSeparation(t *testing.T) {
	for _, readErr := range []error{nil, fs.ErrPermission} {
		source := &trackedFS{err: readErr}
		provenance := fontfind.Provenance{
			Provider: fontfind.ProviderGoogleFonts, Source: fontfind.SourceDownloadCache,
			Origin: "/this-is-a-label/never-infer-a-local-path.ttf", Scope: fontfind.ScopeUser,
		}
		e := entry("cache/face.ttf", "Example", 400)
		e.Font.SetFSWithProvenance(source, e.Font.Path(), provenance)
		strict := fontfind.Request{Family: "Example", Weight: 400, Slant: fontfind.SlantUpright}
		info := fontfind.MatchInfo{Requested: strict, Actual: e.Actual, Quality: fontfind.MatchExact, Evidence: fontfind.EvidenceFontconfig}
		e.Font.SetMatch(info)
		got, err := matching.Match(nil, families("Example"), []matching.Entry{e})
		if err != nil || got.Confidence != matching.High || got.Font.Path() != "cache/face.ttf" || got.Font.Provenance() != provenance {
			t.Fatalf("resource changed: %+v, %v", got, err)
		}
		if source.reads.Load() != 0 {
			t.Fatal("matching performed IO")
		}
		if path, known := got.Font.LocalPath(); known || path != "" {
			t.Fatalf("inferred virtual local path: %q", path)
		}
		if got.Font.Match() != (fontfind.MatchInfo{}) || got.Font.Match().IsExact(strict) || e.Font.Match() != info {
			t.Fatal("broad matching leaked strict acceptance or mutated input")
		}
		data, err := got.Font.ReadFontData()
		if !errors.Is(err, readErr) || source.reads.Load() != 1 {
			t.Fatalf("retained read: %q, %v, %d calls", data, err, source.reads.Load())
		}
		if readErr == nil && string(data) != "virtual selected bytes for cache/face.ttf" {
			t.Fatalf("wrong bytes: %q", data)
		}
	}

	root := t.TempDir()
	path := filepath.Join(root, "face.ttf")
	if err := os.WriteFile(path, []byte("local bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	e := entry("face.ttf", "Example", 400)
	e.Font.SetFSWithProvenance(fontfind.LocalDirFS(root), "face.ttf", fontfind.Provenance{
		Provider: fontfind.ProviderGoogleFonts, Source: fontfind.SourceDownloadCache, Origin: "https://example.test/face.ttf",
	})
	got, err := matching.Match(nil, families("Example"), []matching.Entry{e})
	if err != nil {
		t.Fatal(err)
	}
	if local, known := got.Font.LocalPath(); !known || local != path || got.Font.Provenance() != e.Font.Provenance() {
		t.Fatalf("lost explicit local backing: %q, %v", local, known)
	}
	data, err := got.Font.ReadFontData()
	if err != nil || string(data) != "local bytes" {
		t.Fatalf("local read: %q, %v", data, err)
	}
}

func TestContextAndConcurrentImmutableInputs(t *testing.T) {
	r := families("Helvetica", "Arial")
	r.Weights = []matching.WeightPreference{{Value: 400}, {Label: "semi"}}
	r.Slants = []fontfind.Slant{fontfind.SlantUpright, fontfind.SlantItalic}
	e := entry("face.ttf", "Helvetica", 400)
	e.Aliases, e.Generics = []string{"Localized"}, []string{"sans-serif"}
	entries := []matching.Entry{e}
	requestBefore := matching.Request{Families: slices.Clone(r.Families), Weights: slices.Clone(r.Weights), Slants: slices.Clone(r.Slants)}
	entryBefore := e
	entryBefore.Aliases, entryBefore.Generics = slices.Clone(e.Aliases), slices.Clone(e.Generics)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancelExpired := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelExpired()
	for _, ctx := range []context.Context{canceled, expired} {
		got, err := matching.Match(ctx, r, entries)
		assertError(t, "context", got, err, ctx.Err())
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 20 {
				got, err := matching.Match(context.Background(), r, entries)
				if err != nil || got.Confidence != matching.High || got.Actual != e.Actual {
					t.Errorf("concurrent Match: %+v, %v", got, err)
					return
				}
				got.Actual.Family = "Changed"
				got.Font.SetFS(fstest.MapFS{}, "changed.ttf")
			}
		}()
	}
	wg.Wait()
	if !reflect.DeepEqual(r, requestBefore) || !reflect.DeepEqual(entries, []matching.Entry{entryBefore}) {
		t.Fatal("request or entries mutated")
	}
}
