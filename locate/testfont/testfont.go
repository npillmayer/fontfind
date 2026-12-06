package testfont

import (
	"embed"
	"errors"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate"
	"github.com/npillmayer/schuko/tracing"
	"golang.org/x/image/font"
)

// tracer writes to trace with key 'testfont'
func tracer() tracing.Trace {
	return tracing.Select("testfont")
}

// Find creates a legacy fixture locator over files directly in the embedded
// "testdata" directory. It matches filename, style and weight heuristically.
// If no filename matches, it returns the last non-directory entry; an empty
// directory is an error. It supplies no verified match metadata. Use a fixture
// directory containing only fonts, and check the returned name when testing lookup.
func Find(testdata embed.FS) locate.FontLocator {
	return func(descr fontfind.Descriptor) (fontfind.ScalableFont, error) {
		pattern := descr.Pattern
		style := descr.Style
		weight := descr.Weight
		return findTestFont(testdata, pattern, style, weight)
	}
}

// findTestFont looks up a matching embedded fixture, retaining the last file
// visited as a fallback when no filename matches.
func findTestFont(testdata embed.FS, pattern string, style font.Style, weight font.Weight) (
	fontfind.ScalableFont, error) {
	//
	fontDir, err := testdata.ReadDir("testdata")
	if err != nil {
		return fontfind.NullFont, err
	}
	var fname string // path to embedded font, if any
	for _, f := range fontDir {
		if f.IsDir() {
			continue
		}
		if fontfind.Matches(f.Name(), pattern, style, weight) {
			tracer().Debugf("found embedded font file %s", f.Name())
			fname = f.Name()
			break
		}
		fname = f.Name()
	}
	var sFont fontfind.ScalableFont
	if fname == "" {
		return fontfind.NullFont, errors.New("font not found")
	}
	// font is packaged embedded font from testdata directory
	sFont.Name = fname
	sFont.Style = style
	sFont.Weight = weight
	path := "testdata/" + fname
	sFont.SetFSWithProvenance(testdata, path, fontfind.Provenance{
		Provider: fontfind.ProviderTest, Source: fontfind.SourceEmbedded, Origin: path,
	})
	return sFont, nil
}
