package fontfind

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

type obtainFS struct {
	data  []byte
	err   error
	after func()
	reads atomic.Int32
}

func (s *obtainFS) Open(string) (fs.File, error) { return nil, errors.New("unexpected Open") }
func (s *obtainFS) ReadFile(string) ([]byte, error) {
	s.reads.Add(1)
	if s.after != nil {
		s.after()
	}
	return s.data, s.err // deliberately borrowed: Obtain must own its snapshot
}

func obtainSource(s fs.FS) ScalableFont {
	var f ScalableFont
	f.SetFSWithProvenance(s, "cache/face.dat", Provenance{
		Provider: ProviderGoogleFonts, Source: SourceDownloadCache, Origin: "https://example.test/selected.ttf", Scope: ScopeUser,
	})
	return f
}

func obtainedFixture(t *testing.T) *ObtainedFont {
	t.Helper()
	f, err := Obtain(nil, obtainSource(&obtainFS{data: goregular.TTF}))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestObtainTrueTypeAndCFF(t *testing.T) {
	cffSource := FallbackFont()
	cff, err := cffSource.ReadFontData()
	if err != nil || string(cff[:4]) != "OTTO" {
		t.Fatalf("CFF fixture: %v", err)
	}
	for name, data := range map[string][]byte{"TrueType": goregular.TTF, "OpenType CFF": cff} {
		for _, openOnly := range []bool{false, true} {
			t.Run(name+map[bool]string{true: "/Open", false: "/ReadFile"}[openOnly], func(t *testing.T) {
				var source ScalableFont
				if openOnly {
					source = obtainSource(struct{ fs.FS }{fstest.MapFS{"cache/face.dat": &fstest.MapFile{Data: data}}})
				} else {
					source = obtainSource(&obtainFS{data: data})
				}
				got, err := Obtain(nil, source)
				if err != nil || got.Size() != len(data) || !bytes.Equal(got.Bytes(), data) {
					t.Fatalf("obtain: size=%d, %v", got.Size(), err)
				}
				parsed, err := sfnt.Parse(got.Bytes())
				if err != nil {
					t.Fatal(err)
				}
				var buf sfnt.Buffer
				glyph, err := parsed.GlyphIndex(&buf, 'A')
				if err != nil || glyph == 0 {
					t.Fatalf("glyph lookup: %d, %v", glyph, err)
				}
				segments, err := parsed.LoadGlyph(&buf, glyph, fixed.I(16), nil)
				if err != nil || len(segments) == 0 {
					t.Fatalf("obtained outline unusable: %v", err)
				}
			})
		}
	}
}

func TestObtainSnapshotAndProvenance(t *testing.T) {
	fsys := &obtainFS{data: bytes.Clone(goregular.TTF)}
	source := obtainSource(fsys)
	strict := MatchInfo{Quality: MatchExact, Evidence: EvidenceFontconfig, Actual: Attributes{Family: "Catalog Name", Weight: 600, Slant: SlantItalic}}
	source.SetMatch(strict)
	got, err := Obtain(nil, source)
	if err != nil {
		t.Fatal(err)
	}
	if fsys.reads.Load() != 1 || got.Source().path != source.Path() || got.Source().provenance != source.Provenance() || got.Source().match != strict || source.Match() != strict {
		t.Fatal("source provenance, relative path or strict info changed")
	}
	retainedSource := got.Source()
	if local, known := retainedSource.LocalPath(); known || local != "" {
		t.Fatalf("inferred local path: %q", local)
	}
	fsys.data[0] = 0xff
	fsys.err = fs.ErrNotExist
	copyOfBytes := got.Bytes()
	copyOfBytes[1] = 0xff
	source.SetFS(nil, "changed")
	retainedSource.SetFS(nil, "also-changed")
	if !bytes.Equal(got.Bytes(), goregular.TTF) || got.Source().path != "cache/face.dat" || fsys.reads.Load() != 1 {
		t.Fatal("snapshot aliases source/caller buffers or reread source")
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			data := got.Bytes()
			if !bytes.Equal(data, goregular.TTF) || got.Size() != len(data) {
				t.Error("concurrent snapshot changed")
			}
			data[0] = 0xff
		}()
	}
	wg.Wait()
}

