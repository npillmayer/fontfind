# systemfont

## Purpose

`systemfont` resolves installed fonts from saved catalogs. Strict lookup requires
an exact literal family, numeric OpenType/CSS weight and slant. Best-effort lookup
also supports unverified directory results. Neither lookup runs an exporter.

## API

- `FindStrict(appkey, io) locate.StrictFontLocator`
- `FindLocalFontStrict(ctx, appkey, io, request) (fontfind.ScalableFont, error)`
- `Find(appkey, io) locate.FontLocator` (legacy best effort)
- `FindLocalFont(appkey, io, pattern, style, weight) (fontfind.ScalableFont, error)`
- `type IO` (injected config and font-file access; nil means system IO)

```go
request := fontfind.Request{
	Family: "Noto Sans",
	Weight: 600, // OpenType/CSS numeric value, not font.WeightSemiBold
	Slant:  fontfind.SlantItalic,
}
pipeline := locate.NewStrictResolverPipeline(fontregistry.New(),
	systemfont.FindStrict("myapp", nil))
selected, err := pipeline.Resolve(context.Background(), request).Font()
if err != nil {
	return err // a readable fallback may accompany failure
}
actual := selected.Match().Actual
label := fontfind.WeightLabel(actual.Weight) // "semibold"
```

`Match()` separates `Requested` from `Actual`, reports `Quality` (exact,
approximation, unverified zero value, or ambiguous), and identifies the metadata
evidence. Unknown family/weight/slant remain empty/zero/empty. Numeric weights
are authoritative; display labels use the nearest hundred, ties toward heavier.
`Match().IsExact(request)` verifies both the quality and selected attributes.

Strict requests accept weights 1..1000, including fractional values. Family names
are compared literally after NFC normalization, Unicode whitespace collapsing
and case folding. Regex punctuation has no special meaning. Weights and slants
must match exactly; no rounding or nearest-variant substitution is allowed.

## Saved catalogs and precedence

