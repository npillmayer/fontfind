package systemfont

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/googlefont"
)

// CatalogInspection describes the existing reader's view of a saved catalog.
// Path retains the supplied IO path; it is not an inferred OS path. Records are
// sorted by resource, family and metadata for deterministic reporting. They
// include unsupported/unverified candidates and Windows aliases; macOS includes
// only enabled, valid typefaces, as in matching. This is not a raw exporter dump.
// There is no claim of catalog freshness or completeness beyond reader checks.
type CatalogInspection struct {
	Provider fontfind.Provider
	Path     string
	Records  []fontfind.CatalogRecord
}

// InspectCatalog reads exactly one explicit saved catalog through host (nil uses
// OS IO). It never opens font resources, enumerates directories, runs exporters
// or accesses the network. macOS weight/slant and legacy fontconfig attributes
// remain unknown. Record problems are data, not operation errors; malformed or
// incomplete catalogs rejected by the existing reader return a zero result.
// Cancellation is checked between synchronous operations. Nil ctx is allowed.
func InspectCatalog(ctx context.Context, source CatalogSource, host IO) (CatalogInspection, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	data, err := readSavedCatalog(ctx, source, host)
	if err != nil {
		return CatalogInspection{}, err
	}
	records, err := inspectCatalogData(source.Provider, data)
	if err = errors.Join(err, ctx.Err()); err != nil {
		return CatalogInspection{}, failure(source.Provider, "inspect catalog", source.Path, err)
	}
	return CatalogInspection{Provider: source.Provider, Path: source.Path, Records: records}, nil
}

// ImportOptions selects a saved source and host destination. Source.Provider is
// required; no format/platform inference is performed. OutputPath and AppKey
// follow RefreshOptions' destination rules, including the default app key.
type ImportOptions struct {
	Source     CatalogSource
	OutputPath string
	AppKey     string
}

// ImportResult describes a published catalog. Entries counts reader records,
// including unsupported/unverified candidates and Windows family aliases.
type ImportResult struct {
	Provider fontfind.Provider
	Path     string
	Entries  int
}

// ImportCatalog reads a saved catalog through host (nil uses OS IO), validates
// it with the existing reader, then publishes exactly those bytes. It neither
// rewrites resource paths nor copies fonts. Importing does not make a catalog
// portable, verify its resources, or upgrade its metadata/support guarantees.
// No exporter, network or font IO occurs. Unsupported entries are preserved.
//
// Destination writes use the host filesystem, never the source IO. Replacement,
// permissions, symlink handling, cancellation, cleanup, concurrency and cached
// locator behavior follow RefreshCatalog. Reading/validation failures also leave
// the prior destination intact; importing a file onto itself is permitted.
// Nil ctx is allowed. All errors return a zero result and preserve their causes.
func ImportCatalog(ctx context.Context, options ImportOptions, host IO) (ImportResult, error) {
	return importCatalog(ctx, options, host, diskRefreshOps())
}

func importCatalog(ctx context.Context, options ImportOptions, host IO, ops refreshOps) (ImportResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return ImportResult{}, err
	}
	if err := validateCatalogSource(options.Source); err != nil {
		return ImportResult{}, err
	}
	destination, err := refreshDestination(RefreshOptions{Provider: options.Source.Provider, OutputPath: options.OutputPath, AppKey: options.AppKey})
	if err != nil {
		return ImportResult{}, err
	}
	if err := checkRefreshTarget(destination); err != nil {
		return ImportResult{}, failure(options.Source.Provider, "import destination", destination, err)
	}
	data, err := readSavedCatalog(ctx, options.Source, host)
	if err != nil {
		return ImportResult{}, err
	}
	records, err := inspectCatalogData(options.Source.Provider, data)
	if err = errors.Join(err, ctx.Err()); err != nil {
		return ImportResult{}, failure(options.Source.Provider, "validate import", options.Source.Path, err)
	}
	result, err := publishCatalog(ctx, options.Source.Provider, destination, data, len(records), "import", ops)
	return ImportResult(result), err
}

func validateCatalogSource(source CatalogSource) error {
	if (parser(source.Provider) == nil && source.Provider != fontfind.ProviderGoogleFonts) || strings.TrimSpace(source.Path) == "" {
		return fmt.Errorf("%w: catalog needs a supported provider and path", fontfind.ErrInvalidRequest)
	}
	return nil
}

func readSavedCatalog(ctx context.Context, source CatalogSource, host IO) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateCatalogSource(source); err != nil {
		return nil, err
	}
	if host == nil {
		host = &systemIO{}
	}
	dir, name := filepath.Split(source.Path)
	if dir == "" {
		dir = "."
	}
	fsys := host.DirFS(dir)
	var data []byte
	var err error
	if readFS, ok := fsys.(fs.ReadFileFS); ok {
		data, err = readFS.ReadFile(name)
	} else {
		var file fs.File
		file, err = fsys.Open(name)
		if err == nil {
			data, err = host.ReadAll(file)
			err = errors.Join(err, file.Close())
		}
	}
	if err = errors.Join(err, ctx.Err()); err != nil {
		return nil, failure(source.Provider, "read catalog", source.Path, err)
	}
	return bytes.Clone(data), nil
}

func inspectCatalogData(provider fontfind.Provider, data []byte) ([]fontfind.CatalogRecord, error) {
	var records []fontfind.CatalogRecord
	if provider == fontfind.ProviderGoogleFonts {
		var err error
		records, err = googlefont.InspectCatalog(data)
		if err != nil {
			return nil, err
		}
	} else {
		entries, err := parser(provider)(data)
		if err != nil {
			return nil, err
		}
		records = make([]fontfind.CatalogRecord, 0, len(entries))
		for _, c := range entries {
			problem := c.problem
			if problem == nil && !c.supportKnown {
				problem = fmt.Errorf("%w: targeted font inspection required", fontfind.ErrUnverified)
			}
			records = append(records, fontfind.CatalogRecord{Resource: c.path, Attributes: c.attributes, Scope: c.scope, TypefaceName: c.macTypefaceName, Problem: problem})
		}
	}
	problemText := func(err error) string {
		if err == nil {
			return ""
		}
		return err.Error()
	}
	slices.SortFunc(records, func(a, b fontfind.CatalogRecord) int {
		return cmp.Or(cmp.Compare(a.Resource, b.Resource), cmp.Compare(a.Attributes.Family, b.Attributes.Family),
			cmp.Compare(a.TypefaceName, b.TypefaceName), cmp.Compare(a.Attributes.Weight, b.Attributes.Weight),
			cmp.Compare(a.Attributes.Slant, b.Attributes.Slant), cmp.Compare(a.Scope, b.Scope), cmp.Compare(problemText(a.Problem), problemText(b.Problem)))
	})
	return records, nil
}
