package fontfind_test

import (
	"math"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
)

func TestSelectionMetadataAndLabels(t *testing.T) {
	for _, tc := range []struct {
		weight float64
		label  string
	}{{0, ""}, {100, "thin"}, {200, "extra-light"}, {300, "light"}, {400, "regular"}, {500, "medium"}, {600, "semibold"}, {700, "bold"}, {800, "extra-bold"}, {900, "black"}, {1000, "extra-black"}, {450, "medium"}, {math.NaN(), ""}, {math.Inf(1), ""}} {
		if got := fontfind.WeightLabel(tc.weight); got != tc.label {
			t.Errorf("weight %g => %q, want %q", tc.weight, got, tc.label)
		}
	}
	r := fontfind.Request{Family: "Requested", Weight: 600, Slant: fontfind.SlantItalic}
	m := fontfind.MatchInfo{Requested: r, Actual: fontfind.Attributes{Family: "Requested", Weight: 600, Slant: fontfind.SlantItalic}, Quality: fontfind.MatchExact, Evidence: fontfind.EvidenceFontconfig}
	if !m.IsExact(r) {
		t.Fatal("complete evidence rejected")
	}
	var f fontfind.ScalableFont
	f.SetFS(fstest.MapFS{}, "one.ttf")
	f.SetMatch(m)
	copy := f.Match()
	copy.Actual.Weight = 700
	if f.Match() != m {
		t.Fatal("getter allowed mutation")
	}
	for _, change := range []func(*fontfind.MatchInfo){
		func(m *fontfind.MatchInfo) { m.Actual.Weight = 700 },
		func(m *fontfind.MatchInfo) { m.Actual.Family = "Other" },
		func(m *fontfind.MatchInfo) { m.Actual.Slant = fontfind.SlantOblique },
		func(m *fontfind.MatchInfo) { m.Quality = fontfind.MatchUnverified },
		func(m *fontfind.MatchInfo) { m.Evidence = "" },
	} {
		modified := m
		change(&modified)
		if modified.IsExact(r) {
			t.Fatalf("false exact: %+v", modified)
		}
	}
	f.SetFS(fstest.MapFS{}, "two.ttf")
	if f.Match() != (fontfind.MatchInfo{}) {
		t.Fatal("SetFS retained stale selected metadata")
	}
	f.SetMatch(m)
	f.SetFSWithProvenance(fstest.MapFS{}, "three.ttf", fontfind.Provenance{})
	if f.Match() != (fontfind.MatchInfo{}) {
		t.Fatal("SetFSWithProvenance retained stale selected metadata")
	}
}