Both catalog readers work on any host, allowing saved exports and virtual fixtures.
The locations are relative to `IO.UserConfigDir()` (normally
[os.UserConfigDir](https://pkg.go.dev/os#UserConfigDir)):

1. `<appkey>/fontconfig/fontlist.txt`
2. `<appkey>/macos/fonts.json`, tried only if the fontconfig file is absent.

A present fontconfig catalog is authoritative even when empty, legacy,
unreadable, malformed or non-matching. Those cases do not switch to macOS.
Strict lookup never switches to directory scanning. Export or refresh catalogs
explicitly when installed fonts change, then create a fresh locator and registry.

### Fontconfig export

Use the versioned six-column numeric format. For a typical Linux config location:

```sh
catalog_dir="${XDG_CONFIG_HOME:-$HOME/.config}/myapp/fontconfig"
mkdir -p "$catalog_dir"
printf 'fontfind-fontconfig-v1\n' > "$catalog_dir/fontlist.txt"
fc-list --format='%{file|cescape}\t%{family[0]|cescape}\t%{weight}\t%{slant}\t%{index}\t%{variable}\n' >> "$catalog_dir/fontlist.txt"
```

After the header, each row contains file, primary family, fontconfig numeric
weight, numeric slant, face index and variable flag, separated by tabs. File and
family use the exporter’s C-string escaping for quotes/backslashes; literal tabs
or newlines in those names are unsupported. Only the primary family is exported;
alternate catalog family aliases are not automatically expanded.

Weights use Fontconfig's piecewise conversion to OpenType values: e.g. 80 → 400,
180 → 600, 200 → 700. Fractions are retained. Slants 0, 100 and 110 mean upright,
italic and oblique. Index must be 0 and variable must be False. Collections,
nonzero face/named-instance indexes and variable faces are unsupported.
Missing numeric/index/variable information remains unverified. Legacy default
`fc-list` records remain usable by best effort, but style words cannot verify
numeric weights or slants. See the [Fontconfig format reference](https://fontconfig.pages.freedesktop.org/fontconfig/fontconfig-devel/#FcPatternFormat)
and [weight conversion](https://github.com/fontconfig/fontconfig/blob/main/src/fcweight.c).

Complete fontconfig metadata is trusted. Lookup does not open or parse those
fonts to corroborate it; later `ReadFontData()` can still report file errors.

### macOS export

For `myapp` with ordinary system IO:

```sh
mkdir -p "$HOME/Library/Application Support/myapp/macos"
system_profiler -json SPFontsDataType -detailLevel full > "$HOME/Library/Application Support/myapp/macos/fonts.json"
```

The reader consumes `SPFontsDataType` file records and their nested `typefaces`.
Both file and face must explicitly have `enabled: "yes"` and `valid: "yes"`;
missing, negative or unfamiliar status values are excluded. Family and path come
from this catalog. Localized `style`, `fullname`, `version` and `duplicate` labels
do not establish numeric attributes or choose a preferred version.

Lookup first filters to the requested literal family, then reads only that
family's files through the injected IO. A small SFNT/OS/2 reader obtains
`usWeightClass` and version-aware `fsSelection`; it does not validate outlines.
OS/2 versions 4–5 distinguish upright, italic and oblique. In versions 0–3 the
italic flag cannot distinguish italic from oblique, so slant remains unknown
when it is set. Contradictory flags and missing metadata also remain unverified.
See the [OpenType OS/2 specification](https://learn.microsoft.com/en-us/typography/opentype/spec/os2#fsselection).

TTC/OTC, multiple faces under one file, variable fonts and other unsupported
containers return `ErrUnsupported`. No first-face selection, native helper,
cgo call or exporter process is used. Missing/unreadable file errors remain
distinguishable from absent metadata and unsupported formats.

### Duplicate and failure policy

Repeated identical records for the same path collapse. Conflicting attributes
for one path, or distinct paths tied for the best eligible match, return
`ErrAmbiguous`; export order never chooses a version. Paths are not canonicalized
through symlinks to break ties. macOS ignores version/duplicate labels when
choosing a candidate. If any candidate in the requested family has unresolved
metadata or a read/unsupported error, strict lookup fails rather than asserting
a unique verified match from the remaining candidates.

`LookupError` preserves provider, operation, path and wrapped causes. Use
`errors.Is` for `ErrNotFound`, `ErrUnverified`, `ErrAmbiguous`, `ErrUnsupported`,
`ErrInvalidCatalog`, `ErrInvalidFont`, filesystem errors and context cancellation.
Both resolver pipelines retain provider failures if resolution fails. A strict
pipeline accepts only exact evidence and keeps its cache keys separate from
legacy best-effort requests. Fallback objects retain a non-nil lookup error.

## Best effort and resource lifetime

Legacy fontconfig lookup still accepts family regex patterns. Known numeric
attributes rank candidates by literal family match, slant match and weight
distance; non-exact selections report approximation. Legacy style text can rank
an unverified candidate but never supplies its reported attributes. macOS lookup
uses literal family filtering even through this API to keep file reads scoped.
Unsupported candidates may be skipped when a unique usable best-effort match
exists. If selection fails, their errors remain in the error chain; ambiguity
and other failures still block success. Strict lookup continues to reject any
unsupported candidate in the requested family.

Only when both catalogs are absent (or appkey is empty) does best effort invoke
the existing host `go-findfont` scan. Every directory result is unverified with
unknown actual family/weight/slant, including an exact filename hit. Legacy
`Style`/`Weight` fields use `UnknownStyle`/`UnknownWeight` when unknown or not
representable; use `Match().Actual` for numeric metadata. A directory result's
`Name` is its selected basename. Catalog results use the selected family.

Each locator caches catalog initialization and requested macOS file metadata.
Create a new locator to refresh or retry failures; one-shot APIs initialize each
time. Shared custom IO must support concurrent calls. Context cancellation is
checked between synchronous operations and cannot interrupt an in-progress read
or metadata initialization. Fontconfig checks cancellation after binding the
selected resource, and the strict pipeline checks it after registry lookup,
before accepting a match. Catalogs and metadata are snapshots, not version locks;
later reads can observe changed files. Applications retain/hash bytes as needed.

`IO.DirFS` supplies catalog and selected-font filesystems. Metadata and later
`ReadFontData()` use the same retained filesystem, including its `ReadFileFS`
capability. Read failures never cause host-file fallback. Directory enumeration
itself remains host-based and is not virtualized by this interface.

`Path()` stays filesystem-relative. `Provenance()` identifies `fontconfig`,
`macos-catalog` or `directory` and the selected catalog path. `LocalPath()` supplies
a separate absolute path only for explicitly known OS backing; system IO uses
`fontfind.LocalDirFS`. Arbitrary custom filesystems remain opaque unless they
implement `fontfind.LocalPathFS`. Symlink spelling is preserved for caller-owned
identity checks with `os.Stat`/`os.SameFile`. Replacing a resource clears its
provenance and match metadata.
