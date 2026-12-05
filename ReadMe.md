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

`Provenance.Provider` records discovery (`fontconfig`, `macos-catalog`, `directory`, `google-fonts`,
`fallback` or `test`); `Source` records byte storage (`local-file`, `download-cache`,
`embedded` or opaque `filesystem`). `Origin` is the selected provider file name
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
`windows`). Without `--catalog`, the command uses the existing config locations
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
