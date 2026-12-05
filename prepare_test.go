package fontfind

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

func preparationFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "preparation", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func preparationSource(data []byte) ScalableFont {
	var f ScalableFont
	f.SetFSWithProvenance(fstest.MapFS{"font.dat": &fstest.MapFile{Data: data}}, "font.dat", Provenance{Provider: ProviderTest, Source: SourceFilesystem, Origin: "virtual font"})
	return f
}
func faceIndex(n int) *int { return &n }

type outlineResult struct {
	advance fixed.Int26_6
	bounds  fixed.Rectangle26_6
}

func outline(t *testing.T, data []byte) outlineResult {
	t.Helper()
	f, err := sfnt.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	var buf sfnt.Buffer
	g, err := f.GlyphIndex(&buf, 'A')
	if err != nil || g == 0 {
		t.Fatal("missing fixture glyph", err)
	}
	segments, err := f.LoadGlyph(&buf, g, fixed.I(1000), nil)
	if err != nil || len(segments) == 0 {
		t.Fatal("unusable outline", err)
	}
	advance, err := f.GlyphAdvance(&buf, g, fixed.I(1000), font.HintingNone)
	if err != nil {
		t.Fatal(err)
	}
	bounds := fixed.Rectangle26_6{Min: fixed.Point26_6{X: math.MaxInt32, Y: math.MaxInt32}, Max: fixed.Point26_6{X: math.MinInt32, Y: math.MinInt32}}
	for _, segment := range segments {
		n := 1
		if segment.Op == sfnt.SegmentOpQuadTo {
			n = 2
		}
		if segment.Op == sfnt.SegmentOpCubeTo {
			n = 3
		}
		for _, p := range segment.Args[:n] {
			bounds.Min.X = min(bounds.Min.X, p.X)
			bounds.Min.Y = min(bounds.Min.Y, p.Y)
			bounds.Max.X = max(bounds.Max.X, p.X)
			bounds.Max.Y = max(bounds.Max.Y, p.Y)
		}
	}
	return outlineResult{advance, bounds}
}

func TestInspectAndExtractCollectionFaces(t *testing.T) {
	source := preparationSource(preparationFixture(t, "collection.ttc"))
	info, err := InspectFont(nil, source)
	if err != nil || !info.Collection || len(info.Faces) != 4 || info.Faces[0].Actual.Family != "Fixture First" || info.Faces[1].Actual.Family != "Fixture Second" || len(info.Faces[2].Axes) != 2 || info.Faces[3].Outline != "cff" {
		t.Fatalf("inspection: %+v %v", info, err)
	}
	if _, err := Prepare(nil, source, PrepareOptions{}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatal("collection defaulted to face zero", err)
	}
	var outlines []outlineResult
	for _, i := range []int{0, 1, 3} {
		result, err := Prepare(nil, source, PrepareOptions{FaceIndex: faceIndex(i), FontTools: &FontToolsBackend{Python: "must-not-run", Runner: func(context.Context, string, ...string) ([]byte, error) {
			t.Fatal("static extraction ran backend")
			return nil, nil
		}}})
		if err != nil {
			t.Fatal(err)
		}
		if result.FaceIndex != i || result.Backend != "go-sfnt-v1" || result.Actual.Family != info.Faces[i].Actual.Family || result.Font.Source().match.Quality != "" {
			t.Fatal("wrong face/provenance", result)
		}
		data := result.Font.Bytes()
		if fontChecksum(data) != 0xB1B0AFBA {
			t.Fatal("bad extracted checksum")
		}
		if err := validateStaticFont(data); err != nil {
			t.Fatal(err)
		}
		outlines = append(outlines, outline(t, data))
		prepared := result.Font.Source()
		if _, ok := prepared.LocalPath(); ok {
			t.Fatal("invented OS path")
		}
		if prepared.Provenance().Source != SourcePrepared || prepared.Provenance().Origin != source.Provenance().Origin || result.Source.Path() != source.Path() {
			t.Fatal("lost original provenance")
		}
		read, err := prepared.ReadFontData()
		if err != nil || !bytes.Equal(read, data) {
			t.Fatal("prepared source supplied original collection", err)
		}
		read[0]++
		if !bytes.Equal(result.Font.Bytes(), data) {
			t.Fatal("mutable prepared snapshot")
		}
	}
	if outlines[0] == outlines[1] {
		t.Fatal("face index did not select distinct outlines/metrics")
	}
	if _, err := Obtain(nil, source); !errors.Is(err, ErrUnsupported) {
		t.Fatal("ordinary Obtain accepted a collection", err)
	}
}

