package systemfont

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/fontregistry"
	"github.com/npillmayer/fontfind/locate"
	"golang.org/x/image/font"
)

type trackedFS struct {
	fsys      fs.FS
	mu        sync.Mutex
	reads     map[string]int
	errs      map[string]error
	afterRead func(string)
}

func track(fsys fs.FS) *trackedFS {
	return &trackedFS{fsys: fsys, reads: map[string]int{}, errs: map[string]error{}}
}

func (f *trackedFS) record(name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads[name]++
	if err := f.errs[name]; err != nil {
		return &fs.PathError{Op: "read", Path: name, Err: err}
	}
	return nil
}

func (f *trackedFS) Open(name string) (fs.File, error) {
	if err := f.record(name); err != nil {
		return nil, err
	}
	return f.fsys.Open(name)
}

func (f *trackedFS) ReadFile(name string) ([]byte, error) {
	if err := f.record(name); err != nil {
		return nil, err
	}
	data, err := fs.ReadFile(f.fsys, name)
	if f.afterRead != nil {
		f.afterRead(name)
	}
	return data, err
}

func (f *trackedFS) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads[name]
}

type catalogIO struct {
	config    *trackedFS
	dirs      map[string]*trackedFS
	openOnly  bool
	configErr error
}

func newCatalogIO(provider fontfind.Provider, data []byte) *catalogIO {
	name := "fontconfig/fontlist.txt"
	if provider == fontfind.ProviderMacOS {
		name = "macos/fonts.json"
	} else if provider == fontfind.ProviderWindows {
		name = "windows/fonts.json"
	}
	return &catalogIO{config: track(fstest.MapFS{name: &fstest.MapFile{Data: data}}), dirs: map[string]*trackedFS{}}
}

func (h *catalogIO) UserConfigDir() (string, error)      { return "config", h.configErr }
func (h *catalogIO) ReadAll(r io.Reader) ([]byte, error) { return io.ReadAll(r) }
func (h *catalogIO) DirFS(dir string) fs.FS {
	var f *trackedFS
	if filepath.Clean(dir) == filepath.Join("config", "app") {
		f = h.config
	} else {
		f = h.dirs[filepath.Clean(dir)]
	}
	if f == nil {
		return fstest.MapFS{}
	}
	if h.openOnly {
		return struct{ fs.FS }{f}
	}
	return f
}

func (h *catalogIO) add(file string, data []byte) {
	dir, name := filepath.Dir(file), filepath.Base(file)
	if h.dirs[dir] == nil {
		h.dirs[dir] = track(fstest.MapFS{})
	}
	h.dirs[dir].fsys.(fstest.MapFS)[name] = &fstest.MapFile{Data: data}
}

func (h *catalogIO) reads(file string) int {
	f := h.dirs[filepath.Dir(file)]
	if f == nil {
		return 0
	}
	return f.count(filepath.Base(file))
}

type faceFixture struct {
	file, family string
	weight       float64
	slant        fontfind.Slant
}

// Small SFNT metadata fixtures, deliberately independent of a rasterizer or
// workstation fonts. The selected bytes are compared verbatim after lookup.
func metadataFont(version, weight, flags uint16) []byte {
	data := make([]byte, 28+100)
	binary.BigEndian.PutUint32(data, 0x00010000)
	binary.BigEndian.PutUint16(data[4:], 1)
	copy(data[12:], "OS/2")
	binary.BigEndian.PutUint32(data[20:], 28)
	binary.BigEndian.PutUint32(data[24:], 100)
	binary.BigEndian.PutUint16(data[28:], version)
	binary.BigEndian.PutUint16(data[32:], weight)
	binary.BigEndian.PutUint16(data[90:], flags)
	return data
}

func fixtureBytes(face faceFixture) []byte {
	var flags uint16
	if face.slant == fontfind.SlantItalic {
		flags = 1
	}
	if face.slant == fontfind.SlantOblique {
		flags = 1 << 9
	}
	return metadataFont(4, uint16(face.weight), flags)
}

func catalogBytes(provider fontfind.Provider, faces []faceFixture) []byte {
	if provider == fontfind.ProviderMacOS {
		files := []map[string]any{}
		for _, face := range faces {
			files = append(files, map[string]any{
				"_name": filepath.Base(face.file), "path": face.file, "enabled": "yes", "valid": "yes", "type": "truetype",
				"typefaces": []map[string]any{{"_name": "Misleading-Bold", "family": face.family, "enabled": "yes", "valid": "yes", "style": "Fett Kursiv", "version": "Version 9.9", "duplicate": "no"}},
			})
		}
		data, _ := json.Marshal(map[string]any{"SPFontsDataType": files})
		return data
	}
	var text strings.Builder
	fmt.Fprintln(&text, fontconfigHeader)
	fcWeights := map[float64]string{100: "0", 200: "40", 300: "50", 350: "55", 380: "75", 400: "80", 450: "90", 500: "100", 600: "180", 700: "200", 800: "205", 900: "210", 1000: "215"}
	fcSlants := map[fontfind.Slant]string{fontfind.SlantUpright: "0", fontfind.SlantItalic: "100", fontfind.SlantOblique: "110"}
	for _, face := range faces {
		file, family := strconv.Quote(face.file), strconv.Quote(face.family)
		fmt.Fprintf(&text, "%s\t%s\t%s\t%s\t0\tFalse\n", file[1:len(file)-1], family[1:len(family)-1], fcWeights[face.weight], fcSlants[face.slant])
	}
	return []byte(text.String())
}

