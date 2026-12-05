package fontfind

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/text/unicode/norm"
)

// Slant describes an actual design, independently of weight. Its zero value is unknown.
type Slant string

const (
	SlantUnknown Slant = ""
	SlantUpright Slant = "upright"
	SlantItalic  Slant = "italic"
	SlantOblique Slant = "oblique"
)

// Request asks for a literal family and an exact OpenType/CSS weight (1..1000).
// Weight is numeric, not an x/image/font.Weight enum. No fields are defaulted.
type Request struct {
	Family string
	Weight float64
	Slant  Slant
}

// Attributes describes the selected face. Empty family, zero weight, and empty
// slant mean unknown; these fields must never be filled from the request.
type Attributes struct {
	Family string
	Weight float64
	Slant  Slant
}

// MatchQuality distinguishes metadata verification from successful byte lookup.
type MatchQuality string

const (
	MatchUnverified    MatchQuality = "" // also the zero value and directory fallback
	MatchExact         MatchQuality = "exact"
	MatchApproximation MatchQuality = "approximation"
	MatchAmbiguous     MatchQuality = "ambiguous"
)

// MetadataEvidence identifies the authority for the selected attributes.
type MetadataEvidence string

const (
	EvidenceFontconfig MetadataEvidence = "fontconfig-catalog"
	EvidenceMacOS      MetadataEvidence = "macos-catalog-and-font"
	EvidenceWindows    MetadataEvidence = "windows-wpf-catalog"
)

// MatchInfo separates the request from selected attributes. Catalog evidence
// does not promise freshness, byte validation, or a pinned font version.
type MatchInfo struct {
	Requested Request
	Actual    Attributes
	Quality   MatchQuality
	Evidence  MetadataEvidence
}

// Match returns a copy of the selection metadata without I/O.
func (f *ScalableFont) Match() MatchInfo { return f.match }

// SetMatch attaches provider-supplied selection metadata to the current resource.
// Replacing the resource with SetFS or SetFSWithProvenance clears it.
func (f *ScalableFont) SetMatch(info MatchInfo) { f.match = info }

// IsExact checks both verification and the selected attributes, not just a label.
func (m MatchInfo) IsExact(r Request) bool {
	return r.Validate() == nil && m.Quality == MatchExact &&
		(m.Evidence == EvidenceFontconfig || m.Evidence == EvidenceMacOS || m.Evidence == EvidenceWindows) &&
		SameFamily(m.Actual.Family, r.Family) && m.Actual.Weight == r.Weight && m.Actual.Slant == r.Slant
}

// SameFamily compares literal names after NFC normalization, Unicode whitespace
// collapsing and Unicode case folding. It does not interpret regex punctuation.
func SameFamily(a, b string) bool {
	normalize := func(s string) string { return norm.NFC.String(strings.Join(strings.Fields(s), " ")) }
	return strings.EqualFold(normalize(a), normalize(b))
}

// Validate rejects incomplete requests rather than guessing defaults.
func (r Request) Validate() error {
	if strings.TrimSpace(r.Family) == "" || math.IsNaN(r.Weight) || math.IsInf(r.Weight, 0) || r.Weight < 1 || r.Weight > 1000 {
		return fmt.Errorf("%w: family and numeric weight 1..1000 are required", ErrInvalidRequest)
	}
	if r.Slant != SlantUpright && r.Slant != SlantItalic && r.Slant != SlantOblique {
		return fmt.Errorf("%w: explicit upright, italic or oblique slant required", ErrInvalidRequest)
	}
	return nil
}

// WeightLabel derives a display label from a numeric weight. It uses the nearest
// hundred (ties toward heavier), without changing the authoritative numeric value.
// Unknown or invalid weights have no label.
func WeightLabel(weight float64) string {
	if math.IsNaN(weight) || weight < 1 || weight > 1000 {
		return ""
	}
	labels := [...]string{"thin", "extra-light", "light", "regular", "medium", "semibold", "bold", "extra-bold", "black", "extra-black"}
	i := max(1, int(math.Floor((weight+50)/100)))
	return labels[i-1]
}

// UnknownStyle and UnknownWeight are used in legacy system-font fields when
// selected metadata is unknown or cannot be represented by the legacy enum.
// Use Match().Actual for authoritative numeric metadata.
const (
	UnknownStyle  font.Style  = -1
	UnknownWeight font.Weight = -128
)

var (
	ErrNotFound       = errors.New("font not found")
	ErrUnverified     = errors.New("font metadata is unverified")
	ErrAmbiguous      = errors.New("ambiguous font selection")
	ErrUnsupported    = errors.New("unsupported font selection")
	ErrInvalidCatalog = errors.New("invalid font catalog")
	ErrInvalidFont    = errors.New("invalid font metadata")
	ErrInvalidRequest = errors.New("invalid font request")
)

// LookupError preserves provider context and the underlying cause for errors.Is
// and errors.As, including filesystem errors and context cancellation.
type LookupError struct {
	Provider Provider
	Op       string
	Path     string
	Err      error
}

func (e *LookupError) Error() string {
	return fmt.Sprintf("%s %s %q: %v", e.Provider, e.Op, e.Path, e.Err)
}

func (e *LookupError) Unwrap() error { return e.Err }
