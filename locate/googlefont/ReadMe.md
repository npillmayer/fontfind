# googlefont

## Purpose

`googlefont` resolves fonts via the Google Fonts directory API and caches downloaded files locally.

## API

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
