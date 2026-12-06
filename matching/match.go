// Package matching selects a concrete font from supplied catalog entries using
// ordered preferences. It performs no IO and is independent of the legacy and
// strict fontfind resolvers.
//
// Match accepts caller-supplied Entry values and returns a Result with actual
// metadata, confidence and an explanation. Named families try exact and then
// substring matches within each preference. Numeric weights match exactly;
// labels select equivalence buckets. Generic-family membership must be supplied
// by the caller. Unknown attributes stay unknown and can produce Low confidence.
//
// The caller admits supported resources or inspected preparation plans before
// matching. A successful selection does not promise that later byte reads or
// preparation will succeed. Use locate/systemfont for saved-catalog adapters.
package matching

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/npillmayer/fontfind"
	"golang.org/x/text/unicode/norm"
)

// Confidence describes satisfaction of a request, independently of readability
// or preparation support. It is not fontfind.MatchQuality or MatchConfidence.
type Confidence string

const (
	// None means no candidate satisfies the supplied preferences.
	None Confidence = "NONE"
	// Low means a selected candidate has unknown metadata needed by the request.
	Low Confidence = "LOW"
	// Moderate means known metadata matches a later preference or a family substring.
	Moderate Confidence = "MODERATE"
	// High means known metadata satisfies the first choice of every constrained
	// criterion, including weight buckets and known generic-family memberships.
	High Confidence = "HIGH"
)

// FamilyPreference is a named family or a reserved generic keyword (serif,
// sans-serif, monospace; "sans serif" is an alias). Literal forces a keyword to
// be interpreted as a family name. Named families try exact then substring matches.
type FamilyPreference struct {
	Name    string
	Literal bool
}

// WeightPreference specifies exactly one numeric Value or bucket Label.
// Values are finite numbers in 1..1000. Labels use fontfind.WeightLabel's
// documented buckets, accept case/space/hyphen variations, and include
// normal=regular and semi=semibold.
type WeightPreference struct {
	Value float64
	Label string
}

// Request contains ordered preferences. An omitted criterion is unrestricted;
// at least one criterion is required. Slants must be explicit fontfind values.
// Stretch, variation axes and descriptor-file decoding are not implemented here.
type Request struct {
	Families []FamilyPreference
	Weights  []WeightPreference
	Slants   []fontfind.Slant
}

// Validate checks preferences without IO or catalog access.
func (r Request) Validate() error {
	_, err := compile(r)
	return err
}

// Entry is a caller-supplied catalog record for a supported static resource or
// an inspected preparation plan. Admission/support checks belong to the caller.
// Actual is authoritative; legacy Font.Name/Style/Weight do not supply metadata.
// Empty Actual fields mean unknown. Invalid nonempty metadata is an error.
// Aliases are additional catalog family names, not substitute families.
// Generics is the complete list of known generic memberships: nil means unknown,
// an empty non-nil slice means none, and memberships may overlap.
// SourceOrder is the configured source priority (nonnegative, lower first).
// The resource remains bound to its existing filesystem and provenance.
type Entry struct {
	Font        fontfind.ScalableFont
	Actual      fontfind.Attributes
	Aliases     []string
	Generics    []string
	SourceOrder int
	// Preparation is optional for an inspected collection face or variable
	// design. Actual then describes the planned concrete coordinates.
	Preparation *fontfind.PreparationPlan
}

// Result contains a selection, its actual metadata and the reason it was chosen.
// None with nil error means no candidate satisfies the supplied choices.
// Font retains the resource and provenance but has no strict MatchInfo attached.
// Use Actual and Confidence for this operation; ReadFontData may fail separately.
type Result struct {
	Font        fontfind.ScalableFont
	Actual      fontfind.Attributes
	Confidence  Confidence
	Explanation string
	Preparation *fontfind.PreparationPlan
}

type familyChoice struct {
	name, generic string
}

