package fontfind

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/npillmayer/fontfind/internal/fontcache"
	"golang.org/x/image/font/sfnt"
)

// PreparationRunner is an explicit command-execution capability. It must honor
// ctx, finish all output writes before returning, and report unsuccessful exits.
// Arguments are separate strings, never shell commands. Nil uses os/exec.
type PreparationRunner func(context.Context, string, ...string) ([]byte, error)

// FontToolsBackend opts into a caller-installed Python interpreter with FontTools
// 4.51.0 or later. Python must be supplied explicitly; nothing is installed or
// discovered automatically. Runner supports controlled execution/testing.
type FontToolsBackend struct {
	Python string
	Runner PreparationRunner
}

// PrepareOptions selects a concrete face and user-space coordinates. Collections
// require FaceIndex, including zero; standalone fonts allow nil or zero. Every
// omitted axis uses its fvar default. Unknown, non-finite and out-of-range values
// are errors, never clamped. A variable TrueType face requires FontTools. Cache is
// optional. Callers must not mutate source/options while a call is running.
type PrepareOptions struct {
	FaceIndex *int
	Axes      map[string]float64
	FontTools *FontToolsBackend
	Cache     *Cache
	// ExpectedDigest, when nonempty, requires the inspected source bytes to be
	// unchanged. A mismatch fails before helper execution or cache publication.
	ExpectedDigest string
}

// AxisCoordinate pins one four-character variation axis to a user-space value.
// Prepared tuples include defaulted axes and are sorted by Tag.
type AxisCoordinate struct {
	Tag   string  `json:"tag"`
	Value float64 `json:"value"`
}

// PreparedFont distinguishes original source metadata from the concrete output.
// Font.Source describes prepared bytes (or their managed file), with the original
// provider/origin but no strict MatchInfo. Actual comes from the output tables;
// it is not a new match confidence or a rewrite of the input's catalog evidence.
// Axes is the complete, sorted tuple, including defaults. CacheHit refers to reuse
// of the preparation result, not just deduplication of equal output bytes.
type PreparedFont struct {
	Font      *ObtainedFont
	Source    ScalableFont
	Actual    Attributes
	FaceIndex int
	Axes      []AxisCoordinate
	// Backend identifies the extraction policy or FontTools version used.
	Backend string
	// CachePath is empty unless a managed cache was requested.
	CachePath string
	CacheHit  bool
}

// Prepare reads and snapshots one explicitly selected resource, extracts its
// face in Go, optionally instances it with FontTools, and validates standalone
// static output. Static TrueType and CFF collections are supported. Variable
// glyf/gvar TrueType is supported; CFF2, VARC and variable color fonts are not.
// Strict/catalog lookup, ordinary Obtain, downloads and matching are unchanged.
//
// Processing and the cache key use the same owned input bytes. Keys include the
// source digest, face, full axis tuple, preparation policy and backend version.
// Even cache hits identify the configured FontTools version, but do not instance
// again. Corrupt caches are errors. Input/output are limited to 64 MiB. No output
// is written outside private staging and the explicitly requested cache/export.
func Prepare(ctx context.Context, source ScalableFont, options PrepareOptions) (*PreparedFont, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	result, err := prepare(ctx, source, options)
	if err != nil {
		return nil, &LookupError{Provider: source.Provenance().Provider, Op: "prepare", Path: source.Path(), Err: err}
	}
	return result, nil
}

