# fontfind

## Mission statement

Use `fontfind` to find and obtain a concrete font for your application. Describe
the family, weight and slant you want, match saved catalogs, and receive the
selected font with its actual attributes and match confidence. Obtain its bytes,
save a local copy, or collect a project's fonts and style mapping in one directory.

The Go library and CLI support installed fonts and Google Fonts. Explicit
preparation extracts collection faces and produces static instances of supported
variable fonts. For TySE, run collection during Hugo preparation, then give the
typesetter the completed project files. The module is pure Go; variable instancing
uses an explicitly configured external FontTools interpreter.

## Install

```sh
go get github.com/npillmayer/fontfind
go install github.com/npillmayer/fontfind/cmd/fontfind@latest
fontfind --help
```

From a source checkout, build with `go build -o ./bin/fontfind ./cmd/fontfind`.

## Find and export a font

First save a catalog using the provider available on your computer. Run one of:

```sh
fontfind catalog refresh --provider fontconfig --output catalogs/fontconfig.txt
fontfind catalog refresh --provider macos --output catalogs/macos.json
fontfind catalog refresh --provider windows --output catalogs/windows.json
```

Then match that saved catalog. This example uses the fontconfig export:

```sh
fontfind find --catalog fontconfig:catalogs/fontconfig.txt \
  --family Helvetica --family Arial --weight 400 --weight semi --slant upright --json
mkdir -p project/fonts
fontfind export --catalog fontconfig:catalogs/fontconfig.txt \
  --family Helvetica --family Arial --weight 400 --weight semi --slant upright \
  --output project/fonts/body.ttf
```

Replace the catalog argument with `macos:catalogs/macos.json` or
`windows:catalogs/windows.json` as appropriate. Repeat preference flags in priority
order; values are not comma-separated. Use `--descriptor request.json` instead of
family/weight/slant flags to read:

```json
{"name":["Helvetica","Arial","sans-serif"],"weight":[400,"semi","bold"],"slant":["upright"]}
```

`HIGH` satisfies first choices, including equivalence buckets. `MODERATE` uses a
later preference or family substring. `LOW` has unknown requested metadata;
`NONE` means no match. Check confidence independently of later byte-loading errors.
Exports require a new destination file and an existing parent directory.

## Obtain bytes in Go

This program reads the embedded fallback font without installed fonts or a catalog:

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/npillmayer/fontfind"
)

func main() {
    source := fontfind.FallbackFont()
    obtained, err := fontfind.Obtain(context.Background(), source)
    if err != nil {
        log.Fatal(err)
    }
    data := obtained.Bytes() // caller-owned copy of validated static bytes
    fmt.Println(len(data), source.Path())
}
```

For a local file, bind a resource with
`source.SetFS(fontfind.LocalDirFS("assets"), "Body-Regular.ttf")` before obtaining.
`Path()` stays relative to that filesystem; `LocalPath()` separately reports a
known OS path. Embedded or virtual filesystems need no OS path to supply bytes.

Use `obtained.Export(ctx, "project/fonts/body.ttf")` to write a new file, or
`fontfind.NewCache(fontfind.CacheOptions{AppKey: "myapp"})` followed by
`cache.Store(ctx, obtained)` to persist it in the managed cache. Check both errors.
Constructing a cache does not create files. See [catalog matching in Go](locate/systemfont/README.md)
for selecting a resource before obtaining it.

## Collect fonts for a project

Save `font-requirements.yaml` beside your source assets:

```yaml
default:
  path: assets/Body-Regular.ttf
rules:
  - weight: 700
    path: assets/Body-Bold.ttf
```

```sh
fontfind collect --requirements font-requirements.yaml --output prepared-project
```

Use the resulting `prepared-project/fonts.yaml` with TySE and move the project
directory together with its `fonts/` directory. Repeat the command to verify and
reuse identical fonts. Use `--prune` only when older mappings/readers no longer
need obsolete project fonts. See [collection usage](collection/README.md) for
catalog requests, fallbacks, preparation and publication results.

## Google Fonts and preparation

With `GOOGLE_FONTS_API_KEY` set, explicitly refresh the Google metadata catalog:

```sh
fontfind catalog refresh --provider google --output catalogs/google.json
fontfind obtain --catalog google:catalogs/google.json --family Roboto \
  --weight 400 --slant upright --download --json
```

On a managed cache hit, obtaining works offline without `--download` or an API key.
See [Google Fonts usage](locate/googlefont/README.md).

Inspect a collection or variable font before preparing a concrete output:

```sh
fontfind inspect --input assets/Family.ttc --json
fontfind prepare --input assets/Family.ttc --face 0 --output project/fonts/face.ttf
fontfind prepare --input assets/Variable.ttf --axis wght=700 \
  --fonttools-python /path/to/python --output project/fonts/instance.ttf
```

The interpreter must already have FontTools 4.51.0 or later. To select preparable
fonts from a catalog, add `--prepare` to `find`, `obtain` or `export`; variable
obtaining/export also needs `--fonttools-python`. Ordinary lookup and strict lookup
continue to reject unsupported candidates.

## Choose an API

| Task | Usage guide |
| --- | --- |
| Run commands, use JSON reports and interpret exit codes | [CLI](cmd/fontfind/README.md) |
| Match supplied entries with ordered preferences | [matching](matching/README.md) |
| Match, refresh, import or inspect saved catalogs; strict lookup | [systemfont](locate/systemfont/README.md) |
| Gather fonts and a mapping for a project | [collection](collection/README.md) |
| Obtain Google Fonts with an explicit download policy | [googlefont](locate/googlefont/README.md) |
| Combine legacy or strict resolver providers | [locate](locate/README.md) |
| Cache resolved resources in memory | [fontregistry](fontregistry/README.md) |
| Use embedded fallback fonts | [fallbackfont](locate/fallbackfont/README.md) |
| Resolve embedded test fixtures | [testfont](locate/testfont/README.md) |

Read API contracts with `go doc github.com/npillmayer/fontfind` or, for example,
`go doc github.com/npillmayer/fontfind Prepare`.
