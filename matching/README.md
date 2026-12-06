# matching

## Match supplied entries

Supply supported font resources and their known catalog attributes, then express
preferences in priority order. This example uses the packaged Go font:

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/npillmayer/fontfind"
    "github.com/npillmayer/fontfind/matching"
)

func main() {
    entries := []matching.Entry{{
        Font: fontfind.FallbackFont(),
        Actual: fontfind.Attributes{Family: "Go", Weight: 400, Slant: fontfind.SlantUpright},
        Generics: []string{"sans-serif"},
    }}
    request := matching.Request{
        Families: []matching.FamilyPreference{{Name: "Helvetica"}, {Name: "sans-serif"}},
        Weights: []matching.WeightPreference{{Value: 400}, {Label: "semi"}},
        Slants: []fontfind.Slant{fontfind.SlantUpright},
    }
    result, err := matching.Match(context.Background(), request, entries)
    if err != nil {
        log.Fatal(err)
    }
    if result.Confidence == matching.None {
        fmt.Println("No matching font")
        return
    }
    fmt.Println(result.Actual.Family, result.Actual.Weight, result.Confidence)
    // Go 400 MODERATE
}
```

`Match` performs no IO. Use [systemfont.MatchCatalogs](../locate/systemfont/README.md)
to read saved catalogs, and `fontfind.Obtain` to load a selected static font.

## Express preferences

| Criterion | Examples |
| --- | --- |
| Named family | `FamilyPreference{Name: "Helvetica"}` |
| Generic family | `FamilyPreference{Name: "sans-serif"}` |
| Literal family named like a generic | `FamilyPreference{Name: "serif", Literal: true}` |
| Exact numeric weight | `WeightPreference{Value: 400}` |
| Weight bucket | `WeightPreference{Label: "semi"}` |
| Slant | `fontfind.SlantUpright`, `SlantItalic`, `SlantOblique` |

For each named-family preference, matching tries exact names then substrings
before proceeding to the next preference. With `[Helvetica, Arial]`, a known
matching `Helvetica Neue` can precede `Arial`; the substring match is `MODERATE`.
Generic names are `serif`, `sans-serif` (also `sans serif`) and `monospace`.

Numeric weights may include fractions in 1..1000. Labels select buckets centered
on hundreds: `thin`, `extra-light`, `light`, `regular`, `medium`, `semibold`, `bold`,
`extra-bold`, `black`, `extra-black`. Boundaries halfway between centers belong to
the heavier bucket; the endpoint buckets extend to 1 and 1000. `normal` aliases
`regular`, and `semi` aliases `semibold`. Give exactly one Value or Label per
preference. Omitted criteria are unrestricted; at least one criterion is required.

## Supply metadata and handle results

Use actual metadata in `Entry.Actual`; never fill unknown fields from the request.
Empty family/slant and zero weight mean unknown. `Generics: nil` means unknown
classification; an empty non-nil slice means no generic memberships. `Aliases`
adds catalog family names, and lower nonnegative `SourceOrder` values break ties
in favor of earlier configured sources.

Inspect `Confidence` and `Explanation` before obtaining the resource:

| Confidence | Meaning |
| --- | --- |
| `HIGH` | Known attributes satisfy first choices, including buckets and generic memberships. |
| `MODERATE` | Known attributes satisfy a later choice or a family substring. |
| `LOW` | A requested attribute or classification remains unknown. |
| `NONE` | No candidate qualifies; no font is selected. |

Known matches rank before uncertain ones. Use `errors.Is` for
`fontfind.ErrInvalidRequest`, `ErrInvalidCatalog` and `ErrAmbiguous`; errors are
separate from a successful `NONE` result. Do not mutate requests or entries during
matching. Consult `go doc github.com/npillmayer/fontfind/matching Match` for the
complete tie-breaking order.

For inspected variable designs, `InstanceCoordinates(request, face, explicit)`
returns actual planned attributes, a complete axis tuple and an eligibility bool.
Check the error and bool. Normally `systemfont.MatchCatalogsForPreparation`
performs this step and returns the preparation plan for you.
