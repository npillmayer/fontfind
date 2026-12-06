# fontfind

## Mission Statement

`fontfind`: "I want to find and obtain a certain font".

  - "find": discover on my local computer or with Google fonts
  - "obtain": cache it and load it
  - "a certain": selected by a couple of criteria
  - "font": a single concrete instantiated font

Discovery of fonts is done via catalogs. We use `fontconfig` for systems where it's available, and
system-specific solutions on Windows and MacOS. Catalogs and their management and usage are
central to `fontfind`.

This package offers library types and functions, as well as a CLI.

The CLI 

  - manage catalogs
  - locate font by descriptor / criteria input files
  - locate single fonts, font collections, online-fonts (Google)
  - cache fonts in system-wide location, or project-specific folder
  - extract concrete static font from collection, and from variable font

Font-discovery is a inherently non-exact process. Different foundries use different names,
specifications, weights, etc.  We will only care for 4 levels of confidence for a match:

  - HIGH
  - MODERATE
  - LOW
  - NONE

Users will use input-descriptors as a request for locating a font. We will align criteria 
into equivalence-buckets.

Example:

  - name: Helvetica, sans serif
  - weight: 400, semi, bold

values have to be ordered from most specific to less. For the example above, the user is
requesting a Helvetica font if available, another sans serif otherwise. The font weight
should be 400 if available, otherwise semi(-bold), otherwise bold.

## Usage

`fontfind` is a Go package for discovering and loading scalable fonts from multiple sources.

The package is built around one practical goal: given a font request (`family pattern`, `style`, `weight`), return a usable font resource that can be loaded as bytes. Resolution is provider-based and can combine:

- embedded fallback fonts
- local/system fonts
- Google Fonts (with local caching)

Clients may bring their own font-search providers, which must be of function type
`locate.FontLocator`.

The resolver pipeline is cache-backed (see sub-package `fontregistry`) and designed so callers can still receive a fallback font object even when the requested font cannot be found.

## Installation

```bash
go get github.com/npillmayer/fontfind
```

## API Overview

### Core types (`package fontfind`)

- `Descriptor`: describes a requested font (`Pattern`, `Style`, `Weight`)
- `Request`: strict literal family, numeric OpenType/CSS `Weight` (1..1000), and `Slant`
- `ScalableFont`: describes a resolved font variant and where to load it from
- `NullFont`: zero-value marker used for unresolved results
- `FallbackFont()`: returns packaged default fallback (`Go-Regular.otf`)

`ScalableFont` is a container for the location of the font's binary data. 
It is not to be used as a font directly, but rather holds the information how the
binary font data may be obtained.
`ScalableFont` properties/methods are:

- `Name`
- `ReadFontData() ([]byte, error)` // clients use this to load font data
- `Path() string`
- `LocalPath() (string, bool)` // optional absolute OS backing path
- `Provenance() fontfind.Provenance` // provider, byte source and selected origin
- `Match() fontfind.MatchInfo` // requested and actual attributes, match quality and evidence
- `SetFS(fs fs.FS, path string)` // binds bytes and clears previous provider information
- `SetFSWithProvenance(fs fs.FS, path string, provenance fontfind.Provenance)` // for providers

`Path()` stays relative to the retained filesystem. `LocalPath()` separately
reports a known absolute OS path, including a downloaded Google Fonts cache file.
Embedded and virtual resources have no local path; an unknown path does not
prevent `ReadFontData()`. Both accessors perform no I/O.

`Provenance.Provider` records discovery (`fontconfig`, `macos-catalog`, `windows-catalog`, `directory`, `google-fonts`,
`fallback` or `test`); `Source` records byte storage (`local-file`, `download-cache`,
`managed-cache`, `remote`, `prepared`, `embedded` or opaque `filesystem`). `Origin` is the selected provider file name
or URL, not a confirmed OS path or a promise of an exact family/variant match.
The pipeline and registry retain this information on cache hits.

Custom filesystems may implement `fontfind.LocalPathFS` to explicitly map their
resources to OS files. `fontfind.LocalDirFS(root)` supplies that capability for
OS directories and anchors relative roots at construction. Bare `os.DirFS` and
arbitrary injected filesystems are opaque; their private roots are never guessed.
Replacing the filesystem/path clears old provenance. Symlink paths are preserved;
use `os.Stat` and `os.SameFile` to check aliases. Paths do not pin file contents,
cache lifetime or a font version.