func catalogFixture(provider fontfind.Provider, faces ...faceFixture) *catalogIO {
	h := newCatalogIO(provider, catalogBytes(provider, faces))
	for _, face := range faces {
		h.add(face.file, fixtureBytes(face))
	}
	return h
}

var strictProviders = []fontfind.Provider{fontfind.ProviderFontconfig, fontfind.ProviderMacOS}

func TestStrictCatalogVariantsAndCache(t *testing.T) {
	const family = "Fixture [Sans]+(A)."
	faces := []faceFixture{
		{"/fonts/Regular.ttf", family, 400, fontfind.SlantUpright},
		{"/fonts/Italic.ttf", family, 400, fontfind.SlantItalic},
		{"/fonts/Bold.ttf", family, 600, fontfind.SlantUpright}, // Label cannot override weight.
		{"/fonts/Heavy.ttf", family, 700, fontfind.SlantUpright},
		{"/fonts/Heavy Italic.ttf", family, 700, fontfind.SlantItalic},
		{"/fonts/Oblique.ttf", family, 700, fontfind.SlantOblique},
		{"/elsewhere/Unrelated.ttf", "Other family", 900, fontfind.SlantUpright},
	}
	for _, provider := range strictProviders {
		for _, openOnly := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/OpenOnly=%v", provider, openOnly), func(t *testing.T) {
				h := catalogFixture(provider, faces...)
				h.openOnly = openOnly
				lookup := FindStrict("app", h)
				calls := 0
				pipeline := locate.NewStrictResolverPipeline(fontregistry.New(), func(ctx context.Context, r fontfind.Request) (fontfind.ScalableFont, error) {
					calls++
					return lookup(ctx, r)
				})
				for pass := 0; pass < 2; pass++ {
					for _, face := range faces[:6] {
						r := fontfind.Request{Family: family, Weight: face.weight, Slant: face.slant}
						f, err := pipeline.Resolve(context.Background(), r).Font()
						if err != nil {
							t.Fatal(err)
						}
						if f.Path() != filepath.Base(face.file) || !f.Match().IsExact(r) || f.Match().Requested != r {
							t.Fatalf("wrong selected face: %s, %+v", f.Path(), f.Match())
						}
						if got := f.Match().Actual; got.Family != family || got.Weight != face.weight || got.Slant != face.slant {
							t.Fatalf("actual attributes: %+v", got)
						}
						if p := f.Provenance(); p.Provider != provider || p.Origin != face.file || p.Source != fontfind.SourceFilesystem {
							t.Fatalf("provenance: %+v", p)
						}
						if path, ok := f.LocalPath(); ok || path != "" {
							t.Fatalf("virtual OS path inferred: %q", path)
						}
						wantEvidence := fontfind.EvidenceFontconfig
						if provider == fontfind.ProviderMacOS {
							wantEvidence = fontfind.EvidenceMacOS
						}
						if f.Match().Evidence != wantEvidence {
							t.Fatalf("wrong evidence: %+v", f.Match())
						}
						if data, err := f.ReadFontData(); err != nil || string(data) != string(fixtureBytes(face)) {
							t.Fatalf("wrong bytes for %s: %v", face.file, err)
						}
						if face.weight == 600 && fontfind.WeightLabel(f.Match().Actual.Weight) != "semibold" {
							t.Fatal("label overrode numeric weight")
						}
					}
				}
				if calls != 6 {
					t.Fatalf("registry called provider %d times", calls)
				}
				for _, face := range faces[:6] {
					want := 2
					if provider == fontfind.ProviderMacOS {
						want++
					}
					if reads := h.reads(face.file); reads != want {
						t.Fatalf("reads of %s: %d, want %d", face.file, reads, want)
					}
				}
				if h.reads(faces[6].file) != 0 {
					t.Fatal("opened unrelated family")
				}
			})
		}
	}
}

func TestStrictMissingVariantsAndApproximation(t *testing.T) {
	for _, provider := range strictProviders {
		t.Run(string(provider), func(t *testing.T) {
			h := catalogFixture(provider, faceFixture{"/fonts/Only.ttf", "Only", 400, fontfind.SlantUpright})
			lookup := FindStrict("app", h)
			for _, r := range []fontfind.Request{
				{Family: "Only", Weight: 700, Slant: fontfind.SlantUpright},
				{Family: "Only", Weight: 400, Slant: fontfind.SlantItalic},
				{Family: "Only", Weight: 400, Slant: fontfind.SlantOblique},
				{Family: "Absent", Weight: 400, Slant: fontfind.SlantUpright},
			} {
				f, err := lookup(context.Background(), r)
				if !errors.Is(err, fontfind.ErrNotFound) || f.Match().Quality == fontfind.MatchExact || f.Path() != "" {
					t.Fatalf("strict miss became success: %+v, %v", f.Match(), err)
				}
			}
			f, err := FindLocalFont("app", h, "Only", font.StyleNormal, font.WeightBold)
			if err != nil || f.Match().Quality != fontfind.MatchApproximation || f.Match().Actual.Weight != 400 || f.Weight != font.WeightNormal {
				t.Fatalf("approximation fabricated bold: %+v, %v", f.Match(), err)
			}
		})
	}
}

