package systemfont

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/fontregistry"
	"github.com/npillmayer/fontfind/locate"
	"golang.org/x/image/font"
)

func TestCatalogPrecedenceAndFailures(t *testing.T) {
	face := faceFixture{"/fonts/Mac.ttf", "Mac", 400, fontfind.SlantUpright}
	for _, tc := range []struct {
		name, fc       string
		readErr, cause error
	}{
		{"absent", "", nil, nil},
		{"present no match", fontconfigHeader + "\n", nil, fontfind.ErrNotFound},
		{"legacy", "/fonts/Legacy.ttf: Mac:style=Regular\n", nil, fontfind.ErrUnverified},
		{"malformed", "broken catalog", nil, fontfind.ErrInvalidCatalog},
		{"unreadable", "", fs.ErrPermission, fs.ErrPermission},
		{"canceled read", "", context.Canceled, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := catalogFixture(fontfind.ProviderMacOS, face)
			if tc.fc != "" {
				h.config.fsys.(fstest.MapFS)["fontconfig/fontlist.txt"] = &fstest.MapFile{Data: []byte(tc.fc)}
			}
			if tc.readErr != nil {
				h.config.errs["fontconfig/fontlist.txt"] = tc.readErr
			}
			f, err := FindStrict("app", h)(nil, fontfind.Request{Family: face.family, Weight: 400, Slant: face.slant})
			if !errors.Is(err, tc.cause) {
				t.Fatalf("precedence error %v, want %v", err, tc.cause)
			}
			if tc.cause == nil {
				if f.Provenance().Provider != fontfind.ProviderMacOS {
					t.Fatal("macOS not selected after absent fontconfig")
				}
			} else if h.config.count("macos/fonts.json") != 0 || h.reads(face.file) != 0 {
				t.Fatal("catalog failure silently switched provider")
			}
		})
	}
}

func TestStrictCannotSucceedThroughDirectoryFallback(t *testing.T) {
	file := filepath.Join(t.TempDir(), "Exact Filename.ttf")
	if err := os.WriteFile(file, []byte("host discovery bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	r := fontfind.Request{Family: file, Weight: 700, Slant: fontfind.SlantItalic}
	for _, tc := range []struct {
		name           string
		data           []byte
		present        bool
		readErr, cause error
	}{
		{"missing", nil, false, nil, fontfind.ErrNotFound},
		{"no match", []byte(fontconfigHeader + "\n"), true, nil, fontfind.ErrNotFound},
		{"invalid", []byte("not a catalog"), true, nil, fontfind.ErrInvalidCatalog},
		{"unreadable", nil, true, fs.ErrPermission, fs.ErrPermission},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newCatalogIO(fontfind.ProviderFontconfig, tc.data)
			if !tc.present {
				delete(h.config.fsys.(fstest.MapFS), "fontconfig/fontlist.txt")
			}
			if tc.readErr != nil {
				h.config.errs["fontconfig/fontlist.txt"] = tc.readErr
			}
			h.add(file, []byte("selected virtual bytes"))
			for range 2 {
				f, err := FindStrict("app", h)(nil, r)
				if !errors.Is(err, tc.cause) || f.Path() != "" || f.Match().Quality == fontfind.MatchExact {
					t.Fatalf("directory repaired strict failure: %+v, %v", f.Match(), err)
				}
			}
			if h.reads(file) != 0 {
				t.Fatal("strict failure read fallback")
			}
			if tc.present {
				return
			}
			// The same host existing-path result remains available to best effort.
			lookup := Find("app", h)
			pipeline := locate.NewResolverPipeline(fontregistry.New(), func(_ context.Context, d fontfind.Descriptor) (fontfind.ScalableFont, error) { return lookup(d) })
			for range 2 {
				f, err := pipeline.Resolve(nil, fontfind.Descriptor{Pattern: file, Weight: font.WeightBold, Style: font.StyleItalic}).Font()
				if err != nil || f.Match().Quality != fontfind.MatchUnverified || f.Match().Actual != (fontfind.Attributes{}) {
					t.Fatalf("directory invented metadata: %+v, %v", f.Match(), err)
				}
				if f.Style != fontfind.UnknownStyle || f.Weight != fontfind.UnknownWeight || f.Name != filepath.Base(file) {
					t.Fatalf("legacy fields repeated request: %+v", f)
				}
				if f.Provenance().Provider != fontfind.ProviderDirectory {
					t.Fatal("lost directory provenance")
				}
				if data, err := f.ReadFontData(); err != nil || string(data) != "selected virtual bytes" {
					t.Fatalf("directory changed byte source: %q, %v", data, err)
				}
			}
		})
	}
}

