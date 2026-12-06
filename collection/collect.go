package collection

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/internal/fontcache"
	"github.com/npillmayer/fontfind/locate/googlefont"
	"github.com/npillmayer/fontfind/locate/systemfont"
	"github.com/npillmayer/fontfind/matching"
)

// Options grants capabilities separately from the requirements. A nil Cache
// disables local caching; Google selections require an initialized cache, even
// for offline reuse. Prepare opts into targeted extraction/instancing; FontTools
// additionally grants external execution. No catalog refresh or scan is performed.
type Options struct {
	// OutputDir is the required host project directory; it is created if absent.
	OutputDir string
	// Catalogs configures only sources using Find; explicit paths need no catalog.
	Catalogs systemfont.MatchOptions
	// Prepare admits collection extraction and variable-font instancing.
	Prepare bool
	// FontTools supplies the explicit interpreter for variable preparation.
	FontTools *fontfind.FontToolsBackend
	// Cache optionally persists obtained/prepared bytes outside the project.
	Cache *fontfind.Cache
	// Download grants Google network access only when AllowDownload is true.
	Download googlefont.DownloadOptions
	// Prune requires a quiet project: no readers or saved older mappings may
	// still depend on obsolete owned files. Ordinary runs retain those files.
	Prune bool
}

// Publication reports whether the complete project mapping is usable after a
// call, independently of any later cleanup error.
type Publication string

const (
	// NotPublished means this call did not establish a complete mapping. Any
	// previous mapping remains available; complete unreferenced fonts may remain.
	NotPublished Publication = "not-published"
	// Published means this call replaced fonts.yaml with a complete mapping.
	Published Publication = "published"
	// Unchanged means the complete mapping was verified and required no rewrite.
	Unchanged Publication = "unchanged"
)

var (
	// ErrNoMatch identifies an unsatisfied Find requirement. Other operational
	// errors may be joined with it; inspect the full error before reporting a miss.
	ErrNoMatch = errors.New("collection requirement has no matching font")
	// ErrBusy means the project lock already exists. Interrupted locks require
	// explicit removal after the caller has confirmed that no collection is active.
	ErrBusy = errors.New("project collection is busy")
)

// Result is meaningful even alongside an error. Published/Unchanged means the
// complete mapping is usable; subsequent cleanup failure never rolls it back.
// File lists contain unique project-relative paths; Entries retain input order
// (default, fallbacks, rules) and can share paths. Partial lists on failure are
// diagnostic only. MappingPath is an absolute host path, not a source IO path.
type Result struct {
	Publication Publication `json:"publication"`
	MappingPath string      `json:"mapping_path"`
	Entries     []Entry     `json:"entries"`
	Created     []string    `json:"created"`
	Reused      []string    `json:"reused"`
	Pruned      []string    `json:"pruned"`
}

// Resource distinguishes the original selection from the obtained/prepared
// storage. LocalPath is present only for a filesystem with that capability.
type Resource struct {
	Path      string                     `json:"path"`
	LocalPath string                     `json:"local_path,omitempty"`
	Provider  fontfind.Provider          `json:"provider"`
	Source    fontfind.Source            `json:"source"`
	Origin    string                     `json:"origin"`
	Scope     fontfind.RegistrationScope `json:"scope,omitempty"`
}

// Actual preserves unknown catalog fields as nil (JSON null).
type Actual struct {
	Family *string         `json:"family"`
	Weight *float64        `json:"weight"`
	Slant  *fontfind.Slant `json:"slant"`
}

// Selection reports catalog matching independently of subsequent preparation.
type Selection struct {
	Actual      Actual              `json:"actual"`
	Confidence  matching.Confidence `json:"confidence"`
	Explanation string              `json:"explanation"`
}

// Preparation reports concrete output metadata, a zero-based source face and
// the complete axis tuple. Its Actual may differ from the selected catalog data.
type Preparation struct {
	Actual  Actual                    `json:"actual"`
	Face    int                       `json:"face"`
	Axes    []fontfind.AxisCoordinate `json:"axes,omitempty"`
	Backend string                    `json:"backend"`
}

// Entry reports one requirement. Source is the original resource; Resource is
// its obtained/prepared storage. Path is the project-relative published font.
// Several requirements may share Path when their output bytes are identical.
type Entry struct {
	// Requirement is "default", "fallbacks[N]" or "rules[N]", with zero-based N.
	Requirement string   `json:"requirement"`
	Path        string   `json:"path"`
	Source      Resource `json:"source"`
	Resource    Resource `json:"resource"`
	// Match is nil for explicit paths, never a fabricated HIGH/NONE match.
	Match       *Selection   `json:"match"`
	Preparation *Preparation `json:"preparation,omitempty"`
	CachePath   string       `json:"cache_path,omitempty"`
	// CacheHit is nil when no managed cache was used.
	CacheHit *bool `json:"cache_hit,omitempty"`
}