type fakePreparation struct {
	t       *testing.T
	version string
	output  []byte
	calls   atomic.Int32
	stages  sync.Map
	before  func()
	fail    error
}

func (f *fakePreparation) run(ctx context.Context, program string, args ...string) ([]byte, error) {
	f.t.Helper()
	if program != "controlled-python" {
		f.t.Fatal("unexpected interpreter", program)
	}
	if reflect.DeepEqual(args, []string{"-m", "fontTools.ttx", "--version"}) {
		if f.before != nil {
			f.before()
		}
		return []byte(f.version + "\n"), nil
	}
	f.calls.Add(1)
	if len(args) != 8 || args[0] != "-m" || args[1] != "fontTools.varLib.instancer" || args[5] != "--output" || args[7] != "--no-recalc-timestamp" {
		f.t.Fatalf("unexpected invocation: %q", args)
	}
	if args[3] != "wdth=125" || args[4] != "wght=700" {
		f.t.Fatal("axes not fully pinned/sorted", args)
	}
	stage := filepath.Dir(args[2])
	f.stages.Store(stage, true)
	if !filepath.IsAbs(args[2]) || filepath.Dir(args[6]) != stage {
		f.t.Fatal("paths not private/absolute")
	}
	input, err := os.ReadFile(args[2])
	if err != nil {
		f.t.Fatal(err)
	}
	if string(input[:4]) == "ttcf" {
		f.t.Fatal("backend received entire collection")
	}
	tables, err := faceTables(input)
	if err != nil || tables["fvar"] == nil {
		f.t.Fatal("backend lost variable source", err)
	}
	if f.fail != nil {
		return nil, f.fail
	}
	return nil, os.WriteFile(args[6], f.output, 0600)
}
func (f *fakePreparation) assertClean() {
	f.stages.Range(func(k, v any) bool {
		if _, err := os.Stat(k.(string)); !errors.Is(err, fs.ErrNotExist) {
			f.t.Error("staging leaked", k, err)
		}
		return true
	})
}
func (f *fakePreparation) backend() *FontToolsBackend {
	return &FontToolsBackend{Python: "controlled-python", Runner: f.run}
}