func prepare(ctx context.Context, source ScalableFont, options PrepareOptions) (*PreparedFont, error) {
	if options.Cache != nil && options.Cache.Directory() == "" {
		return nil, fmt.Errorf("%w: initialized preparation cache required", ErrInvalidRequest)
	}
	for tag, value := range options.Axes {
		if !axisTag(tag) || math.IsNaN(value) || math.IsInf(value, 0) {
			return nil, fmt.Errorf("%w: invalid axis %q or coordinate", ErrInvalidRequest, tag)
		}
	}
	data, err := preparationBytes(ctx, source)
	if err != nil {
		return nil, err
	}
	if options.ExpectedDigest != "" && fontcache.Digest(data) != options.ExpectedDigest {
		return nil, fmt.Errorf("%w: source changed since preparation matching; match again", ErrUnverified)
	}
	container, err := parseContainer(data)
	if err != nil {
		return nil, err
	}
	index := 0
	if options.FaceIndex != nil {
		index = *options.FaceIndex
	} else if container.collection {
		return nil, fmt.Errorf("%w: a collection requires an explicit face index", ErrInvalidRequest)
	}
	if index < 0 || index >= len(container.offsets) {
		return nil, fmt.Errorf("%w: face index outside 0..%d", ErrInvalidRequest, len(container.offsets)-1)
	}
	face, err := container.face(index)
	if err != nil {
		return nil, err
	}
	meta, err := describeFace(face, index)
	if err != nil {
		return nil, err
	}
	if err := preparationSupport(face, meta); err != nil {
		return nil, err
	}
	coordinates := make([]AxisCoordinate, 0, len(meta.Axes))
	known := map[string]bool{}
	for _, axis := range meta.Axes {
		known[axis.Tag] = true
		value := axis.Default
		if chosen, ok := options.Axes[axis.Tag]; ok {
			value = chosen
		}
		if value < axis.Min || value > axis.Max {
			return nil, fmt.Errorf("%w: axis %s=%g outside [%g,%g]", ErrInvalidRequest, axis.Tag, value, axis.Min, axis.Max)
		}
		if value == 0 {
			value = 0
		} // canonicalize negative zero in cache identity and argv
		coordinates = append(coordinates, AxisCoordinate{axis.Tag, value})
	}
	for tag := range options.Axes {
		if !known[tag] {
			return nil, fmt.Errorf("%w: unknown axis %q", ErrInvalidRequest, tag)
		}
	}
	backend := "go-sfnt-v1"
	var engine FontToolsBackend
	if len(meta.Axes) > 0 {
		if options.FontTools == nil || strings.TrimSpace(options.FontTools.Python) == "" {
			return nil, fmt.Errorf("%w: variable font requires an explicit FontTools interpreter", ErrUnsupported)
		}
		engine = *options.FontTools
		version, err := engine.version(ctx)
		if err != nil {
			return nil, err
		}
		backend = "fonttools-" + version
	}
	keyBytes, _ := json.Marshal(struct {
		Policy, Source, Backend string
		Face                    int
		Axes                    []AxisCoordinate
	}{"prepare-v1", fontcache.Digest(data), backend, index, coordinates})
	identity := "prepare\x00" + string(keyBytes)
	output := face
	cacheHit := false
	if options.Cache != nil {
		root, err := filepath.EvalSymlinks(options.Cache.Directory())
		if err == nil {
			output, _, err = fontcache.Lookup(root, identity)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		cacheHit = err == nil
	}
	if !cacheHit {
		output = face
		if len(meta.Axes) > 0 {
			output, err = engine.instance(ctx, face, coordinates)
			if err != nil {
				return nil, err
			}
		}
	}
	if err := errors.Join(validateStaticFont(output), ctx.Err()); err != nil {
		return nil, err
	}
	if err := checkPreparedOutput(face, output); err != nil {
		return nil, err
	}
	actual, err := describeFace(output, 0)
	if err != nil {
		return nil, err
	}
	preparedSource := source
	provenance := source.Provenance()
	provenance.Source = SourcePrepared
	preparedSource.SetFSWithProvenance(preparedFS{data: output}, "prepared.sfnt", provenance)
	font := &ObtainedFont{source: preparedSource, data: bytes.Clone(output)}
	result := &PreparedFont{Font: font, Source: source, Actual: actual.Actual, FaceIndex: index, Axes: coordinates, Backend: backend, CacheHit: cacheHit}
	if options.Cache != nil {
		stored, err := options.Cache.Store(ctx, font)
		if err != nil {
			return nil, err
		}
		result.Font, result.CachePath = stored.Font, stored.Path
		if !cacheHit {
			root, err := filepath.EvalSymlinks(options.Cache.Directory())
			if err != nil {
				return nil, err
			}
			if err := fontcache.Remember(ctx, root, identity, output); err != nil {
				return nil, err
			}
		}
	}
	return result, nil
}

// Shared by inspection/admission and execution, so a plan cannot advertise a
// format which the preparation operation already knows it cannot handle.
func preparationSupport(face []byte, meta FaceInfo) error {
	tables, err := faceTables(face)
	if err != nil {
		return err
	}
	if meta.Outline == "cff2" || tables["VARC"] != nil {
		return fmt.Errorf("%w: CFF2/VARC preparation", ErrUnsupported)
	}
	if len(meta.Axes) == 0 {
		return validateStaticFont(face)
	}
	if meta.Outline != "truetype" || tables["gvar"] == nil || tables["loca"] == nil {
		return fmt.Errorf("%w: instancing requires ordinary glyf/gvar TrueType", ErrUnsupported)
	}
	for _, tag := range []string{"COLR", "CPAL", "SVG ", "sbix", "CBDT", "CBLC", "EBDT", "EBLC"} {
		if tables[tag] != nil {
			return fmt.Errorf("%w: variable color/bitmap table %q", ErrUnsupported, tag)
		}
	}
	if _, err := sfnt.Parse(face); err != nil {
		return fmt.Errorf("%w: unsupported input outlines: %v", ErrUnsupported, err)
	}
	return nil
}

func checkPreparedOutput(input, output []byte) error {
	a, err := sfnt.Parse(input)
	if err != nil {
		return fmt.Errorf("%w: unsupported input outlines: %v", ErrUnsupported, err)
	}
	b, err := sfnt.Parse(output)
	if err != nil {
		return fmt.Errorf("%w: prepared output: %v", ErrInvalidFont, err)
	}
	if a.NumGlyphs() != b.NumGlyphs() || a.UnitsPerEm() != b.UnitsPerEm() {
		return fmt.Errorf("%w: backend changed glyph count or units per em", ErrInvalidFont)
	}
	tables, err := faceTables(output)
	if err != nil {
		return err
	}
	if tables["VARC"] != nil {
		return fmt.Errorf("%w: VARC output", ErrUnsupported)
	}
	return nil
}

func (b FontToolsBackend) run(ctx context.Context, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	runner := b.Runner
	if runner == nil {
		runner = runPreparationCommand
	}
	data, err := runner(ctx, b.Python, args...)
	return data, errors.Join(err, ctx.Err())
}
func (b FontToolsBackend) version(ctx context.Context) (string, error) {
	data, err := b.run(ctx, "-m", "fontTools.ttx", "--version")
	if err != nil {
		return "", fmt.Errorf("FontTools version: %w", err)
	}
	version := strings.TrimSpace(string(data))
	parts := strings.Split(version, ".")
	valid := len(parts) == 3
	values := [3]int{}
	if valid {
		for i, p := range parts {
			v, err := strconv.Atoi(p)
			if err != nil || v < 0 || strconv.Itoa(v) != p {
				valid = false
				break
			}
			values[i] = v
		}
	}
	if !valid || values[0] < 4 || (values[0] == 4 && values[1] < 51) {
		return "", fmt.Errorf("%w: FontTools release 4.51.0 or later required", ErrUnsupported)
	}
	return version, nil
}
func (b FontToolsBackend) instance(ctx context.Context, face []byte, axes []AxisCoordinate) (data []byte, err error) {
	stage, err := os.MkdirTemp("", "fontfind-prepare-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, os.RemoveAll(stage))
		if err != nil {
			data = nil
		}
	}()
	input, output := filepath.Join(stage, "input.ttf"), filepath.Join(stage, "output.ttf")
	if err := os.WriteFile(input, face, 0600); err != nil {
		return nil, err
	}
	args := []string{"-m", "fontTools.varLib.instancer", input}
	for _, axis := range axes {
		args = append(args, axis.Tag+"="+strconv.FormatFloat(axis.Value, 'f', -1, 64))
	}
	args = append(args, "--output", output, "--no-recalc-timestamp")
	if _, err := b.run(ctx, args...); err != nil {
		return nil, fmt.Errorf("FontTools instancing: %w", err)
	}
	data, err = fontcache.Read(output, fontcache.MaxFontBytes)
	return data, errors.Join(err, ctx.Err())
}

type preparationLog struct{ buffer bytes.Buffer }

func (b *preparationLog) Write(p []byte) (int, error) {
	n := len(p)
	if left := 8192 - b.buffer.Len(); left > 0 {
		_, _ = b.buffer.Write(p[:min(left, n)])
	}
	return n, nil
}
func runPreparationCommand(ctx context.Context, program string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr preparationLog
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := errors.Join(cmd.Run(), ctx.Err()); err != nil {
		return nil, fmt.Errorf("%s: %w; stderr: %s", program, err, strings.TrimSpace(stderr.buffer.String()))
	}
	return stdout.buffer.Bytes(), nil
}

// The prepared resource is immutable memory, not the original variable/TTC file.
type preparedFS struct{ data []byte }

func (p preparedFS) ReadFile(name string) ([]byte, error) {
	if name != "prepared.sfnt" {
		return nil, fs.ErrNotExist
	}
	return bytes.Clone(p.data), nil
}
func (p preparedFS) Open(name string) (fs.File, error) {
	if name != "prepared.sfnt" {
		return nil, fs.ErrNotExist
	}
	return &preparedFile{Reader: bytes.NewReader(p.data), size: int64(len(p.data))}, nil
}

type preparedFile struct {
	*bytes.Reader
	size int64
}

func (f *preparedFile) Close() error               { return nil }
func (f *preparedFile) Stat() (fs.FileInfo, error) { return preparedInfo{f.size}, nil }

type preparedInfo struct{ size int64 }

func (f preparedInfo) Name() string       { return "prepared.sfnt" }
func (f preparedInfo) Size() int64        { return f.size }
func (f preparedInfo) Mode() fs.FileMode  { return 0400 }
func (f preparedInfo) ModTime() time.Time { return time.Time{} }
func (f preparedInfo) IsDir() bool        { return false }
func (f preparedInfo) Sys() any           { return nil }
