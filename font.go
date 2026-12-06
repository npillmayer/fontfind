/*
Package fontfind provides font resources, static font snapshots, managed caching
and explicit preparation of collection faces and variable fonts.

A ScalableFont binds a resource to an fs.FS. Its Path is filesystem-relative;
LocalPath is available only when the filesystem explicitly supplies an OS path.
ReadFontData reads raw source bytes. Obtain validates a supported standalone
static font and owns a snapshot; ObtainedFont.Bytes returns a copy and
ObtainedFont.Export publishes a new local file without overwriting an existing one.

For ordered catalog matching, use the matching and locate/systemfont packages.
For gathering fonts into a project and writing a TySE mapping, use collection.
Catalog refresh, downloads and external preparation helpers require explicit
calls or options. The module has no cgo dependency.

# Matching APIs

Request describes an exact literal family, numeric OpenType/CSS weight and slant
for strict lookup. Descriptor is the legacy best-effort request and uses
x/image/font style and weight enums. The matching package has a separate Request
with ordered preferences and HIGH, MODERATE, LOW or NONE confidence.

# Font preparation

A family is a design name such as Helvetica; a collection is a file containing
multiple faces, possibly from different families. InspectFont reports faces and
variation axes from one resource. Prepare extracts static collection faces in Go
and uses an explicitly configured FontToolsBackend for TrueType variations.
Ordinary Obtain and strict lookup require supported standalone static fonts.

# License

Governed by a 3-Clause BSD license. License file may be found in the root
folder of this module.

Copyright © Norbert Pillmayer <norbert@pillmayer.com>
*/
package fontfind

import (
	"embed"
	"errors"
	"io/fs"

	"github.com/npillmayer/schuko/tracing"
	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// tracer writes to trace with key 'tyse.font'
func tracer() tracing.Trace {
	return tracing.Select("tyse.font")
}

// Legacy style aliases use golang.org/x/image/font values. Numeric catalog
// matching and strict requests use Slant instead.
const (
	StyleNormal = font.StyleNormal
	StyleItalic = font.StyleItalic
)

// Legacy weight aliases are enums, not OpenType/CSS numeric weights. Use values
// such as 400 or 700 in Request.Weight and matching.WeightPreference.Value.
const (
	WeightLight    = font.WeightLight
	WeightNormal   = font.WeightNormal
	WeightSemiBold = font.WeightSemiBold
	WeightBold     = font.WeightBold
)

// Descriptor is a legacy best-effort request. Providers interpret Pattern;
// Style and Weight use x/image/font enums. Use Request for exact catalog lookup,
// or matching.Request for ordered family, weight and slant preferences.
type Descriptor struct {
	Pattern string
	Style   font.Style
	Weight  font.Weight
}

// ScalableFont binds a selected resource to its filesystem and provenance.
// It may refer to a standalone font, collection, variable font or remote catalog
// entry; binding it does not read or validate bytes. The zero value is unresolved.
// Do not mutate it while other goroutines read it.
type ScalableFont struct {
	// Name is the provider's display name, not verified family metadata.
	Name string
	// Style and Weight are legacy enums. Match().Actual carries strict catalog
	// metadata; matching.Result.Actual carries ordered-matching metadata.
	Style      font.Style
	Weight     font.Weight
	fileSystem fs.FS
	path       string
	provenance Provenance
	localPath  string
	match      MatchInfo
}

// SetFS sets file-system and path for loading font bytes, clearing previous
// provider information. A local path is retained only via LocalPathFS.
func (f *ScalableFont) SetFS(fsys fs.FS, path string) {
	f.SetFSWithProvenance(fsys, path, Provenance{})
}

// Path returns the path of the font file inside the configured file-system.
func (f *ScalableFont) Path() string {
	return f.path
}

// ReadFontData reads raw bytes through the retained filesystem on every call.
// It neither validates font support nor pins contents. Remote Google catalog
// resources require explicit googlefont.Obtain and cannot be read directly.
func (f *ScalableFont) ReadFontData() ([]byte, error) {
	if f.fileSystem == nil {
		return nil, errors.New("no file system to read from")
	}
	if f.path == "" {
		return nil, errors.New("path not set")
	}
	return fs.ReadFile(f.fileSystem, f.path)
}

// NullFont is the zero-value marker used when no scalable font could be resolved.
var NullFont = ScalableFont{}

//go:embed locate/fallbackfont/packaged/Go-Regular.otf
var fallbackFS embed.FS

// FallbackFont returns the default packaged fallback font.
func FallbackFont() ScalableFont {
	f := ScalableFont{
		Name:   "Go-Regular.otf",
		Style:  font.StyleNormal,
		Weight: font.WeightNormal,
	}
	path := "locate/fallbackfont/packaged/Go-Regular.otf"
	f.SetFSWithProvenance(fallbackFS, path, Provenance{Provider: ProviderFallback, Origin: path})
	return f
}

// PtIn approximates 72.27 printer's points per inch in 26.6 fixed-point form.
var PtIn fixed.Int26_6 = fixed.I(72) + fixed.I(27)/100

// PpEm converts a point size and dots-per-inch resolution to pixels per em.
// The result uses 26.6 fixed-point units and the printer-point scale in PtIn.
func PpEm(ptSize fixed.Int26_6, dpi float32) fixed.Int26_6 {
	_dpi := fixed.Int26_6(dpi * 64)
	return _dpi * (ptSize / PtIn)
}

// RasterCoords converts u font units to 26.6 fixed-point pixel coordinates for
// sfont at ptSize printer points and the supplied dots-per-inch resolution.
func RasterCoords(u sfnt.Units, sfont *sfnt.Font, ptSize fixed.Int26_6, dpi float32) fixed.Int26_6 {
	_ppem := PpEm(ptSize, dpi)
	uem := sfont.UnitsPerEm()
	_uem := fixed.I(int(uem))
	_u := fixed.I(int(u)) * _ppem / _uem
	return _u
}