func TestPrepareVariableOwnedBytesCacheAndProvenance(t *testing.T) {
	data := preparationFixture(t, "variable.ttf")
	fsys := &obtainFS{data: bytes.Clone(data)}
	source := obtainSource(fsys)
	source.SetMatch(MatchInfo{Quality: MatchExact})
	fake := &fakePreparation{t: t, version: "4.51.0", output: preparationFixture(t, "instance-700-125.ttf")}
	fake.before = func() { fsys.data[0] = 255 } // Must not change snapshotted/hash/processed bytes.
	cache, _ := NewCache(CacheOptions{Directory: t.TempDir()})
	options := PrepareOptions{Axes: map[string]float64{"wght": 700, "wdth": 125}, FontTools: fake.backend(), Cache: cache}
	first, err := Prepare(nil, source, options)
	if err != nil {
		t.Fatal(err)
	}
	if first.CacheHit || first.CachePath == "" || first.Actual.Weight != 700 || !bytes.Equal(first.Font.Bytes(), fake.output) || fsys.reads.Load() != 1 {
		t.Fatalf("prepare: %+v", first)
	}
	actual := first.Font.Source()
	if actual.Match().Quality != "" || actual.Provenance().Source != SourceManagedCache || actual.Provenance().Provider != ProviderGoogleFonts || actual.Provenance().Origin != source.Provenance().Origin {
		t.Fatal("prepared cache masqueraded as strict/downloaded bytes", actual.Provenance(), actual.Match())
	}
	if source.Match().Quality != MatchExact {
		t.Fatal("changed original strict metadata")
	}
	fsys.data = bytes.Clone(data)
	fake.before = nil
	second, err := Prepare(nil, source, options)
	if err != nil || !second.CacheHit || fake.calls.Load() != 1 || first.CachePath != second.CachePath {
		t.Fatal("preparation cache miss", err)
	}
	// Backend version and source bytes both participate in cache identity.
	fake.version = "4.52.0"
	third, err := Prepare(nil, source, options)
	if err != nil || third.CacheHit || fake.calls.Load() != 2 {
		t.Fatal("backend version reused stale result", err)
	}
	fsys.data = bytes.Clone(data)
	fsys.data[len(data)-1] ^= 1 // padding byte still changes source identity
	fourth, err := Prepare(nil, source, options)
	if err != nil || fourth.CacheHit || fake.calls.Load() != 3 {
		t.Fatal("changed source reused stale result", err)
	}
	if err := os.WriteFile(first.CachePath, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Prepare(nil, source, options); !errors.Is(err, ErrInvalidCache) || fake.calls.Load() != 3 {
		t.Fatal("cache corruption silently repaired", err)
	}
	fake.assertClean()
}

func TestPrepareAxisDefaultsAndInvalidRequests(t *testing.T) {
	source := preparationSource(preparationFixture(t, "variable.ttf"))
	calls := 0
	backend := &FontToolsBackend{Python: "controlled", Runner: func(ctx context.Context, program string, args ...string) ([]byte, error) {
		calls++
		if slices.Contains(args, "--version") {
			return []byte("4.51.0"), nil
		}
		if args[3] != "wdth=100" || args[4] != "wght=400" {
			t.Fatal("defaults not fully pinned", args)
		}
		return nil, os.WriteFile(args[6], preparationFixture(t, "instance-default.ttf"), 0600)
	}}
	got, err := Prepare(nil, source, PrepareOptions{FontTools: backend})
	if err != nil || len(got.Axes) != 2 || calls != 2 {
		t.Fatal("default instancing", err)
	}
	for _, options := range []PrepareOptions{
		{FaceIndex: faceIndex(1)}, {FaceIndex: faceIndex(-1)},
		{Axes: map[string]float64{"wght": 901}, FontTools: backend},
		{Axes: map[string]float64{"wght": 99}, FontTools: backend},
		{Axes: map[string]float64{"opsz": 12}, FontTools: backend},
		{Axes: map[string]float64{"wght": math.NaN()}, FontTools: backend},
		{Axes: map[string]float64{"wght": math.Inf(1)}, FontTools: backend},
		{Axes: map[string]float64{"a; b": 5}, FontTools: backend},
	} {
		if _, err := Prepare(nil, source, options); !errors.Is(err, ErrInvalidRequest) {
			t.Fatal("invalid coordinates accepted", err)
		}
	}
	if calls != 2 {
		t.Fatal("invalid requests ran backend")
	}
	if _, err := Prepare(nil, source, PrepareOptions{}); !errors.Is(err, ErrUnsupported) {
		t.Fatal("variable font used implicit backend", err)
	}
	if _, err := Obtain(nil, source); !errors.Is(err, ErrUnsupported) {
		t.Fatal("ordinary Obtain accepted variable source", err)
	}
	if _, err := Prepare(nil, preparationSource(preparationFixture(t, "instance-default.ttf")), PrepareOptions{Axes: map[string]float64{"wght": 400}}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatal("static input accepted axes", err)
	}
}

func TestPrepareFailuresAndMalformedContainers(t *testing.T) {
	source := preparationSource(preparationFixture(t, "variable.ttf"))
	broken := errors.New("controlled process failure")
	for _, mode := range []string{"version", "command", "missing", "partial", "collection", "variable", "wrong font", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			stage := ""
			root := filepath.Join(t.TempDir(), "cache")
			cache, _ := NewCache(CacheOptions{Directory: root})
			backend := &FontToolsBackend{Python: "controlled", Runner: func(ctx context.Context, program string, args ...string) ([]byte, error) {
				if slices.Contains(args, "--version") {
					if mode == "version" {
						return []byte("4.10.0"), nil
					}
					return []byte("4.51.0"), nil
				}
				stage = filepath.Dir(args[2])
				output := args[len(args)-2]
				switch mode {
				case "command":
					return nil, broken
				case "missing":
					return nil, nil
				case "cancel":
					cancel()
					return nil, nil
				case "collection":
					return nil, os.WriteFile(output, preparationFixture(t, "collection.ttc"), 0600)
				case "variable":
					return nil, os.WriteFile(output, preparationFixture(t, "variable.ttf"), 0600)
				case "wrong font":
					f := FallbackFont()
					data, _ := f.ReadFontData()
					return nil, os.WriteFile(output, data, 0600)
				default:
					return nil, os.WriteFile(output, []byte{0, 1, 0, 0}, 0600)
				}
			}}
			if got, err := Prepare(ctx, source, PrepareOptions{FontTools: backend, Cache: cache}); err == nil || got != nil {
				t.Fatal("failed backend accepted", got, err)
			} else if mode == "command" && !errors.Is(err, broken) {
				t.Fatal("lost command cause", err)
			}
			if stage != "" {
				if _, err := os.Stat(stage); !errors.Is(err, fs.ErrNotExist) {
					t.Fatal("failed staging leaked", err)
				}
			}
			if _, err := os.Stat(root); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("failed output cached")
			}
		})
	}
	for _, mode := range []string{"short", "count", "offset", "duplicate", "table overlap", "axis range", "axis size", "axis duplicate"} {
		t.Run(mode, func(t *testing.T) {
			data := preparationFixture(t, "collection.ttc")
			switch mode {
			case "short":
				data = data[:8]
			case "count":
				binary.BigEndian.PutUint32(data[8:12], 0xffffffff)
			case "offset":
				binary.BigEndian.PutUint32(data[12:16], 12)
			case "duplicate":
				copy(data[16:20], data[12:16])
			case "table overlap":
				off := int(binary.BigEndian.Uint32(data[12:16]))
				binary.BigEndian.PutUint32(data[off+20:off+24], 0)
			default:
				data = preparationFixture(t, "variable.ttf")
				tables, _ := faceTables(data)
				fv := tables["fvar"]
				switch mode {
				case "axis range":
					binary.BigEndian.PutUint32(fv[20:24], 0x7fffffff)
				case "axis size":
					binary.BigEndian.PutUint16(fv[10:12], 65535)
				case "axis duplicate":
					copy(fv[36:40], fv[16:20])
				}
			}
			if _, err := InspectFont(nil, preparationSource(data)); !errors.Is(err, ErrInvalidFont) {
				t.Fatal("invalid input accepted", err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Prepare(ctx, source, PrepareOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := InspectFont(ctx, source); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPrepareConcurrentAndCollectionInstance(t *testing.T) {
	cache, _ := NewCache(CacheOptions{Directory: t.TempDir()})
	source := preparationSource(preparationFixture(t, "collection.ttc"))
	fake := &fakePreparation{t: t, version: "4.51.0", output: preparationFixture(t, "instance-700-125.ttf")}
	options := PrepareOptions{FaceIndex: faceIndex(2), Axes: map[string]float64{"wght": 700, "wdth": 125}, FontTools: fake.backend(), Cache: cache}
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := Prepare(nil, source, options); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	fake.assertClean()
	got, err := Prepare(nil, source, options)
	if err != nil || !got.CacheHit || got.FaceIndex != 2 {
		t.Fatal("collection instance cache", err)
	}
}

func TestCollectionVersionTwoAndSignatureRemoval(t *testing.T) {
	old := preparationFixture(t, "collection.ttc")
	n := int(binary.BigEndian.Uint32(old[8:12]))
	header := 12 + 4*n
	data := append(bytes.Clone(old[:header]), make([]byte, 12)...)
	data = append(data, old[header:]...)
	binary.BigEndian.PutUint32(data[4:8], 0x20000)
	for i := 0; i < n; i++ {
		offset := int(binary.BigEndian.Uint32(old[12+4*i:16+4*i])) + 12
		binary.BigEndian.PutUint32(data[12+4*i:16+4*i], uint32(offset))
		count := int(binary.BigEndian.Uint16(data[offset+4 : offset+6]))
		for j := 0; j < count; j++ {
			record := data[offset+12+16*j : offset+28+16*j]
			binary.BigEndian.PutUint32(record[8:12], binary.BigEndian.Uint32(record[8:12])+12)
		}
	}
	for len(data)%4 != 0 {
		data = append(data, 0)
	}
	dsig := len(data)
	data = append(data, make([]byte, 8)...)
	binary.BigEndian.PutUint32(data[header:header+4], 0x44534947)
	binary.BigEndian.PutUint32(data[header+4:header+8], 8)
	binary.BigEndian.PutUint32(data[header+8:header+12], uint32(dsig))
	got, err := Prepare(nil, preparationSource(data), PrepareOptions{FaceIndex: faceIndex(0)})
	if err != nil || got.Actual.Family != "Fixture First" {
		t.Fatal("v2 collection", err)
	}
	if fontChecksum(got.Font.Bytes()) != 0xB1B0AFBA {
		t.Fatal("v2 extraction checksum")
	}
	// Give a per-face table the DSIG tag: extraction must omit that signature.
	offset := int(binary.BigEndian.Uint32(data[12:16]))
	count := int(binary.BigEndian.Uint16(data[offset+4 : offset+6]))
	for j := 0; j < count; j++ {
		record := data[offset+12+16*j : offset+28+16*j]
		if string(record[:4]) == "GPOS" {
			copy(record[:4], "DSIG")
		}
	}
	got, err = Prepare(nil, preparationSource(data), PrepareOptions{FaceIndex: faceIndex(0)})
	if err != nil {
		t.Fatal(err)
	}
	tables, _ := faceTables(got.Font.Bytes())
	if tables["DSIG"] != nil {
		t.Fatal("invalidated signature retained")
	}
}

func TestPrepareRejectsUnsupportedVariationKinds(t *testing.T) {
	for _, tag := range []string{"CFF2", "VARC", "COLR", "CPAL", "SVG ", "sbix", "CBDT", "CBLC", "EBDT", "EBLC"} {
		data := preparationFixture(t, "variable.ttf")
		count := int(binary.BigEndian.Uint16(data[4:6]))
		for i := 0; i < count; i++ {
			record := data[12+16*i : 28+16*i]
			if string(record[:4]) == "post" {
				copy(record[:4], tag)
			}
		}
		backend := &FontToolsBackend{Python: "must-not-run", Runner: func(context.Context, string, ...string) ([]byte, error) {
			t.Fatal("unsupported input executed backend")
			return nil, nil
		}}
		if _, err := Prepare(nil, preparationSource(data), PrepareOptions{FontTools: backend}); !errors.Is(err, ErrUnsupported) {
			t.Fatal("unsupported variation accepted", tag, err)
		}
	}
}

// Opt in explicitly; ordinary suites never discover or execute Python.
func TestFontToolsIntegration(t *testing.T) {
	python := os.Getenv("FONTFIND_TEST_FONTTOOLS_PYTHON")
	if python == "" {
		t.Skip("set FONTFIND_TEST_FONTTOOLS_PYTHON for the controlled real-backend test")
	}
	baseline := outline(t, preparationFixture(t, "instance-default.ttf"))
	expected := preparationFixture(t, "instance-700-125.ttf")
	if baseline == outline(t, expected) {
		t.Fatal("fixture did not vary outlines/metrics")
	}
	baseTables, _ := faceTables(preparationFixture(t, "instance-default.ttf"))
	wantTables, _ := faceTables(expected)
	if bytes.Equal(baseTables["GPOS"], wantTables["GPOS"]) {
		t.Fatal("fixture kerning did not vary")
	}
	for _, name := range []string{"variable.ttf", "collection.ttc"} {
		options := PrepareOptions{Axes: map[string]float64{"wght": 700, "wdth": 125}, FontTools: &FontToolsBackend{Python: python}}
		if name == "collection.ttc" {
			options.FaceIndex = faceIndex(2)
		}
		got, err := Prepare(nil, preparationSource(preparationFixture(t, name)), options)
		if err != nil {
			t.Fatal(err)
		}
		if outline(t, got.Font.Bytes()) != outline(t, expected) {
			t.Fatal("real instancer produced wrong outlines/advances")
		}
		tables, _ := faceTables(got.Font.Bytes())
		if !bytes.Equal(tables["GPOS"], wantTables["GPOS"]) {
			t.Fatal("real instancer produced wrong static kerning")
		}
		if got.Actual.Weight != 700 || tables["fvar"] != nil || tables["HVAR"] != nil || tables["gvar"] != nil {
			t.Fatal("output was not fully instantiated")
		}
	}
}

func TestPreparationProcessHelper(t *testing.T) {
	if os.Getenv("FONTFIND_PREPARATION_HELPER") != "1" {
		return
	}
	switch os.Args[len(os.Args)-1] {
	case "fail":
		_, _ = os.Stderr.WriteString("controlled " + strings.Repeat("x", 10000) + "SENTINEL")
		os.Exit(7)
	case "wait":
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
	os.Exit(3)
}
func TestPreparationProcessFailures(t *testing.T) {
	t.Setenv("FONTFIND_PREPARATION_HELPER", "1")
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	_, err = runPreparationCommand(context.Background(), program, "-test.run=^TestPreparationProcessHelper$", "--", "fail")
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 7 || !strings.Contains(err.Error(), "controlled") || strings.Contains(err.Error(), "SENTINEL") {
		t.Fatal("process cause/stderr bound", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := runPreparationCommand(ctx, program, "-test.run=^TestPreparationProcessHelper$", "--", "wait"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("process deadline", err)
	}
	if _, err := runPreparationCommand(context.Background(), filepath.Join(t.TempDir(), "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("missing executable cause", err)
	}
}