func actual(a fontfind.Attributes) Actual {
	r := Actual{}
	if a.Family != "" {
		r.Family = &a.Family
	}
	if a.Weight != 0 {
		r.Weight = &a.Weight
	}
	if a.Slant != "" {
		r.Slant = &a.Slant
	}
	return r
}
func describe(f fontfind.ScalableFont) Resource {
	p := f.Provenance()
	local, _ := f.LocalPath()
	return Resource{Path: f.Path(), LocalPath: local, Provider: p.Provider, Source: p.Source, Origin: p.Origin, Scope: p.Scope}
}

// Collect obtains every declared font before publishing a mapping. Immutable
// content-named fonts are verified/reused or created without overwrite, ownership
// is persisted conservatively, and fonts.yaml is replaced last. Normal runs
// retain obsolete fonts. Source reads use host; project writes use OS IO.
//
// One operation holds an exclusive .fontfind-collect.lock directory in the
// canonical project root. Interrupted locks are never stolen: after confirming
// no operation is active, explicitly remove that empty directory to recover.
// Do not rename or modify the project concurrently. Publication requires hard
// links and same-directory rename; no cross-platform crash durability is promised.
// Nil ctx/host use background context/OS IO. Strict APIs are unaffected.
func Collect(ctx context.Context, requirements Requirements, options Options, host systemfont.IO) (Result, error) {
	return collect(contextOrBackground(ctx), requirements, options, ioOrDisk(host), diskOps())
}