type weightChoice struct {
	value, nominal float64
	label          string
}

func (w weightChoice) contains(value float64) bool {
	// Compare interval boundaries directly: adding 50 before rounding can push
	// a fractional value immediately below a midpoint into the heavier bucket.
	// Entry validation already limits values to 1..1000.
	return (w.nominal == 100 || value >= w.nominal-50) && value < w.nominal+50
}

type preferences struct {
	families []familyChoice
	weights  []weightChoice
	slants   []fontfind.Slant
}

// Match ranks supplied entries without reading, downloading or inspecting fonts.
// It never mutates the request or entries. Callers must not modify them during a
// call. Known matches precede uncertain ones, then family preference/match tier,
// slant preference, weight preference, distance to bucket center, SourceOrder,
// preparation cost (ordinary static, extraction, instancing), normalized actual
// family, resource path, origin and face index determine the selection.
// Provenance.Origin disambiguates equal filesystem-relative paths. If distinct
// rows remain tied on all keys, ErrAmbiguous is returned instead of using row order.
// Invalid requests/entries wrap ErrInvalidRequest/ErrInvalidCatalog. All error
// results have None confidence and no selected resource. A nil ctx is allowed.
// No catalog loading or byte-level support validation is performed: admission of
// supported resources/plans and catalog IO errors belong to the caller.
func Match(ctx context.Context, request Request, entries []Entry) (Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	none := Result{Confidence: None}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	p, err := compile(request)
	if err != nil {
		return none, err
	}
	bestIndex := -1
	var best ranked
	tied := false
	for i, entry := range entries {
		if err := ctx.Err(); err != nil {
			return none, err
		}
		if err := validateEntry(entry); err != nil {
			return none, err
		}
		r, ok := p.rank(entry)
		if !ok {
			continue
		}
		if bestIndex < 0 || r.less(best) {
			bestIndex, best, tied = i, r, false
		} else if !best.less(r) {
			tied = true
		}
	}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if bestIndex < 0 {
		none.Explanation = "No candidate satisfies the listed preferences."
		return none, nil
	}
	if tied {
		return none, fmt.Errorf("%w: indistinguishable entries for source %d, family %q, path %q, origin %q",
			fontfind.ErrAmbiguous, best.source, best.familyKey, best.path, best.origin)
	}
	entry := entries[bestIndex]
	confidence := High
	if best.uncertain {
		confidence = Low
	} else if best.family > 0 || best.substring > 0 || best.slant > 0 || best.weight > 0 {
		confidence = Moderate
	}
	// Broad matching must not publish stale strict acceptance from an input font.
	f := entry.Font
	f.SetMatch(fontfind.MatchInfo{})
	var plan *fontfind.PreparationPlan
	if entry.Preparation != nil {
		copy := *entry.Preparation
		copy.Axes = append([]fontfind.AxisCoordinate{}, copy.Axes...)
		plan = &copy
	}
	return Result{Font: f, Actual: entry.Actual, Confidence: confidence,
		Preparation: plan, Explanation: strings.Join(best.reasons, "; ") + "."}, nil
}

func compile(r Request) (preferences, error) {
	var p preferences
	invalid := func(message string) (preferences, error) {
		return p, fmt.Errorf("%w: %s", fontfind.ErrInvalidRequest, message)
	}
	if len(r.Families)+len(r.Weights)+len(r.Slants) == 0 {
		return invalid("at least one criterion is required")
	}
	for _, family := range r.Families {
		name := normalizedName(family.Name)
		if name == "" {
			return invalid("family preference must not be empty")
		}
		f := familyChoice{name: name}
		if !family.Literal {
			f.generic = genericName(family.Name)
		}
		p.families = append(p.families, f)
	}
	for _, weight := range r.Weights {
		if weight.Label != "" {
			label, nominal := weightLabel(weight.Label)
			if weight.Value != 0 || label == "" {
				return invalid("weight preference needs one valid number or bucket label")
			}
			p.weights = append(p.weights, weightChoice{label: label, nominal: nominal})
		} else {
			if !validWeight(weight.Value) {
				return invalid("numeric weight must be finite and in 1..1000")
			}
			p.weights = append(p.weights, weightChoice{value: weight.Value})
		}
	}
	for _, slant := range r.Slants {
		if !validSlant(slant) {
			return invalid("slant preference must be upright, italic or oblique")
		}
		p.slants = append(p.slants, slant)
	}
	return p, nil
}

