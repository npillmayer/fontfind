# googlefont

## Save metadata, then obtain a selected font

Set `GOOGLE_FONTS_API_KEY` before refreshing the catalog:

```sh
fontfind catalog refresh --provider google --output catalogs/google.json
fontfind find --catalog google:catalogs/google.json --family Roboto \
  --weight 400 --slant upright --json
fontfind obtain --catalog google:catalogs/google.json --family Roboto \
  --weight 400 --slant upright --cache-app-key myapp --download --json
```

Subsequent obtaining can omit `--download` and work offline from the same cache.
An API key is needed only for catalog refresh. To export, use `export` in place
of `obtain`, create the parent directory and add `--output project/fonts/body.ttf`.
The destination must be new.

## Use the library with a saved catalog

Save `catalogs/google.json` as above, then run:

```go
package main

import (
    "context"
    "fmt"
    "log"
    "os"

    "github.com/npillmayer/fontfind"
    "github.com/npillmayer/fontfind/locate/googlefont"
    "github.com/npillmayer/fontfind/matching"
)

func main() {
    ctx := context.Background()
    data, err := os.ReadFile("catalogs/google.json")
    if err != nil {
        log.Fatal(err)
    }
    request := matching.Request{
        Families: []matching.FamilyPreference{{Name: "Roboto"}},
        Weights: []matching.WeightPreference{{Value: 400}},
        Slants: []fontfind.Slant{fontfind.SlantUpright},
    }
    entries, err := googlefont.CatalogEntries(ctx, data, request, nil)
    if err != nil {
        log.Fatal(err)
    }
    selected, err := matching.Match(ctx, request, entries)
    if err != nil {
        log.Fatal(err)
    }
    if selected.Confidence == matching.None {
        fmt.Println("No matching font")
        return
    }
    cache, err := fontfind.NewCache(fontfind.CacheOptions{AppKey: "myapp"})
    if err != nil {
        log.Fatal(err)
    }
    cached, err := googlefont.Obtain(ctx, selected.Font, cache,
        googlefont.DownloadOptions{AllowDownload: true})
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(cached.Path, cached.Hit, cached.Font.Size())
}
```

Set `AllowDownload: false` to require a verified cache hit. Use a custom
`DownloadOptions.Client` for controlled HTTP access. A cache miss with downloads
disabled returns `ErrDownloadRequired`. Corrupt entries and unsupported bytes
return errors; they do not trigger automatic repair or a different selection.

For mixed installed/Google catalogs, use `systemfont.MatchCatalogs` with an
explicit `ProviderGoogleFonts` source. The remote selected resource cannot be read
directly with `ReadFontData`; pass it to `googlefont.Obtain`. The returned snapshot
has download-cache provenance, retains the selected URL origin and has a known
local cache path. Use its `Bytes()` method for owned binary data.

To fetch metadata in Go, call `FetchCatalog(ctx, apiKey, client)` with an explicit
key. `ValidateCatalog(data)` counts saved variant entries, and
`InspectCatalog(data)` reports metadata problems without downloading fonts.
The supported Google workflow selects ordinary static TTF variants.

## Use the legacy locator

Existing resolver applications can call `Find(SimpleConfig("myapp"), nil)` and
pass the resulting locator to `locate.ResolveFontLoc`. This combines online
directory lookup and download and uses the legacy cache. Provide the API key as
`google-fonts-api-key` in the configuration or `GOOGLE_FONTS_API_KEY` in the
environment. `fonts-cache-dir` overrides the legacy base cache directory.

Reuse a locator for repeated requests; create a new one to retry initialization
or change configuration. Keep shared configuration immutable. The legacy `IO`
interface applies only to this workflow; it does not configure managed obtaining.