func TestObtainReadErrorsAndCancellation(t *testing.T) {
	for _, cause := range []error{fs.ErrNotExist, fs.ErrPermission, context.Canceled} {
		fsys := &obtainFS{data: goregular.TTF, err: cause}
		got, err := Obtain(nil, obtainSource(fsys))
		var lookup *LookupError
		if got != nil || !errors.Is(err, cause) || !errors.As(err, &lookup) || lookup.Provider != ProviderGoogleFonts || lookup.Path != "cache/face.dat" || fsys.reads.Load() != 1 {
			t.Fatalf("read error: %v, %v", got, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	fsys := &obtainFS{data: goregular.TTF}
	got, err := Obtain(ctx, obtainSource(fsys))
	if got != nil || !errors.Is(err, context.Canceled) || fsys.reads.Load() != 0 {
		t.Fatalf("pre-canceled read: %v", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	fsys.after = cancel
	fsys.err = fs.ErrPermission
	got, err = Obtain(ctx, obtainSource(fsys))
	if got != nil || !errors.Is(err, context.Canceled) || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("cancellation or read error lost: %v", err)
	}
	got, err = Obtain(nil, ScalableFont{})
	if got != nil || !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("empty resource: %v", err)
	}
	var noFS ScalableFont
	noFS.SetFS(nil, "font.ttf")
	if got, err := Obtain(nil, noFS); got != nil || err == nil {
		t.Fatal("resource without IO accepted")
	}
}

func TestObtainRejectsUnsupportedAndInvalidBytes(t *testing.T) {
	// These fixtures exercise admission, not filename heuristics. The resource
	// suffix is .dat throughout, including successful fixtures above.
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"empty", nil, ErrInvalidFont}, {"truncated magic", []byte{0, 1}, ErrInvalidFont},
		{"collection", []byte("ttcf"), ErrUnsupported}, {"woff", []byte("wOFF"), ErrUnsupported},
		{"woff2", []byte("wOF2"), ErrUnsupported}, {"type1", []byte("%!PS"), ErrUnsupported},
		{"short header", goregular.TTF[:8], ErrInvalidFont},
		{"short directory", goregular.TTF[:20], ErrInvalidFont},
		{"zero tables", []byte{0, 1, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, ErrInvalidFont},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Obtain(nil, obtainSource(&obtainFS{data: tc.data}))
			if got != nil || !errors.Is(err, tc.want) {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
	for _, tag := range []string{"fvar", "gvar", "avar", "cvar", "HVAR", "VVAR", "MVAR", "CFF2"} {
		t.Run(tag, func(t *testing.T) {
			data := bytes.Clone(goregular.TTF)
			copy(data[12:], tag)
			got, err := Obtain(nil, obtainSource(&obtainFS{data: data}))
			if got != nil || !errors.Is(err, ErrUnsupported) {
				t.Fatalf("unsupported table accepted: %v", err)
			}
		})
	}
	for _, mutate := range []func([]byte){
		func(b []byte) { copy(b[28:32], b[12:16]) }, // duplicate tag
		func(b []byte) { binary.BigEndian.PutUint32(b[20:], 0xffffffff) },
		func(b []byte) { binary.BigEndian.PutUint32(b[24:], 0xffffffff) },
		func(b []byte) { binary.BigEndian.PutUint32(b[20:], 0) },
		func(b []byte) { copy(b[36:44], b[20:28]) }, // overlapping extents
	} {
		data := bytes.Clone(goregular.TTF)
		mutate(data)
		got, err := Obtain(nil, obtainSource(&obtainFS{data: data}))
		if got != nil || !errors.Is(err, ErrInvalidFont) {
			t.Fatalf("bad directory accepted: %v", err)
		}
	}
	// A structurally bounded directory with no usable font tables must also fail
	// the font parser, rather than passing on a plausible container header alone.
	data := make([]byte, 32)
	binary.BigEndian.PutUint32(data, 0x00010000)
	binary.BigEndian.PutUint16(data[4:], 1)
	copy(data[12:], "test")
	binary.BigEndian.PutUint32(data[20:], 28)
	binary.BigEndian.PutUint32(data[24:], 4)
	if got, err := Obtain(nil, obtainSource(&obtainFS{data: data})); got != nil || !errors.Is(err, ErrInvalidFont) {
		t.Fatalf("non-font admitted: %v", err)
	}
}
