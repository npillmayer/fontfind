# googlefont

## Purpose

`googlefont` resolves fonts via the Google Fonts directory API and caches downloaded files locally.

## Saved catalogs and managed obtaining

The new workflow separates offline selection from explicit network access:

- `FetchCatalog(ctx, apiKey, client)` fetches validated Developer API JSON, without font downloads.
- `ValidateCatalog(data)` checks saved JSON and counts variant entries.
- `CatalogEntries(ctx, data, request, generics)` supplies scoped static entries for `matching.Match`, without network IO.
- `Obtain(ctx, selected, cache, DownloadOptions)` obtains a remote selection using `fontfind.Cache`; a miss requires `AllowDownload`.

Use `systemfont.RefreshCatalog` with `ProviderGoogleFonts` to publish a fetched
catalog, and `systemfont.MatchCatalogs` to combine it with installed catalogs.
Google sources must be explicit. The CLI exposes them as `--catalog google:FILE`,
`catalog refresh --provider google`, and `obtain`/`export --download`.
Only catalog refresh requires a Google API key. The CLI reads
`GOOGLE_FONTS_API_KEY`; the library takes it explicitly. Custom HTTP clients allow
controlled testing; nil clients have a two-minute timeout.

The default API supplies static TTF variants. Numeric variants and italic suffixes
determine weight/slant; catalog categories or explicit generic assignments supply
classification. Unsupported candidates in the requested family remain errors.
Missing/other categories remain unknown. A selection has source `remote`, no local
path and no implicit download on `ReadFontData`; it returns `ErrDownloadRequired`.

Managed obtaining checks a URL/version reference first, downloads only on an
explicitly allowed miss, validates static bytes, then publishes immutable cache
objects and references. HTTP Google font URLs are upgraded to HTTPS on the exact
Google font host. Cache hits verify content and font support without HTTP, with
source `download-cache`, original URL provenance and a confirmed local path.
Corrupt entries are errors rather than automatic repair requests. This store is
separate from the legacy cache below. See the
[complete contract and controlled tests](../../doc/tyse-font-discovery-and-instancing.md#managed-caching-and-google-fonts-implemented).

## API

The following legacy APIs retain their existing combined discovery/download behavior.

Each `Find` locator owns its directory cache, including initialization errors.
Reuse it for repeated requests and create a new locator to retry initialization
or change configuration. Keep configuration immutable during use and supply
concurrency-safe custom I/O when sharing a locator. Direct `FindGoogleFont` and
`ListGoogleFonts` calls initialize independently each time. Disk cache paths can
still be shared: separate locators or registries do not isolate downloaded files.
`ListGoogleFonts` respects the configured trace level.

- `type IO` (env/http/fs abstraction)
- `Find(conf, io) locate.FontLocator`
- `FindGoogleFont(conf, pattern, style, weight) (fontfind.ScalableFont, error)`
- `ListGoogleFonts(conf, pattern)`
- `SimpleConfig(appkey) schuko.Configuration`

Configuration note:

Live API usage requires a Google web-fonts API key, either
  - under key `google-fonts-api-key` in configuration `conf`, or
  - `GOOGLE_FONTS_API_KEY` set to a valid API key

## Example: Resolve and cache a Google font

Clients must provide an application shortname. This shortname is used to
find/create the cache directory for downloaded font files.
For `appkey` equal to *myapp*, cached fonts are located under
`os.UserCacheDir()/myapp/fonts/<family-first-letter>/`. Setting `fonts-cache-dir`
overrides that base directory; the family-letter subdirectory is still appended.
(See package os: 
[os.UserCacheDir](https://pkg.go.dev/os#UserCacheDir))

```go
conf := googlefont.SimpleConfig("myapp") // provide your application shortname
resolver := googlefont.Find(conf, nil)
sf, err := locate.ResolveFontLoc(desc, resolver).Font()
```

`sf.Path()` remains the cache-relative filename, such as
`Anonymous Pro-regular.ttf`. With system IO, `sf.LocalPath()` separately supplies
the absolute cached-file path, on both fresh downloads and existing-file hits.
`sf.Provenance()` reports provider `google-fonts`, source `download-cache` and the
selected variant's download URL as `Origin`. Registry hits retain this information.

Virtual or opaque custom caches still report Google Fonts/cache provenance but
have no local path. Custom `IO.DirFS` results can explicitly provide a known OS
mapping through `fontfind.LocalPathFS`; `fontfind.LocalDirFS` is available for
OS-backed caches. Absolute cache directory strings and same-named host files do
not establish that mapping. Provenance getters perform no requests, filesystem
access, downloads or copies. A cache path does not guarantee permanent availability
or pin a particular font version. Download coordination is unchanged.
