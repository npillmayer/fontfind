package matching_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

func TestInstanceCoordinates(t *testing.T) {
	face := fontfind.FaceInfo{Actual: fontfind.Attributes{Family: "Example", Weight: 400, Slant: fontfind.SlantUpright}, Axes: []fontfind.Axis{{Tag: "wght", Min: 350, Default: 400, Max: 625}, {Tag: "wdth", Min: 75, Default: 100, Max: 125}}}
	for _, tc := range []struct {
		name       string
		weights    []matching.WeightPreference
		axes       map[string]float64
		weight     float64
		confidence matching.Confidence
	}{
		{"defaults", nil, nil, 400, matching.High},
		{"numeric", []matching.WeightPreference{{Value: 512.5}}, nil, 512.5, matching.High},
		{"later number", []matching.WeightPreference{{Value: 700}, {Value: 600}}, nil, 600, matching.Moderate},
		{"semi alias", []matching.WeightPreference{{Label: "semi"}}, nil, 600, matching.High},
		{"bucket edge", []matching.WeightPreference{{Label: "light"}, {Label: "bold"}}, nil, 0, matching.None},
		{"no clamping", []matching.WeightPreference{{Value: 700}}, nil, 0, matching.None},
		{"explicit", nil, map[string]float64{"wght": 575, "wdth": 125}, 575, matching.High},
		{"conflicting preference", []matching.WeightPreference{{Value: 400}}, map[string]float64{"wght": 575}, 575, matching.None},
		{"unsupported axis", nil, map[string]float64{"opsz": 12}, 0, matching.None},
		{"out of range", nil, map[string]float64{"wdth": 150}, 0, matching.None},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := families("Example")
			r.Weights = tc.weights
			actual, coords, ok, err := matching.InstanceCoordinates(r, face, tc.axes)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				if tc.confidence != matching.None {
					t.Fatal("unexpected ineligible")
				}
				return
			}
			if actual.Weight != tc.weight || len(coords) != 2 || coords[0].Tag != "wdth" || coords[1].Tag != "wght" {
				t.Fatal(actual, coords)
			}
			e := entry("v.ttf", "Example", actual.Weight)
			e.Actual = actual
			result, err := matching.Match(nil, r, []matching.Entry{e})
			if err != nil || result.Confidence != tc.confidence {
				t.Fatal(result, err)
			}
		})
	}
	// An equivalence bucket may choose a range endpoint when its center is absent.
	face.Axes[0].Min, face.Axes[0].Default, face.Axes[0].Max = 610, 610, 625
	r := families("Example")
	r.Weights = []matching.WeightPreference{{Label: "semibold"}}
	a, _, ok, err := matching.InstanceCoordinates(r, face, nil)
	if err != nil || !ok || a.Weight != 610 {
		t.Fatal(a, ok, err)
	}
	_, _, _, err = matching.InstanceCoordinates(r, face, map[string]float64{"wght": math.NaN()})
	if !errors.Is(err, fontfind.ErrInvalidRequest) {
		t.Fatal(err)
	}
}

func TestInstanceSlants(t *testing.T) {
	for _, tc := range []struct {
		name     string
		axes     []fontfind.Axis
		explicit map[string]float64
		wanted   fontfind.Slant
		actual   fontfind.Slant
		coords   []fontfind.AxisCoordinate
	}{
		{"italic", []fontfind.Axis{{Tag: "ital", Min: 0, Default: 0, Max: 1}}, nil, fontfind.SlantItalic, fontfind.SlantItalic, []fontfind.AxisCoordinate{{Tag: "ital", Value: 1}}},
		{"upright", []fontfind.Axis{{Tag: "slnt", Min: -20, Default: -12, Max: 0}}, nil, fontfind.SlantUpright, fontfind.SlantUpright, []fontfind.AxisCoordinate{{Tag: "slnt", Value: 0}}},
		{"default oblique", []fontfind.Axis{{Tag: "slnt", Min: -20, Default: -12, Max: 0}}, nil, fontfind.SlantOblique, fontfind.SlantOblique, []fontfind.AxisCoordinate{{Tag: "slnt", Value: -12}}},
		{"no invented angle", []fontfind.Axis{{Tag: "slnt", Min: -20, Default: 0, Max: 0}}, nil, fontfind.SlantOblique, fontfind.SlantUpright, []fontfind.AxisCoordinate{{Tag: "slnt", Value: 0}}},
		{"explicit angle", []fontfind.Axis{{Tag: "slnt", Min: -20, Default: 0, Max: 0}}, map[string]float64{"slnt": -8}, fontfind.SlantOblique, fontfind.SlantOblique, []fontfind.AxisCoordinate{{Tag: "slnt", Value: -8}}},
		{"partial italic unknown", []fontfind.Axis{{Tag: "ital", Min: 0, Default: 0, Max: 1}}, map[string]float64{"ital": 0.5}, fontfind.SlantItalic, fontfind.SlantUnknown, []fontfind.AxisCoordinate{{Tag: "ital", Value: 0.5}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := families("Example")
			r.Slants = []fontfind.Slant{tc.wanted}
			face := fontfind.FaceInfo{Actual: fontfind.Attributes{Family: "Example", Slant: fontfind.SlantUpright}, Axes: tc.axes}
			a, coords, ok, err := matching.InstanceCoordinates(r, face, tc.explicit)
			if err != nil || !ok || a.Slant != tc.actual || !reflect.DeepEqual(coords, tc.coords) {
				t.Fatal(a, coords, ok, err)
			}
		})
	}
}

func TestPreparationRankingAndIsolation(t *testing.T) {
	r := families("Example")
	static := entry("z.ttf", "Example", 400)
	extracted := entry("a.ttc", "Example", 400)
	extracted.Preparation = &fontfind.PreparationPlan{FaceIndex: 2, SourceDigest: strings.Repeat("a", 64)}
	variable := entry("a.ttf", "Example", 400)
	variable.Preparation = &fontfind.PreparationPlan{SourceDigest: strings.Repeat("b", 64), Axes: []fontfind.AxisCoordinate{{Tag: "wght", Value: 400}}}
	assertSelection(t, r, []matching.Entry{variable, extracted, static}, "z.ttf", matching.High)
	assertSelection(t, r, []matching.Entry{variable, extracted}, "a.ttc", matching.High)
	static.SourceOrder = 1
	assertSelection(t, r, []matching.Entry{static, variable}, "a.ttf", matching.High)
	a, b := extracted, extracted
	copy := *a.Preparation
	copy.FaceIndex = 1
	a.Preparation = &copy
	got, err := matching.Match(context.Background(), r, []matching.Entry{b, a})
	if err != nil || got.Preparation.FaceIndex != 1 {
		t.Fatal(got, err)
	}
	got, err = matching.Match(nil, r, []matching.Entry{variable})
	if err != nil {
		t.Fatal(err)
	}
	got.Preparation.Axes[0].Value = 999
	if variable.Preparation.Axes[0].Value != 400 {
		t.Fatal("result aliases input plan")
	}
	_, err = matching.Match(nil, r, []matching.Entry{variable, variable})
	if !errors.Is(err, fontfind.ErrAmbiguous) {
		t.Fatal("tied plans", err)
	}
}