func validateEntry(e Entry) error {
	invalid := func(message string) error {
		return fmt.Errorf("%w: resource %q: %s", fontfind.ErrInvalidCatalog, e.Font.Path(), message)
	}
	if e.Font.Path() == "" {
		return invalid("missing resource path")
	}
	if e.SourceOrder < 0 {
		return invalid("negative source order")
	}
	if e.Preparation != nil {
		if err := e.Preparation.Validate(); err != nil {
			return invalid(err.Error())
		}
	}
	if e.Actual.Weight != 0 && !validWeight(e.Actual.Weight) {
		return invalid("weight must be unknown (0) or finite and in 1..1000")
	}
	if e.Actual.Slant != fontfind.SlantUnknown && !validSlant(e.Actual.Slant) {
		return invalid("invalid slant")
	}
	for _, alias := range e.Aliases {
		if normalizedName(alias) == "" {
			return invalid("empty family alias")
		}
	}
	for _, generic := range e.Generics {
		if genericName(generic) == "" {
			return invalid("invalid generic membership")
		}
	}
	return nil
}

func validWeight(w float64) bool { return !math.IsNaN(w) && w >= 1 && w <= 1000 }

func validSlant(s fontfind.Slant) bool {
	return s == fontfind.SlantUpright || s == fontfind.SlantItalic || s == fontfind.SlantOblique
}

// Use the same simple Unicode case equivalence as fontfind.SameFamily, including
// final sigma and Kelvin sign. Lowercasing alone would miss equivalent substrings.
func normalizedName(name string) string {
	name = norm.NFC.String(strings.Join(strings.Fields(name), " "))
	return strings.Map(func(r rune) rune {
		minimum := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			if next < minimum {
				minimum = next
			}
		}
		return minimum
	}, name)
}

func genericName(name string) string {
	switch strings.ToLower(strings.Join(strings.Fields(name), " ")) {
	case "serif":
		return "serif"
	case "sans-serif", "sans serif":
		return "sans-serif"
	case "monospace":
		return "monospace"
	}
	return ""
}

