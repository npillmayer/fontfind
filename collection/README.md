# collection

## Describe the project's fonts

Save one YAML document, for example `font-requirements.yaml`:

```yaml
default:
  find:
    name: ["Noto Sans", sans-serif]
    weight: [regular]
    slant: [upright]

fallbacks:
  - path: assets/NotoSansHebrew-Regular.ttf

rules:
  - family: sans-serif
    weight: 700
    slant: normal
    find:
      name: ["Noto Sans", sans-serif]
      weight: [bold, semibold]
      slant: [upright]
  - slant: italic
    path: assets/Body-Italic.ttf
```

Supply the named asset files and a saved catalog containing suitable families.
Each default, fallback or rule source must be an object with exactly one `path`
or `find`. Bare path strings are not accepted. Relative paths resolve beside the
requirements file. `find` preferences are lists, including single choices; see
[matching](../matching/README.md) for names, weight buckets and slants.

Outer rule fields select document styles; they do not supply implicit font-search
preferences. Omitted family/slant and zero or omitted weight are wildcards.
Selector slant uses `normal`, `italic` or `oblique`; `find.slant` uses `upright`,
`italic` or `oblique`. Rules and coverage fallbacks keep their supplied order.
Every declared source is obtained, including fallbacks and unused rules.

## Collect with the CLI

```sh
fontfind collect --requirements font-requirements.yaml --output prepared-project \
  --catalog fontconfig:catalogs/fontconfig.txt --json
```

Use the appropriate saved catalog format/path for your system. If all sources
are explicit paths, omit `--catalog`. The resulting project contains:

```text
prepared-project/
  fonts.yaml
  fonts/
    fontfind-<sha256>.ttf
    .fontfind-owned.json
```

Font extensions reflect the obtained static format (`.ttf` or `.otf`). Identical
bytes share a file. `fonts.yaml` is TySE's resolved mapping, with relative paths
such as `fonts/fontfind-<sha256>.ttf`; it is separate from the input requirements
and the JSON report. Give TySE that mapping after Hugo preparation. Move the
mapping and fonts directory together to relocate the project.

## Use the library

This program uses the requirements above and the catalogs configured for `myapp`:

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/npillmayer/fontfind/collection"
    "github.com/npillmayer/fontfind/locate/systemfont"
)

func main() {
    ctx := context.Background()
    requirements, err := collection.LoadRequirements(ctx, "font-requirements.yaml", nil)
    if err != nil {
        log.Fatal(err)
    }
    result, err := collection.Collect(ctx, requirements, collection.Options{
        OutputDir: "prepared-project",
        Catalogs: systemfont.MatchOptions{AppKey: "myapp"},
    }, nil)
    if err != nil {
        // A later cleanup failure may accompany a usable Published/Unchanged mapping.
        log.Fatalf("collection %s at %s: %v", result.Publication, result.MappingPath, err)
    }
    fmt.Println(result.MappingPath, result.Publication)
    fmt.Println("created", len(result.Created), "reused", len(result.Reused))
}
```

Programmatic callers may construct `Requirements` directly; set `BaseDir` when
using relative source paths. Both entry points validate inputs. Pass a custom
`systemfont.IO` for source/catalog reads; output always uses the host filesystem.

Read `result.Entries` for original and concrete resource provenance, selected and
prepared actual attributes, confidence and cache information. Explicit paths have
no fabricated match confidence. Unknown actual metadata remains nil/JSON `null`.

## Enable preparation, caching and downloads

For a collection file, supply a face explicitly, including face zero:

```yaml
default:
  path: assets/Family.ttc
  face: 0
```

For a variable font, supply user-space coordinates as needed:

```yaml
default:
  path: assets/Variable.ttf
  axes:
    wght: 700
    wdth: 100
```

```sh
fontfind collect --requirements font-requirements.yaml --output prepared-project \
  --prepare --fonttools-python /path/to/python --cache-app-key myapp
```

Static extraction needs `--prepare` but no interpreter. Variable TrueType
instancing requires an explicitly supplied Python with FontTools 4.51.0 or later.
`face` is allowed only with `path`; catalogs select the face for `find`. `axes`
can accompany either source. Explicit coordinates must satisfy the request and
font range; omitted axes use defaults or coordinates selected by catalog matching.

To obtain Google selections, add an explicit `--catalog google:catalogs/google.json`.
Use `--download` to permit network access on cache misses. The CLI enables managed
caching for explicit Google catalogs. In the library, initialize `Options.Cache`
for Google even when only offline hits are allowed, and set
`Options.Download.AllowDownload` to grant downloads. Use `Options.Prepare` and
`Options.FontTools` for preparation; requirements alone grant neither capability.

## Repeat runs and cleanup

Repeat collection to verify/reuse identical fonts. Unchanged mapping bytes are
not rewritten. Normal runs retain older fonts. Add `--prune` (or `Options.Prune`)
only when no reader or saved older mapping needs obsolete fonts. Pruning removes
only previously owned, unchanged files after the new mapping is usable; it does
not clean shared caches or unrelated files.

Always inspect both the error and `Result.Publication`:

| State | How to handle it |
| --- | --- |
| `NotPublished` | This call did not establish a complete mapping; an older mapping may remain. |
| `Published` | The new complete mapping is usable, even if later cleanup returned an error. |
| `Unchanged` | The complete mapping was verified and needed no rewrite. |

`ErrNoMatch` identifies an unsatisfied catalog request; joined operational errors
must still be handled. `ErrBusy` means `.fontfind-collect.lock` already exists.
If an interrupted run left that empty directory, remove it only after confirming
that no collection is active. Do not modify the project concurrently. Publication
requires hard-link support and same-directory rename on the output filesystem.
