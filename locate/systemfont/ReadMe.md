# systemfont

## Purpose

`systemfont` resolves installed fonts from saved catalogs. Strict lookup requires
an exact literal family, numeric OpenType/CSS weight and slant. Best-effort lookup
also supports unverified directory results. Neither lookup runs an exporter.

## API

- `MatchCatalogs(ctx, request, options, io) (matching.Result, error)` (ordered preferences)
- `RefreshCatalog(ctx, options, runner) (RefreshResult, error)` (explicit exporter execution)
- `FindStrict(appkey, io) locate.StrictFontLocator`
- `FindLocalFontStrict(ctx, appkey, io, request) (fontfind.ScalableFont, error)`
- `Find(appkey, io) locate.FontLocator` (legacy best effort)
- `FindLocalFont(appkey, io, pattern, style, weight) (fontfind.ScalableFont, error)`
- `type IO` (injected config and font-file access; nil means system IO)

`MatchCatalogs` connects the existing readers to `matching.Match`. Its
`MatchOptions` selects either ordered explicit `CatalogSource` values or an
`AppKey` using the precedence below. Optional `Generics` maps catalog family
names to complete generic memberships. It reloads catalogs per call, performs
no directory fallback, and preserves resource IO/provenance.

Explicit `CatalogSource` values also accept `ProviderGoogleFonts` and saved
Google Developer API JSON, interleaved with installed catalogs in source order.
Remote entries require no network/font IO. They retain URL/version identity,
numeric variant metadata and catalog categories for generic matching. Google is
never added to the default installed-catalog precedence. Obtaining remote bytes
is a separate `googlefont.Obtain` operation; see the
[Google/managed-cache contract](../../doc/tyse-font-discovery-and-instancing.md#managed-caching-and-google-fonts-implemented).

Fontconfig and Windows trust explicit static-support metadata. macOS reads
only matching named families or known generic members; unknown classification
does not cause a scan of all font files. Partial weight/slant can produce `LOW`
after support is established. Unsupported candidates in a requested family
still block selection. See the
[adapter and CLI contract](../../doc/tyse-font-discovery-and-instancing.md#saved-catalog-adapter-and-cli-implemented)
for source order, errors and examples. Existing strict lookup remains separate:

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

All catalog readers work on any host, allowing saved exports and virtual fixtures.
The locations are relative to `IO.UserConfigDir()` (normally
[os.UserConfigDir](https://pkg.go.dev/os#UserConfigDir)):

1. `<appkey>/fontconfig/fontlist.txt`
2. `<appkey>/macos/fonts.json`, tried only if the fontconfig file is absent.
3. `<appkey>/windows/fonts.json`, tried only if both preceding files are absent.

A present fontconfig catalog is authoritative even when empty, legacy,
unreadable, malformed or non-matching. The same rule applies to each catalog in
the ordered search; errors and misses never switch providers.
Strict lookup never switches to directory scanning. Export or refresh catalogs
explicitly when installed fonts change, then create a fresh locator and registry.

### Explicit refresh API and CLI

```go
saved, err := systemfont.RefreshCatalog(ctx, systemfont.RefreshOptions{
    Provider: fontfind.ProviderFontconfig,
    AppKey:   "myapp",
}, nil)
```

`Provider` is required. Choose either `AppKey` or `OutputPath`; with neither,
the app key is `fontfind`. `RefreshResult` contains `Provider`, absolute `Path`
and the number of parsed `Entries` (including unsupported records and Windows
aliases). `CommandRunner` can supply controlled command execution; nil uses
`exec.CommandContext`. macOS and Windows default runners require their native
platforms. Fontconfig can be used wherever `fc-list` is installed.

For `ProviderGoogleFonts`, refresh instead calls the Developer API with
`RefreshOptions.GoogleAPIKey` and optional `HTTPClient`; no exporter runs and no
font bytes are downloaded. The default destination is `<appkey>/google/fonts.json`.
The library does not read a key from the environment. The CLI's
`catalog refresh --provider google` reads `GOOGLE_FONTS_API_KEY` explicitly for
that action. Catalog refresh retains the same validation/publication guarantees.

```sh
fontfind catalog refresh --provider fontconfig --app-key myapp --json
fontfind catalog refresh --provider windows --output saved/fonts.json --timeout 5m
```

Refresh validates generated output before publication, preserving unsupported
records. The real destination is never passed to an exporter. Windows stages
the embedded PowerShell bundle and its output privately, then reads the JSON.
Command/validation/staging failures preserve the previous catalog. Parent
directories are created as needed; final symlinks/non-regular files are rejected.
Publication uses a synced, closed, same-directory file and `os.Rename`; its
platform limitations apply, including no atomicity guarantee on non-Unix hosts.
No delete-then-rename fallback or automatic cache invalidation is introduced.

No lookup operation calls refresh. The existing readers and strict API remain
unchanged. See the [complete refresh contract and tests](../../doc/tyse-font-discovery-and-instancing.md#explicit-catalog-refresh-implemented).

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

### Windows export

Applications can distribute the exporter without a source checkout. The root
`fontfind` package embeds both maintained production files and exposes:

```go
scriptPath, err := fontfind.WriteWindowsExporter(exportDir)
if err != nil {
    return err
}
// scriptPath is the absolute path to export-windows-fonts.ps1.
// WindowsFontCatalog.psm1 is beside it for the $PSScriptRoot import.
```

This API only writes files; it never runs PowerShell, checks WPF availability or
reads/refreshes a catalog. Extraction works on any supported Go host. `exportDir`
must be nonempty and may be relative; missing directories are created. Existing
target entries, including identical copies and symlinks, cause an error matching
`fs.ErrExist`. Use a fresh caller-owned directory for a new bundle version and do
not modify it concurrently. On failure, files created by the call are removed;
cleanup failures are included in the returned error. Created directories may
remain. Unrelated files are preserved.

Run the returned script explicitly in Windows PowerShell with the installed WPF
runtime, substituting its path below:

```powershell
powershell.exe -NoProfile -File 'C:\myapp\export tools\export-windows-fonts.ps1' -AppKey myapp
```

The source-checkout script at `scripts/export-windows-fonts.ps1` remains usable
with `WindowsFontCatalog.psm1` beside it.
It writes `%APPDATA%\myapp\windows\fonts.json`; `-OutputPath` overrides the
destination. Run it as the user whose font registrations should be exported.
The script loads `PresentationCore` using `Add-Type -AssemblyName`. It does not
compile C#, use P/Invoke, install fonts or invoke a custom native helper. The Go
lookup APIs only read the saved JSON. Only explicit Windows refresh requires
PowerShell/WPF; the Go module has no cgo dependency.

The exporter enumerates the machine/current-user `Fonts` registry keys and
enriches each registered file with `GlyphTypeface` family names, numeric
`Weight.ToOpenTypeWeight()` and explicit style. System basenames resolve beneath
the Windows Fonts special folder; user basenames resolve beneath
`%LOCALAPPDATA%\Microsoft\Windows\Fonts`. Absolute drive/UNC paths are preserved
as absolute locations; environment variables are expanded. Drive-relative or
other unresolved relative paths are rejected rather than using the working
directory. There is no recursive scan or system-family enumeration that could
choose a preferred duplicate version.

Version 1 has the following shape (see the
[portable schema fixture](testdata/windows/fonts.json)):

```json
{
  "Version": 1,
  "Complete": true,
  "Fonts": [{
    "Name": "Registry display label",
    "RegistryValue": "face.ttf",
    "File": "C:\\Windows\\Fonts\\face.ttf",
    "Scope": "System",
    "FamilyNames": [{"Language": "en-US", "Name": "Example"}],
    "Weight": 400,
    "Slant": "upright",
    "Status": "supported",
    "Reason": "",
    "Format": "sfnt",
    "FaceIndex": 0,
    "FaceCount": 1,
    "Variable": false
  }]
}
```

`Fonts` is always an array, even when empty. `Complete: true` and Version 1 are
required. UTF-8 output has no BOM; the reader also accepts a leading UTF-8 BOM.
`Name` and `RegistryValue` are diagnostic labels, never selection metadata.
Every exported localized `FamilyNames[].Name` is accepted as a literal alias
under the normal family normalization rule; `Actual.Family` reports the matched
catalog alias. No label-derived or locale-dependent primary family is invented.

Support requires explicit `Status: supported`, `Format: sfnt`, `FaceCount: 1`,
`FaceIndex: 0`, `Variable: false` and valid weight/slant. Missing fields remain
unverified. The exporter checks SFNT signatures, table bounds, `fvar` and TTC
headers independently of WPF metadata. It names every collection face through
an indexed file URI, retaining those records as unsupported. Collections,
variable fonts, nonzero indexes and unsupported containers block strict lookup
for their families, even alongside an otherwise exact standalone match.
`Status: unverified` remains unknown; `Status: unreadable` preserves a diagnostic
failure if supplied by an export. Explicit unsupported facts override an
optimistic status. Go trusts complete catalog evidence without rereading font
metadata; later byte loading can still fail if a file has changed or disappeared.

The exporter opens registered files only during explicit export/refresh. A
missing optional registry key is allowed, but other registry errors, unreadable
fonts or files WPF cannot reliably name abort the refresh. This can include
legacy formats WPF cannot load; they are not silently omitted. A successful
standalone PowerShell export writes a temporary UTF-8 file and atomically
publishes it; a failed export preserves the previous saved catalog. The Go
refresh API uses this exporter only for private staging, then publishes through
`os.Rename` with the platform limits described above. An incomplete external
export or a record without trustworthy family association cannot certify strict
success.

Windows paths are split lexically on every host and passed to injected `IO`;
drive-relative paths, device namespaces, alternate streams and traversal
components are outside this schema. `Provenance().Scope` is a registration bit
mask (`ScopeSystem`, `ScopeUser`, or both for a file registered in both hives).
It is independent of `Source` and `LocalPath()`. Identical records collapse;
conflicting records and equally eligible distinct files remain ambiguous.

Portable reader tests use synthetic catalogs and injected filesystems. The
portable bundle tests verify exact embedded bytes, extraction with an unrelated
working directory and empty PATH, collision handling and cleanup. The
Windows-only integration test stages the production scripts through
`WriteWindowsExporter`, copies only the test harness from the checkout, and runs
that harness from a separate working directory. It uses valid Go-font fixtures
from the existing x/image dependency, creates no real registrations and requires
no Pester:

```sh
go test -tags windows_exporter ./locate/systemfont -run '^TestWindowsPowerShellExporter$' -count=1 -timeout=90s
```

The `windows_exporter` tag is opt-in; the ordinary offline suite needs no Windows
shell, WPF or installed fonts. The exporter targets Windows PowerShell 5.1+;
actual WPF execution has not yet been validated from this macOS workspace.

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

## Catalog import and inspection

`InspectCatalog(ctx, CatalogSource{Provider: ..., Path: ...}, hostIO)` reads one
saved catalog and returns metadata records with per-record problems. It opens
no font files; macOS weight/slant therefore remain unknown. Records preserve
unsupported candidates, Windows aliases/scopes and active macOS typeface names.
Reported paths/URLs are catalog facts, not confirmed local paths.

`ImportCatalog(ctx, ImportOptions{Source: ..., OutputPath: ...}, hostIO)` validates
and publishes the original bytes, retaining unsupported entries and original
resource paths. Use `AppKey` instead of `OutputPath` for refresh's config locations.
Both APIs support fontconfig, macOS, Windows and Google catalogs on every host.
Source reads use the supplied IO; nil uses OS IO. Destination writes use the host
filesystem, with refresh's shared staging/replacement guarantees. Neither API
runs exporters, scans directories or accesses the network. Cached locators must
be recreated after import. CLI equivalents are `fontfind catalog import` and
`fontfind catalog inspect`; both require `--provider` and `--input`.
See the [full contract and controlled tests](../../doc/tyse-font-discovery-and-instancing.md#catalog-import-and-inspection-implemented).

## Best effort and resource lifetime

The opt-in `MatchCatalogsForPreparation` API also admits inspected static
collection faces and ordinary TrueType variable designs. It requires family
preferences and reads only associated candidates or known generic members.
Fontconfig/Windows face indexes and macOS typeface identities select concrete
faces. For a macOS collection, each enabled, valid `_name` must match one unique
PostScript name in the file; family names are checked separately. Disabled,
invalid and unlisted same-family siblings are excluded. Missing/stale identities
fail as unverified, duplicate file identities as ambiguous, and enabled malformed
or unsupported faces retain their errors even alongside a healthy match.
Separate families within a collection retain separate classifications.
`PreparationOptions.Axes` supplies optional hard coordinate constraints. The
returned `matching.Result.Preparation` can be executed with `plan.Prepare`, using
explicit backend/cache policy. Matching never invokes FontTools. Plans check the
source digest again before execution. Google catalog entries remain static-only.
`MatchCatalogs`, strict lookup and directory fallback retain their existing rules.
See the [preparation matching contract](../../doc/tyse-font-discovery-and-instancing.md#preparation-aware-catalog-matching-implemented).

Legacy fontconfig lookup still accepts family regex patterns. Known numeric
attributes rank candidates by literal family match, slant match and weight
distance; non-exact selections report approximation. Legacy style text can rank
an unverified candidate but never supplies its reported attributes. macOS lookup
uses literal family filtering even through this API to keep file reads scoped.
Unsupported candidates may be skipped when a unique usable best-effort match
exists. If selection fails, their errors remain in the error chain; ambiguity
and other failures still block success. Strict lookup continues to reject any
unsupported candidate in the requested family.

Only when all catalogs are absent (or appkey is empty) does best effort invoke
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
`macos-catalog`, `windows-catalog` or `directory` and the selected catalog path. `LocalPath()` supplies
a separate absolute path only for explicitly known OS backing; system IO uses
`fontfind.LocalDirFS`. Arbitrary custom filesystems remain opaque unless they
implement `fontfind.LocalPathFS`. Symlink spelling is preserved for caller-owned
identity checks with `os.Stat`/`os.SameFile`. Replacing a resource clears its
provenance and match metadata.
