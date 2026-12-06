# systemfont

## Save an installed-font catalog

Run the command for your platform/provider:

```sh
fontfind catalog refresh --provider fontconfig --app-key myapp
fontfind catalog refresh --provider macos --app-key myapp
fontfind catalog refresh --provider windows --app-key myapp
```

Refresh runs `fc-list`, macOS `system_profiler` or the Windows PowerShell/WPF
exporter explicitly. Use `--output FILE` instead of `--app-key` to choose a saved
file. Ordinary matching does not refresh catalogs.

## Match ordered preferences

After saving a catalog for `myapp`, select and load an installed static font:

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/npillmayer/fontfind"
    "github.com/npillmayer/fontfind/locate/systemfont"
    "github.com/npillmayer/fontfind/matching"
)

func main() {
    ctx := context.Background()
    request := matching.Request{
        Families: []matching.FamilyPreference{{Name: "Helvetica"}, {Name: "Arial"}},
        Weights: []matching.WeightPreference{{Value: 400}, {Label: "semi"}},
        Slants: []fontfind.Slant{fontfind.SlantUpright},
    }
    result, err := systemfont.MatchCatalogs(ctx, request,
        systemfont.MatchOptions{AppKey: "myapp"}, nil)
    if err != nil {
        log.Fatal(err)
    }
    if result.Confidence == matching.None {
        fmt.Println("No matching font")
        return
    }
    fmt.Println(result.Actual, result.Confidence, result.Explanation)
    obtained, err := fontfind.Obtain(ctx, result.Font)
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(obtained.Size())
}
```

To choose explicit saved files, set `MatchOptions.Catalogs` to ordered
`CatalogSource{Provider: fontfind.ProviderFontconfig, Path: "saved/fontlist.txt"}`
values instead of `AppKey`. Supported providers are `ProviderFontconfig`,
`ProviderMacOS`, `ProviderWindows` and `ProviderGoogleFonts` on every host.
Google sources must be explicit and use [googlefont.Obtain](../googlefont/README.md)
for byte access.

Use `MatchOptions.Generics`, for example
`map[string][]string{"Helvetica Neue": {"sans-serif"}}`, to supply known generic
memberships. A missing family is unclassified; an empty slice means no membership.
macOS matching needs named families or known generic members to scope file reads.
Always handle unsupported-candidate errors; an otherwise usable candidate in the
same requested family does not erase them.

## Use strict lookup

Call `FindLocalFontStrict(ctx, "myapp", nil, request)` with
`fontfind.Request{Family: "Noto Sans", Weight: 400, Slant: fontfind.SlantUpright}`.
Check the error, then read `selected.Match().Actual` or
`selected.Match().IsExact(request)`. The weight is a CSS/OpenType number, not an
`x/image/font.Weight` enum.

For repeated requests, reuse `FindStrict("myapp", nil)` or put it in a
[strict resolver pipeline](../README.md#resolve-with-strict-catalog-matching).
Create fresh locators and registries after changing catalogs. To request legacy
best-effort lookup, use `Find`/`FindLocalFont`; directory results are unverified.

## Saved catalogs and precedence

Without explicit `Catalogs`, configure files beneath `os.UserConfigDir()`:

| Priority | Saved file |
| --- | --- |
| 1 | `<appkey>/fontconfig/fontlist.txt` |
| 2 | `<appkey>/macos/fonts.json` |
| 3 | `<appkey>/windows/fonts.json` |

Only absence tries the next catalog. A present empty, non-matching or invalid
catalog does not select another provider. Use the explicit refresh commands above
to produce the formats expected by the readers. The legacy directory fallback
uses the host filesystem; strict lookup never invokes it.

Pass a custom `IO` for catalog/font access through virtual filesystems. Its
`DirFS` must supply the same resource for metadata inspection and subsequent
reads. Use `fontfind.LocalDirFS` when you want to expose actual OS paths; opaque
filesystems have no inferred local path. Shared IO must support concurrent use.

## Inspect and import saved catalogs

```sh
fontfind catalog inspect --provider macos --input saved/fonts.json --json
fontfind catalog import --provider windows --input saved/windows.json --app-key myapp
```

In Go, use `InspectCatalog(ctx, CatalogSource{Provider: ..., Path: ...}, nil)` and
`ImportCatalog(ctx, ImportOptions{Source: ..., AppKey: "myapp"}, nil)` with concrete
provider/path values. Inspection reports records and problems without opening
fonts. Import validates and preserves the exact saved bytes; it does not copy
fonts or rewrite their paths. Check the returned error before using either result.

For an explicit refresh in Go, call `RefreshCatalog(ctx, RefreshOptions{
Provider: fontfind.ProviderMacOS, AppKey: "myapp"}, nil)` on macOS. A nil runner
executes OS commands; custom `CommandRunner` values provide controlled execution.
Google refresh uses `GoogleAPIKey` and optional `HTTPClient` instead of a command.

## Select fonts that need preparation

Replace `MatchCatalogs` with `MatchCatalogsForPreparation`, passing an additional
`PreparationOptions{Axes: map[string]float64{"wdth": 100}}` argument before IO.
Keep the same error and confidence checks. If `result.Preparation != nil`, call
`result.Preparation.Prepare(ctx, result.Font, backend, cache)` to produce a static
snapshot. A nil backend is enough for static collection extraction; variable
TrueType instancing needs an explicit `fontfind.FontToolsBackend`. A nil cache
keeps prepared bytes in memory. Without a plan, obtain the static font normally.

Matching only inspects relevant catalog files; it does not run the backend.
Plans reject changed source bytes when executed. The CLI equivalent is:

```sh
fontfind find --prepare --catalog macos:saved/fonts.json \
  --family Example --weight 700 --slant upright --json
```

## Windows export

`catalog refresh --provider windows` stages and executes the embedded exporter on
Windows. To distribute the PowerShell files without running them, use:

```go
package main

import (
    "fmt"
    "log"

    "github.com/npillmayer/fontfind"
)

func main() {
    script, err := fontfind.WriteWindowsExporter("font-exporter")
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(script)
}
```

Choose a directory without existing exporter files. Keep the written `.ps1` and
`.psm1` together. On Windows with Windows PowerShell 5.1+ and WPF, run explicitly:

```powershell
powershell.exe -NoProfile -NonInteractive -File .\font-exporter\export-windows-fonts.ps1 -OutputPath .\windows-fonts.json
```

Then import the saved JSON or pass it as `--catalog windows:windows-fonts.json`.
Writing the embedded files and reading their saved output require no cgo or native
helper in the Go application.