func TestStrictLiteralNormalizationAndDuplicates(t *testing.T) {
	face := faceFixture{"/fonts/A.ttf", "Café [A]+(B).", 400, fontfind.SlantUpright}
	for _, provider := range strictProviders {
		t.Run(string(provider), func(t *testing.T) {
			r := fontfind.Request{Family: "  CAFE\u0301   [a]+(b).  ", Weight: 400, Slant: fontfind.SlantUpright}
			h := catalogFixture(provider, face, face) // Identical duplicate records collapse.
			f, err := FindLocalFontStrict(nil, "app", h, r)
			if err != nil || !f.Match().IsExact(r) {
				t.Fatalf("literal normalized request: %+v, %v", f.Match(), err)
			}
			miss := r
			miss.Family = "Café AAAABx"
			if _, err := FindStrict("app", h)(nil, miss); !errors.Is(err, fontfind.ErrNotFound) {
				t.Fatalf("regex interpretation: %v", err)
			}
			other := face
			other.file = "/different/A.ttf"
			var previous string
			for _, faces := range [][]faceFixture{{face, other}, {other, face}} {
				h := catalogFixture(provider, faces...)
				f, err := FindStrict("app", h)(nil, r)
				if !errors.Is(err, fontfind.ErrAmbiguous) || f.Match().Quality != fontfind.MatchAmbiguous || f.Path() != "" {
					t.Fatalf("duplicate selected silently: %+v, %v", f.Match(), err)
				}
				if previous != "" && previous != err.Error() {
					t.Fatalf("order changed duplicate policy: %s / %s", previous, err)
				}
				previous = err.Error()
			}
		})
	}
}

func TestFontconfigNumericConversion(t *testing.T) {
	for _, tc := range []struct{ fc, ot float64 }{{0, 100}, {40, 200}, {50, 300}, {55, 350}, {75, 380}, {80, 400}, {90, 450}, {100, 500}, {180, 600}, {190, 650}, {200, 700}, {202.5, 750}, {205, 800}, {210, 900}, {215, 1000}, {-1, 0}, {216, 0}, {math.NaN(), 0}, {math.Inf(1), 0}} {
		if got := openTypeWeight(tc.fc); got != tc.ot {
			t.Errorf("fc %g: %g, want %g", tc.fc, got, tc.ot)
		}
	}
	face := faceFixture{"/fonts/Fractional.ttf", "Fractional", 450, fontfind.SlantUpright}
	h := catalogFixture(fontfind.ProviderFontconfig, face)
	for _, weight := range []float64{450, 449.999, 400, 500} {
		r := fontfind.Request{Family: face.family, Weight: weight, Slant: face.slant}
		f, err := FindStrict("app", h)(nil, r)
		if weight == 450 {
			if err != nil || !f.Match().IsExact(r) || f.Weight != fontfind.UnknownWeight {
				t.Fatalf("fractional enum conversion: %+v, %v", f, err)
			}
		} else if !errors.Is(err, fontfind.ErrNotFound) {
			t.Fatalf("rounded numeric weight: %v", err)
		}
	}
}

func TestFontconfigLegacyAndIncomplete(t *testing.T) {
	for _, data := range []string{
		"/fonts/Bold.ttf: Legacy:style=Bold Italic\n",
		fontconfigHeader + "\n/fonts/Bold.ttf\tLegacy\t\t100\t0\tFalse\n",
		fontconfigHeader + "\n/fonts/Bold.ttf\tLegacy\t80\t\t0\tFalse\n",
		fontconfigHeader + "\n/fonts/Bold.ttf\tLegacy\t80\t0\t\tFalse\n",
	} {
		h := newCatalogIO(fontfind.ProviderFontconfig, []byte(data))
		h.add("/fonts/Bold.ttf", []byte("trusted catalog; no byte parsing"))
		r := fontfind.Request{Family: "Legacy", Weight: 700, Slant: fontfind.SlantItalic}
		f, err := FindStrict("app", h)(nil, r)
		if !errors.Is(err, fontfind.ErrUnverified) || f.Match().Quality == fontfind.MatchExact {
			t.Fatalf("incomplete exact: %+v, %v", f.Match(), err)
		}
		f, err = FindLocalFont("app", h, "Legacy", font.StyleItalic, font.WeightBold)
		if err != nil || f.Match().Quality != fontfind.MatchUnverified || f.Match().Actual.Weight == 700 {
			t.Fatalf("legacy fields repeated request: %+v, %v", f.Match(), err)
		}
		if h.reads("/fonts/Bold.ttf") != 0 {
			t.Fatal("fontconfig parsed font bytes")
		}
	}
}
