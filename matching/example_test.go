package matching_test

import (
	"context"
	"fmt"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

func ExampleMatch() {
	// This supplied entry describes the packaged static Go Regular font.
	entries := []matching.Entry{{
		Font:     fontfind.FallbackFont(),
		Actual:   fontfind.Attributes{Family: "Go", Weight: 400, Slant: fontfind.SlantUpright},
		Generics: []string{"sans-serif"},
	}}
	request := matching.Request{
		Families: []matching.FamilyPreference{{Name: "Helvetica"}, {Name: "sans-serif"}},
		Weights:  []matching.WeightPreference{{Value: 400}, {Label: "semi"}},
		Slants:   []fontfind.Slant{fontfind.SlantUpright},
	}
	result, err := matching.Match(context.Background(), request, entries)
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(result.Actual.Family, result.Actual.Weight, result.Confidence)
	// Output: Go 400 MODERATE
}