func TestCatalogMalformedAndUnsupported(t *testing.T) {
	r := fontfind.Request{Family: "Requested", Weight: 400, Slant: fontfind.SlantUpright}
	for _, tc := range []struct {
		name     string
		provider fontfind.Provider
		data     string
		cause    error
	}{
		{"unsupported fc version", fontfind.ProviderFontconfig, "fontfind-fontconfig-v2\n", fontfind.ErrInvalidCatalog},
		{"incomplete row", fontfind.ProviderFontconfig, fontconfigHeader + "\nonly one field", fontfind.ErrInvalidCatalog},
		{"bad escaping", fontfind.ProviderFontconfig, fontconfigHeader + "\n/fonts/\\z.ttf\tRequested\t80\t0\t0\tFalse\n", fontfind.ErrInvalidCatalog},
		{"fc TTC", fontfind.ProviderFontconfig, fontconfigHeader + "\n/fonts/Face.ttc\tRequested\t80\t0\t0\tFalse\n", fontfind.ErrUnsupported},
		{"fc face index", fontfind.ProviderFontconfig, fontconfigHeader + "\n/fonts/Face.ttf\tRequested\t80\t0\t1\tFalse\n", fontfind.ErrUnsupported},
		{"fc variable", fontfind.ProviderFontconfig, fontconfigHeader + "\n/fonts/Face.ttf\tRequested\t80\t0\t0\tTrue\n", fontfind.ErrUnsupported},
		{"mac missing root", fontfind.ProviderMacOS, `{}`, fontfind.ErrInvalidCatalog},
		{"mac malformed", fontfind.ProviderMacOS, `{"SPFontsDataType": [`, fontfind.ErrInvalidCatalog},
		{"mac wrong status type", fontfind.ProviderMacOS, `{"SPFontsDataType":[{"enabled":true}]}`, fontfind.ErrInvalidCatalog},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := FindStrict("app", newCatalogIO(tc.provider, []byte(tc.data)))(nil, r)
			if !errors.Is(err, tc.cause) {
				t.Fatalf("error %v, want %v", err, tc.cause)
			}
		})
	}
	// FC catalog evidence needs no independent font-byte validation.
	h := newCatalogIO(fontfind.ProviderFontconfig, []byte(fontconfigHeader+"\n/fonts/Face.ttf\tRequested\t80\t0\t0\tFalse\n"))
	h.add("/fonts/Face.ttf", []byte("not an SFNT"))
	f, err := FindStrict("app", h)(nil, r)
	if err != nil || !f.Match().IsExact(r) || h.reads("/fonts/Face.ttf") != 0 {
		t.Fatalf("catalog was not trusted: %v", err)
	}
	if data, err := f.ReadFontData(); err != nil || string(data) != "not an SFNT" {
		t.Fatalf("catalog resource changed: %q %v", data, err)
	}
}

func TestFontconfigConflictingSameFileAndEscapedNames(t *testing.T) {
	face := faceFixture{`/fonts/Quoted "Family".ttf`, `A "Quoted" Family`, 400, fontfind.SlantUpright}
	h := catalogFixture(fontfind.ProviderFontconfig, face)
	r := fontfind.Request{Family: face.family, Weight: 400, Slant: face.slant}
	f, err := FindStrict("app", h)(nil, r)
	if err != nil || f.Provenance().Origin != face.file {
		t.Fatalf("escaped names changed: %+v, %v", f.Provenance(), err)
	}
	other := face
	other.weight = 700
	h = catalogFixture(fontfind.ProviderFontconfig, face, other)
	_, err = FindStrict("app", h)(nil, r)
	if !errors.Is(err, fontfind.ErrAmbiguous) {
		t.Fatalf("conflicting file metadata selected: %v", err)
	}
	// Malformed long lines must not be silently treated as an empty catalog.
	_, err = parseFontconfig([]byte(fontconfigHeader + "\n" + strings.Repeat("x", 1024*1024+1)))
	if !errors.Is(err, fontfind.ErrInvalidCatalog) {
		t.Fatalf("scanner failure lost: %v", err)
	}
}

func TestLegacyConflictingRecordsAreOrderIndependent(t *testing.T) {
	regular := "/fonts/Shared.ttf: Legacy:style=Regular\n"
	bold := "/fonts/Shared.ttf: Legacy:style=Bold\n"
	var previous string
	for _, data := range []string{regular + bold, bold + regular} {
		h := newCatalogIO(fontfind.ProviderFontconfig, []byte(data))
		f, err := FindLocalFont("app", h, "Legacy", font.StyleNormal, font.WeightNormal)
		if !errors.Is(err, fontfind.ErrAmbiguous) || f.Match().Quality != fontfind.MatchAmbiguous {
			t.Fatalf("conflicting legacy records selected silently: %+v, %v", f.Match(), err)
		}
		if previous != "" && previous != err.Error() {
			t.Fatalf("export order changed diagnostics: %s / %s", previous, err)
		}
		previous = err.Error()
	}
}