func collect(ctx context.Context, req Requirements, options Options, host systemfont.IO, ops operations) (result Result, err error) {
	result = Result{Publication: NotPublished, Entries: []Entry{}, Created: []string{}, Reused: []string{}, Pruned: []string{}}
	defer func() {
		if err != nil && result.Publication != NotPublished {
			err = fmt.Errorf("collection %s at %q; subsequent failure: %w", result.Publication, result.MappingPath, err)
		}
	}()
	if err = ctx.Err(); err != nil {
		return
	}
	if err = req.validate(); err != nil {
		err = fmt.Errorf("%w: %v", fontfind.ErrInvalidRequest, err)
		return
	}
	if strings.TrimSpace(options.OutputDir) == "" {
		err = fmt.Errorf("%w: output directory required", fontfind.ErrInvalidRequest)
		return
	}
	if !options.Prepare && options.FontTools != nil {
		err = fmt.Errorf("%w: FontTools requires Prepare", fontfind.ErrInvalidRequest)
		return
	}
	for _, entry := range req.entries() {
		if !options.Prepare && (entry.source.Face != nil || len(entry.source.Axes) != 0) {
			err = fmt.Errorf("%w: %s: face/axes require Prepare", fontfind.ErrInvalidRequest, entry.id)
			return
		}
		if entry.source.Path != "" && !filepath.IsAbs(entry.source.Path) && req.BaseDir == "" {
			err = fmt.Errorf("%w: relative source paths require BaseDir", fontfind.ErrInvalidRequest)
			return
		}
	}
	root, e := projectDirectory(options.OutputDir)
	if e != nil {
		err = e
		return
	}
	result.MappingPath = filepath.Join(root, "fonts.yaml")
	lock := filepath.Join(root, ".fontfind-collect.lock")
	if e = os.Mkdir(lock, 0700); e != nil {
		if os.IsExist(e) {
			err = fmt.Errorf("%w: %q; recover an interrupted lock only after confirming no collection is active", ErrBusy, lock)
		} else {
			err = e
		}
		return
	}
	defer func() { err = errors.Join(err, ops.remove(lock)) }()
	fontDir := filepath.Join(root, "fonts")
	if err = regularDirectory(fontDir); err != nil {
		return
	}
	oldMapping, e := readMapping(result.MappingPath)
	if e != nil {
		err = e
		return
	}
	inventoryPath := filepath.Join(fontDir, ".fontfind-owned.json")
	owned, oldInventory, e := readInventory(inventoryPath)
	if e != nil {
		err = e
		return
	}
	protected := []string{}
	addProtected := func(f fontfind.ScalableFont) {
		if p, ok := f.LocalPath(); ok {
			protected = append(protected, p)
		}
	}
	for _, filename := range append([]string{req.Filename}, catalogPaths(options.Catalogs)...) {
		if filename != "" {
			f, e := resource(filename, host)
			if e != nil {
				err = e
				return
			}
			addProtected(f)
		}
	}
	// Reject input aliases of mutable metadata before obtaining or caching.
	for _, entry := range req.entries() {
		if entry.source.Path != "" {
			f, e := pathSource(req, entry.source, host)
			if e != nil {
				err = e
				return
			}
			addProtected(f)
		}
	}
	if err = protectMetadata(result.MappingPath, inventoryPath, protected); err != nil {
		return
	}
	fonts := map[string][]byte{}
	for _, entry := range req.entries() {
		var report Entry
		var obtained *fontfind.ObtainedFont
		var source fontfind.ScalableFont
		report, obtained, source, e = obtainEntry(ctx, req, entry, options, host)
		if e != nil {
			err = fmt.Errorf("%s: %w", entry.id, e)
			return
		}
		addProtected(source)
		if err = protectMetadata(result.MappingPath, inventoryPath, protected); err != nil {
			return
		}
		data := obtained.Bytes()
		ext := ".ttf"
		if string(data[:4]) == "OTTO" {
			ext = ".otf"
		}
		name := "fontfind-" + fontcache.Digest(data) + ext
		report.Path = "fonts/" + name
		fonts[name] = data
		result.Entries = append(result.Entries, report)
	}
	if err = ctx.Err(); err != nil {
		return
	}
	newMapping, e := encodeMapping(req, result.Entries)
	if e != nil {
		err = e
		return
	}
	if err = publish(ctx, root, fonts, newMapping, oldMapping, owned, oldInventory, protected, options.Prune, &result, ops); err != nil {
		return
	}
	return
}
func catalogPaths(options systemfont.MatchOptions) []string {
	var paths []string
	for _, c := range options.Catalogs {
		paths = append(paths, c.Path)
	}
	return paths
}
func pathSource(req Requirements, s Source, host systemfont.IO) (fontfind.ScalableFont, error) {
	p := s.Path
	if !filepath.IsAbs(p) {
		p = appendPath(req.BaseDir, p)
	}
	return resource(p, host)
}
func obtainEntry(ctx context.Context, req Requirements, item requirement, options Options, host systemfont.IO) (Entry, *fontfind.ObtainedFont, fontfind.ScalableFont, error) {
	r := Entry{Requirement: item.id}
	var source fontfind.ScalableFont
	var plan *fontfind.PreparationPlan
	var err error
	if item.source.Find != nil {
		var m matching.Result
		if options.Prepare {
			m, err = systemfont.MatchCatalogsForPreparation(ctx, *item.source.Find, options.Catalogs, systemfont.PreparationOptions{Axes: item.source.Axes}, host)
		} else {
			m, err = systemfont.MatchCatalogs(ctx, *item.source.Find, options.Catalogs, host)
		}
		if err != nil {
			return r, nil, source, err
		}
		if m.Confidence == matching.None {
			return r, nil, source, ErrNoMatch
		}
		source, plan = m.Font, m.Preparation
		r.Match = &Selection{Actual: actual(m.Actual), Confidence: m.Confidence, Explanation: m.Explanation}
	} else {
		source, err = pathSource(req, item.source, host)
		if err != nil {
			return r, nil, source, err
		}
	}
	r.Source = describe(source)
	var obtained *fontfind.ObtainedFont
	var prepared *fontfind.PreparedFont
	var cached fontfind.CacheResult
	switch {
	case plan != nil:
		prepared, err = plan.Prepare(ctx, source, options.FontTools, options.Cache)
	case item.source.Find == nil && options.Prepare:
		prepared, err = fontfind.Prepare(ctx, source, fontfind.PrepareOptions{FaceIndex: item.source.Face, Axes: item.source.Axes, FontTools: options.FontTools, Cache: options.Cache})
	case source.Provenance().Source == fontfind.SourceRemote:
		cached, err = googlefont.Obtain(ctx, source, options.Cache, options.Download)
		obtained = cached.Font
	case options.Cache != nil:
		cached, err = options.Cache.Obtain(ctx, source)
		obtained = cached.Font
	default:
		obtained, err = fontfind.Obtain(ctx, source)
	}
	if err != nil {
		return r, nil, source, err
	}
	if prepared != nil {
		obtained = prepared.Font
		r.Preparation = &Preparation{Actual: actual(prepared.Actual), Face: prepared.FaceIndex, Axes: prepared.Axes, Backend: prepared.Backend}
		if prepared.CachePath != "" {
			r.CachePath, r.CacheHit = prepared.CachePath, &prepared.CacheHit
		}
	} else if cached.Path != "" {
		r.CachePath, r.CacheHit = cached.Path, &cached.Hit
	}
	r.Resource = describe(obtained.Source())
	return r, obtained, source, ctx.Err()
}
