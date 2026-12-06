package systemfont

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/flopp/go-findfont"
	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate"
	"github.com/npillmayer/schuko/tracing"
	"golang.org/x/image/font"
)

// tracer writes to trace with key 'tyse.font'
func tracer() tracing.Trace {
	return tracing.Select("tyse.font")
}

// USE_SYSTEM_IO is a nil IO value selecting OS-backed defaults. Passing nil
// directly has the same effect; changing this variable does not change defaults.
var USE_SYSTEM_IO IO = nil

// Find creates a FontLocator that resolves fonts from local system sources.
//
// appkey identifies the caller's config area for saved catalog lookup.
// io supplies the catalog and selected-font filesystems and may be nil.
// When all saved catalogs are absent, directory enumeration uses the host filesystem
// through go-findfont. Directory results have unverified, unknown attributes.
// Each locator initializes its own font list once. Create a new locator to
// reload it. Custom IO must support concurrent calls if the locator is shared.
func Find(appkey string, io IO) locate.FontLocator {
	if io == nil {
		io = &systemIO{}
	}
	svc := &systemService{}
	return func(descr fontfind.Descriptor) (fontfind.ScalableFont, error) {
		pattern := descr.Pattern
		style := descr.Style
		weight := descr.Weight
		return svc.findLocalFont(appkey, io, pattern, style, weight)
	}
}

// FindStrict resolves literal families and exact numeric weight/slant from saved
// catalogs only. It never invokes directory scanning or a catalog exporter.
// Catalog precedence is fontconfig, macOS, then Windows; only absence tries the next.
// Initialization and targeted macOS metadata are cached per locator. Cancellation
// is checked between synchronous I/O operations; it does not interrupt an OS read.
func FindStrict(appkey string, host IO) locate.StrictFontLocator {
	if host == nil {
		host = &systemIO{}
	}
	svc := &systemService{}
	return func(ctx context.Context, request fontfind.Request) (fontfind.ScalableFont, error) {
		return svc.lookup(ctx, appkey, host, request, true)
	}
}

// FindLocalFontStrict is the one-shot version of FindStrict. Reuse FindStrict to
// retain catalog initialization and requested-family metadata across lookups.
func FindLocalFontStrict(ctx context.Context, appkey string, host IO, request fontfind.Request) (fontfind.ScalableFont, error) {
	return FindStrict(appkey, host)(ctx, request)
}

// IO supplies configuration and selected-font file access.
// It does not control go-findfont's host directory enumeration.
// Custom DirFS results may implement fontfind.LocalPathFS to explicitly expose
// their backing files; opaque filesystems have no inferred local path.
type IO interface {
	UserConfigDir() (string, error)
	DirFS(string) fs.FS
	ReadAll(io.Reader) ([]byte, error)
}

type systemIO struct{}

func (s *systemIO) UserConfigDir() (string, error) {
	return os.UserConfigDir()
}

func (s *systemIO) DirFS(path string) fs.FS {
	return fontfind.LocalDirFS(path)
}

func (s *systemIO) ReadAll(r io.Reader) ([]byte, error) {
	return io.ReadAll(r)
}

// FindLocalFont searches for a locally installed font variant.
//
// If present and configured, FindLocalFont uses the fontconfig
// system (https://www.freedesktop.org/wiki/Software/fontconfig/).
//
// If the fontconfig catalog is absent, it tries the saved macOS then Windows
// catalogs. Only when all are absent does it scan host font folders (OS dependent).
// Use FindLocalFontStrict for verified exact matching without directory fallback.
// Each call loads its own font list; reuse Find's locator to cache initialization.
// io supplies the catalog and selected-font filesystems; nil uses system I/O.
// Directory enumeration still uses the host filesystem through go-findfont.
func FindLocalFont(appkey string, io IO, pattern string, style font.Style, weight font.Weight) (
	fontfind.ScalableFont, error) {
	return (&systemService{}).findLocalFont(appkey, io, pattern, style, weight)
}

func (svc *systemService) findLocalFont(appkey string, io IO, pattern string, style font.Style, weight font.Weight) (fontfind.ScalableFont, error) {
	if io == nil {
		io = &systemIO{}
	}
	r := fontfind.Request{Family: pattern, Weight: float64((int(weight) + 4) * 100), Slant: legacySlant(style)}
	return svc.lookup(context.Background(), appkey, io, r, false)
}

func (svc *systemService) lookup(ctx context.Context, appkey string, host IO, r fontfind.Request, strict bool) (fontfind.ScalableFont, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return failed(r, failure("", "lookup", r.Family, err))
	}
	if strict {
		if err := r.Validate(); err != nil {
			return failed(r, err)
		}
	}
	svc.load(appkey, host)
	if err := ctx.Err(); err != nil {
		return failed(r, failure(svc.catalog.provider, "lookup", r.Family, err))
	}
	if svc.loadErr == nil {
		return svc.selectCatalog(ctx, host, r, strict)
	}
	if strict || svc.catalog.provider != "" || !errors.Is(svc.loadErr, fontfind.ErrNotFound) {
		return failed(r, svc.loadErr)
	}
	// This remains the host-based go-findfont search. No font contents are scanned.
	file, err := findfont.Find(r.Family)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return failed(r, failure(fontfind.ProviderDirectory, "lookup", r.Family, ctxErr))
	}
	if err != nil || file == "" {
		return failed(r, failure(fontfind.ProviderDirectory, "lookup", r.Family, errors.Join(svc.loadErr, fontfind.ErrNotFound, err)))
	}
	f := resource(host, candidate{path: file}, fontfind.ProviderDirectory)
	setSelection(&f, r, fontfind.Attributes{}, fontfind.MatchUnverified, "")
	return f, nil
}

func wrapDirFS(hostio IO, fontpath string) (fs.FS, string, error) {
	d, f := filepath.Split(fontpath)
	if d == "" {
		d = "."
	}
	return hostio.DirFS(d), f, nil
}