Strict installed-font matching uses `systemfont.FindStrict` and
`locate.NewStrictResolverPipeline`. `Match().Actual` supplies selected family,
numeric weight and slant, independently of the request. `Match().IsExact(request)`
checks verified exact attributes; unknown values remain unknown. `WeightLabel`
derives a display label without replacing the numeric weight. Replacing the
resource also clears match metadata.

Fontconfig and the saved Windows/WPF catalog use trusted numeric catalog metadata.
`fontfind.WriteWindowsExporter(dir)` writes the embedded PowerShell exporter and
its sibling module without a source checkout, returning the script's absolute
path. Running it remains an explicit application/user action; the module has no
cgo dependency. The saved macOS catalog supplies family/path, with weight/slant
read only from that family's files. Directory
results remain explicitly unverified. See the
[catalog export and strict API documentation](locate/systemfont/ReadMe.md).

### Ordered matching (`package matching`)

`matching.Match(ctx, request, entries)` ranks supplied catalog entries by ordered
family, slant and weight preferences. It returns the selected resource, actual
attributes, `HIGH`/`MODERATE`/`LOW`/`NONE` confidence and a short explanation.
Family preferences try exact then substring matches; named weight buckets and
known generic-family memberships are supported. Unknown metadata stays unknown.

The operation performs no IO. Entries supply metadata and supported static
resources. `systemfont.MatchCatalogs` connects the existing saved fontconfig,
macOS and Windows catalogs to this matcher. The result
retains the resource's filesystem and provenance, and can be loaded explicitly
with `ReadFontData()`. The strict API remains separate and unchanged. See the
[matching API and agreed examples](doc/tyse-font-discovery-and-instancing.md#first-matching-operation-implemented).

### CLI: `fontfind find`

```sh
go build -o /tmp/fontfind ./cmd/fontfind
/tmp/fontfind find --catalog fontconfig:/path/fontlist.txt \
  --family Helvetica --family Arial --weight 400 --weight semi --json
```

Repeat `--catalog FORMAT:FILE` for ordered saved sources (`fontconfig`, `macos`,
`windows`, `google`). Without `--catalog`, the command uses the existing installed-catalog config locations
under `--app-key fontfind`. Repeat preference flags in priority order; commas
stay literal. `--descriptor FILE` reads a JSON descriptor instead:

```json
{"name":["Helvetica","Arial","sans-serif"],"weight":[400,"semi"],"slant":["upright","italic"]}
```

`--generics FILE` supplies explicit family classifications, for example
`{"Helvetica Neue":["sans-serif"]}`. macOS inspection requires named families
or known generic members and reads only their files. The command performs no
directory scanning, catalog refresh or downloads. Collection and variable fonts
remain unsupported in this increment.

Exit codes are 0 for a selection (including `LOW`), 1 for `NONE`, and 2 for errors.
JSON reports unknown actual values as `null` and omits unavailable local paths.
Without `--json`, output is human-readable. See the
[adapter API, descriptor schema and error policy](doc/tyse-font-discovery-and-instancing.md#saved-catalog-adapter-and-cli-implemented).

### Obtaining and exporting static fonts

`fontfind.Obtain(ctx, selected)` reads a `ScalableFont` through its retained
filesystem and returns an `*ObtainedFont` snapshot. It accepts supported static
TrueType/OpenType-CFF bytes; collections, variable fonts and malformed files
produce errors. `Bytes()` returns a caller-owned copy, `Size()` reports its byte
count, and `Source()` retains the original resource/provenance. Later source
changes do not change the snapshot. Match confidence and attributes stay as
reported by the catalog.

`obtained.Export(ctx, destination)` writes the snapshot to a new local file and
returns its absolute path. The parent must exist. Existing files and symlinks
are never overwritten. Export publishes a completed mode-0600 file atomically
using a hard link, so the destination filesystem must support hard links.

The CLI uses the same catalog and preference flags for `obtain` and `export`:

```sh
/tmp/fontfind obtain --catalog fontconfig:/path/fontlist.txt --descriptor request.json --json
/tmp/fontfind export --catalog fontconfig:/path/fontlist.txt --descriptor request.json \
  --output project-fonts/selected.otf --json
```

`obtain` loads the font in memory and reports its byte count. `export` also saves
it at `--output FILE`. JSON adds `obtained.byte_count` and `obtained.exported_path`
for an export; source paths/provenance remain separate. Exit 0 means completion,
1 means no match, and 2 means an error. Managed caching and explicit Google
downloads are described below; collections/variable fonts still require preparation.
See the
[obtaining/export contract and controlled tests](doc/tyse-font-discovery-and-instancing.md#static-obtaining-and-exporting-implemented).

### Explicit catalog refresh

```sh
/tmp/fontfind catalog refresh --provider fontconfig --app-key fontfind --json
/tmp/fontfind catalog refresh --provider macos --output saved/fonts.json
/tmp/fontfind catalog refresh --provider windows --app-key myapp --timeout 5m
```

The provider is required. Refresh explicitly runs `fc-list`, `system_profiler`
or the embedded Windows PowerShell/WPF exporter, then validates the output with
the existing reader before replacing the catalog. Parents are created as needed.
Command, validation and staging failures leave the previous catalog intact.
Unsupported candidates remain in the catalog for strict lookup to reject.
Ordinary lookup, obtaining and font export never run an exporter.

The library API is `systemfont.RefreshCatalog(ctx, options, runner)`. A nil runner
uses the local OS commands; custom runners support controlled execution/tests.
`RefreshOptions` selects a provider and either an output file or an app key;
`RefreshResult` reports the provider, absolute saved path and reader-entry count.
Windows needs no checkout: refresh stages the embedded exporter automatically.
Only explicit Windows refresh requires PowerShell/WPF; the module stays pure Go.

Refresh returns CLI exit 0 on success (including an empty catalog), and 2 on
failure. `--timeout` defaults to two minutes. Cached strict locators/registries
must be recreated after refresh; `MatchCatalogs` reloads on each call. See the
[refresh contract](doc/tyse-font-discovery-and-instancing.md#explicit-catalog-refresh-implemented)
for path handling, replacement guarantees and controlled tests.

### Catalog import and inspection

```sh
fontfind catalog inspect --provider macos --input saved/fonts.json --json
fontfind catalog import --provider windows --input exported/fonts.json --app-key myapp
fontfind catalog import --provider google --input saved/google.json --output project/google.json
```

`systemfont.InspectCatalog(ctx, source, hostIO)` reports the saved reader's
records and their metadata problems without opening fonts. Unknown weights and
slants remain unknown; CLI JSON uses `null`. The reported resource paths/URLs
are catalog facts, not confirmed local paths. Top-level `fontfind inspect`
continues to inspect a font file; `catalog inspect` inspects saved metadata.

`systemfont.ImportCatalog(ctx, options, hostIO)` validates a saved catalog and
publishes its exact original bytes using refresh's destination and replacement
rules. Unsupported entries remain present, and resource paths are never rewritten.
Source IO may be virtual; destination writes use the host filesystem. All four
providers are supported without executing exporters or accessing the network.
Both commands exit 0 on success (including empty catalogs and inspection
diagnostics), or 2 on error. See the
[import and inspection contract](doc/tyse-font-discovery-and-instancing.md#catalog-import-and-inspection-implemented).

### Managed caching and Google Fonts

```go
cache, err := fontfind.NewCache(fontfind.CacheOptions{Directory: "project-fonts/cache"})
cached, err := cache.Obtain(ctx, selected.Font) // local, embedded or virtual source
// For a remote Google catalog selection:
cached, err = googlefont.Obtain(ctx, selected.Font, cache, googlefont.DownloadOptions{
    AllowDownload: true,
})
// cached.Font is a validated snapshot; cached.Path is its managed local file.
```

Use `CacheOptions{AppKey: "myapp"}` for
`os.UserCacheDir()/myapp/fonts/managed-v1`; neither option defaults to app key
`fontfind`. `cache.Store(ctx, snapshot)` stores an already obtained font. Objects
are content-addressed, verified on reuse and published atomically using hard
links. Original resources remain unchanged. Corruption is an error; no implicit
repair, eviction or legacy-cache migration occurs.

```sh
# Requires GOOGLE_FONTS_API_KEY; fetches catalog metadata only.
fontfind catalog refresh --provider google --output catalogs/google.json --json
fontfind find --catalog google:catalogs/google.json --family Roboto --weight 400 --json
fontfind obtain --catalog google:catalogs/google.json --family Roboto --weight 400 \
  --cache-dir project-fonts/cache --download --json
fontfind export --catalog google:catalogs/google.json --family Roboto --weight 400 \
  --cache-dir project-fonts/cache --output project-fonts/Roboto.ttf
```

`find` reads saved Google metadata without HTTP or cache writes. Google is an
explicit source, never an installed-font fallback. `obtain`/`export` require
`--download` only on a Google cache miss; later hits work offline without an API
key. They validate downloaded static fonts before publishing cache entries.
Google resources report source `remote` before obtaining and `download-cache`
with a confirmed local path afterward, preserving their selected URL origin.

Local obtaining remains in-memory unless `--cache`, `--cache-dir` or
`--cache-app-key` is supplied. Directory and cache app key are exclusive; the
cache app key defaults to `fontfind` independently of the catalog app key.
JSON adds `obtained.cached_path` and `obtained.cache_hit`; local/virtual input
provenance remains separate from its cached copy. See the
[managed cache and Google contract](doc/tyse-font-discovery-and-instancing.md#managed-caching-and-google-fonts-implemented)
for limits, failures, concurrency and controlled tests.

### Explicit collection extraction and variable instancing

```go
info, err := fontfind.InspectFont(ctx, source)
face := 2 // chosen from info.Faces; required for a collection, including face zero
prepared, err := fontfind.Prepare(ctx, source, fontfind.PrepareOptions{
    FaceIndex: &face,
    Axes: map[string]float64{"wght": 700, "wdth": 125},
    FontTools: &fontfind.FontToolsBackend{Python: "/path/to/python"},
    Cache: cache, // optional
})
path, err := prepared.Font.Export(ctx, "project-fonts/concrete.ttf")
```

Inspection reads one explicit resource without helpers. Static TrueType/CFF
collection extraction is pure Go. Variable TrueType instancing uses an explicitly
configured interpreter with FontTools 4.51.0 or later; nothing is installed
automatically. Every omitted axis is pinned to its font-defined default. Unknown,
non-finite and out-of-range coordinates are errors. CFF2, VARC and variable color/
bitmap fonts remain unsupported. Output is validated as a standalone static font.

```sh
fontfind inspect --input selected.ttc --json
fontfind prepare --input selected.ttc --face 1 --output concrete.otf --json
fontfind prepare --input variable.ttf --axis wght=700 --axis wdth=125 \
  --fonttools-python /path/to/python --cache-dir project-fonts/cache \
  --output project-fonts/concrete.ttf --json
```

`PreparedFont` retains the original source separately from the concrete output,
actual metadata, face, full axis tuple and backend version. Preparation-cache keys
include source bytes, face, coordinates and backend version. No strict match
metadata or confidence is invented. `MatchCatalogs` and the strict APIs remain
static-only; they never invoke preparation implicitly. See the
[preparation contract and controlled tests](doc/tyse-font-discovery-and-instancing.md#targeted-extraction-and-instancing-implemented).

### Preparation-aware catalog matching

`systemfont.MatchCatalogsForPreparation` opts into collection/variable selections.
It uses the same descriptor preferences and catalog options as `MatchCatalogs`,
plus `systemfont.PreparationOptions{Axes: ...}` for explicit axis constraints.
It inspects relevant catalog files, without running helpers or downloading fonts.
Family preferences are required; unknown generic membership cannot trigger reads
of every font. Google catalogs continue to supply ordinary static variants.
macOS collections require enabled typeface `_name` records that uniquely identify
file PostScript names; family equality alone cannot admit disabled siblings.
Unresolved or malformed enabled faces remain errors even beside a valid match.

```go
result, err := systemfont.MatchCatalogsForPreparation(ctx, request, catalogs,
    systemfont.PreparationOptions{Axes: map[string]float64{"wdth": 100}}, nil)
// After checking err and result.Confidence:
if result.Preparation != nil {
    prepared, err := result.Preparation.Prepare(ctx, result.Font,
        &fontfind.FontToolsBackend{Python: "/path/to/python"}, cache)
    // prepared.Font contains the concrete static font.
    _ = prepared
    _ = err
}
// Without a preparation plan, use ordinary Obtain (googlefont.Obtain for remote).
```

Plans report the selected face and full axis tuple, and bind execution to the
inspected source digest. Numeric weight preferences choose exact `wght` values;
weight buckets choose the supported value nearest their center. Explicit axes
are hard constraints, never clamped. Matching confidence describes the planned
selection; later preparation errors remain errors.

```sh
fontfind find --prepare --catalog fontconfig:fontlist.txt \
  --family Example --weight bold --json
fontfind export --prepare --catalog macos:fonts.json \
  --family Example --weight 700 --axis wdth=100 \
  --fonttools-python /path/to/python --cache-dir project-fonts/cache \
  --output project-fonts/concrete.ttf --json
```

The CLI requires `--prepare` to admit these candidates. `find` reports the plan;
`obtain`/`export` execute it, with an explicit interpreter for variable fonts.
JSON keeps the original resource and planned match separate from the prepared
output's resource, attributes and backend under `obtained`. See the
[matching rules and controlled tests](doc/tyse-font-discovery-and-instancing.md#preparation-aware-catalog-matching-implemented).

### Resolution API (`package locate`)

- `ResolveFontLoc(desc, resolvers...) FontPromise`
- `ResolveFontLocWithContext(ctx, desc, resolvers...) FontPromise`

`FontPromise`:

- `Font() (fontfind.ScalableFont, error)`
- `FontWithContext(ctx) (fontfind.ScalableFont, error)`

Custom pipeline API:

- `type locate.FontRegistry`
- `type locate.ResolverPipeline`
- `locate.NewResolverPipeline(reg, resolvers...)`
- `(ResolverPipeline).Resolve(ctx, desc)`
- `locate.NewStrictResolverPipeline(reg, strictResolvers...)`
- `(StrictResolverPipeline).Resolve(ctx, request)`

Resolution behavior:

1. Normalize descriptor to registry key.
2. Try registry cache (`fontregistry.GlobalRegistry().GetFont`).
3. Run resolvers in provided order on cache miss.
4. Cache successful hits.
5. Return registry fallback font with an error if all resolvers fail.

By default, `ResolveFontLoc*` uses the global registry singleton.
If you need per-client cache isolation, build a pipeline with your own registry.
Strict requests use separate cache keys and validate selected attributes on hits.
Failed resolution preserves wrapped provider causes through `errors.Is`/`errors.As`;
a returned fallback never turns failure into successful strict resolution.

### Resolver providers

- `locate/fallbackfont`: embedded packaged fonts (`Find`, `Default`)
- `locate/systemfont`: local/system lookup (`Find`, `FindLocalFont`)
- `locate/googlefont`: Google Fonts lookup + cache (`Find`, `FindGoogleFont`)

See the documentation in the sub-packages for more details.

## Examples

### 1. General app font resolution

This example will search for: system fonts -> embedded fallback fonts, i.e.
[Go fonts](https://go.dev/blog/go-fonts).

```go
desc := fontfind.Descriptor{
	Pattern: "Noto Sans",
	Style:   font.StyleNormal,
	Weight:  font.WeightNormal,
}

system := systemfont.Find("myapp", USE_SYSTEM_IO)
fallback := fallbackfont.Find()

promise := locate.ResolveFontLoc(desc, system, fallback)
// …
font, err := promise.Font()
if err != nil {
	// err may be non-nil while font is still a usable fallback font
	log.Printf("font lookup degraded: %v", err)
}

data, err := font.ReadFontData()
if err != nil {
	log.Fatal(err)
}
fmt.Printf("resolved %s (%s), %d bytes\n", sf.Name, sf.Path(), len(data))
```

### 2. Timeout-aware async resolution

Use a context-aware resolver and wait with cancellation/deadline control.

```go
desc := fontfind.Descriptor{
	Pattern: "Any",
	Style:   font.StyleNormal,
	Weight:  font.WeightNormal,
}

myLongRunningResolver := …   // client-provided resolver

ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
defer cancel()

promise := locate.ResolveFontLocWithContext(ctx, desc, myLongRunningResolver)
_, err := promise.FontWithContext(ctx)
fmt.Println("result:", err) // context deadline exceeded
```

### 3. Client-owned registry (cache isolation)

```go
type myRegistry struct { /* implement locate.FontRegistry */ }

reg := &myRegistry{}
pipeline := locate.NewResolverPipeline(reg, systemResolver, fallbackResolver)
sf, err := pipeline.Resolve(context.Background(), desc).Font()
```

### 4. Embedded-only/offline deployments

For fully offline systems, use only the fallback resolver:

```go
desc := fontfind.Descriptor{
	Pattern: "Go",
	Style: font.StyleNormal,
	Weight: font.WeightNormal
}
promise := locate.ResolveFontLoc(desc, fallbackfont.Find())
font, err := promise.Font()
```

This will return a packaged
[Go font](https://go.dev/blog/go-fonts).

## Notes

- Google Fonts access requires a valid Google API key (`GOOGLE_FONTS_API_KEY`) for live directory fetches.
- TTC (`*.ttc`) handling is not yet implemented.

## License

BSD 3-Clause. See `LICENSE` file in the top-level directory.