func weightLabel(name string) (string, float64) {
	name = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == '-' {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
	switch name {
	case "normal":
		name = "regular"
	case "semi":
		name = "semibold"
	}
	for i, label := range []string{"thin", "extra-light", "light", "regular", "medium", "semibold", "bold", "extra-bold", "black", "extra-black"} {
		if name == strings.ReplaceAll(label, "-", "") {
			return label, float64((i + 1) * 100)
		}
	}
	return "", 0
}

type ranked struct {
	uncertain                        bool
	family, substring, slant, weight int
	distance                         float64
	source                           int
	preparation, face                int
	familyKey, path, origin          string
	reasons                          []string
}

func (a ranked) less(b ranked) bool {
	if a.uncertain != b.uncertain {
		return !a.uncertain
	}
	for _, pair := range [][2]int{{a.family, b.family}, {a.substring, b.substring}, {a.slant, b.slant}, {a.weight, b.weight}} {
		if pair[0] != pair[1] {
			return pair[0] < pair[1]
		}
	}
	if a.distance != b.distance {
		return a.distance < b.distance
	}
	if a.source != b.source {
		return a.source < b.source
	}
	if a.preparation != b.preparation {
		return a.preparation < b.preparation
	}
	for _, pair := range [][2]string{{a.familyKey, b.familyKey}, {a.path, b.path}, {a.origin, b.origin}} {
		if pair[0] != pair[1] {
			return pair[0] < pair[1]
		}
	}
	if a.face != b.face {
		return a.face < b.face
	}
	return false
}

func (p preferences) rank(e Entry) (ranked, bool) {
	r := ranked{source: e.SourceOrder, familyKey: normalizedName(e.Actual.Family),
		path: e.Font.Path(), origin: e.Font.Provenance().Origin}
	if e.Preparation != nil {
		r.preparation, r.face = 1, e.Preparation.FaceIndex
		if len(e.Preparation.Axes) > 0 {
			r.preparation = 2
		}
		r.reasons = append(r.reasons, fmt.Sprintf("preparation required for face %d", r.face))
	}
	if len(p.families) > 0 {
		family, substring, unknown, reason, ok := p.matchFamily(e)
		if !ok {
			return r, false
		}
		r.family, r.substring, r.uncertain = family, substring, unknown
		r.reasons = append(r.reasons, reason)
	}
	if len(p.slants) > 0 {
		if e.Actual.Slant == fontfind.SlantUnknown {
			r.uncertain = true
			r.reasons = append(r.reasons, "slant unknown")
		} else {
			found := false
			for i, slant := range p.slants {
				if slant == e.Actual.Slant {
					r.slant, found = i, true
					r.reasons = append(r.reasons, fmt.Sprintf("slant %s matches preference %d", slant, i+1))
					break
				}
			}
			if !found {
				return r, false
			}
		}
	}
	if len(p.weights) > 0 {
		if e.Actual.Weight == 0 {
			r.uncertain = true
			r.reasons = append(r.reasons, "weight unknown")
		} else {
			found := false
			for i, weight := range p.weights {
				if weight.label == "" && weight.value == e.Actual.Weight {
					r.weight, found = i, true
					r.reasons = append(r.reasons, fmt.Sprintf("weight %g matches numeric preference %d", e.Actual.Weight, i+1))
				} else if weight.label != "" && weight.contains(e.Actual.Weight) {
					r.weight, r.distance, found = i, math.Abs(e.Actual.Weight-weight.nominal), true
					r.reasons = append(r.reasons, fmt.Sprintf("weight %g matches %s bucket at preference %d", e.Actual.Weight, weight.label, i+1))
				}
				if found {
					break
				}
			}
			if !found {
				return r, false
			}
		}
	}
	return r, true
}

func (p preferences) matchFamily(e Entry) (index, substring int, unknown bool, reason string, ok bool) {
	names := make([]string, 0, len(e.Aliases)+1)
	if name := normalizedName(e.Actual.Family); name != "" {
		names = append(names, name)
	}
	for _, alias := range e.Aliases {
		names = append(names, normalizedName(alias))
	}
	firstUnknown := -1
	for i, family := range p.families {
		if family.generic != "" {
			for _, generic := range e.Generics {
				if genericName(generic) == family.generic {
					return i, 0, false, fmt.Sprintf("generic %s matches family preference %d", family.generic, i+1), true
				}
			}
			if e.Generics == nil && firstUnknown < 0 {
				firstUnknown = i
			}
			continue
		}
		for _, name := range names {
			if name == family.name {
				return i, 0, false, fmt.Sprintf("family matches preference %d exactly", i+1), true
			}
		}
		for _, name := range names {
			if strings.Contains(name, family.name) {
				return i, 1, false, fmt.Sprintf("family matches preference %d by substring", i+1), true
			}
		}
		if len(names) == 0 && firstUnknown < 0 {
			firstUnknown = i
		}
	}
	if firstUnknown >= 0 {
		reason := "family name unknown"
		if p.families[firstUnknown].generic != "" {
			reason = "generic family classification unknown"
		}
		return firstUnknown, 0, true, reason, true
	}
	return 0, 0, false, "", false
}
