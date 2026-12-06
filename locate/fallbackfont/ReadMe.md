# fallbackfont

## Read the packaged default

```go
package main

import (
    "fmt"
    "log"

    "github.com/npillmayer/fontfind/locate/fallbackfont"
)

func main() {
    source, err := fallbackfont.Default()
    if err != nil {
        log.Fatal(err)
    }
    data, err := source.ReadFontData()
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(source.Name, len(data))
}
```

The embedded default is `Go-Regular.otf`. Use `fontfind.FallbackFont()` when only
the root package is needed. Neither call requires a font installation or network.
Embedded fonts have no local OS path; obtain and export them to create one.

## Search the embedded set

Use `fallbackfont.Find()` as a legacy `locate.FontLocator`, or call
`FindFallbackFont("Go-Regular", fontfind.StyleNormal, fontfind.WeightNormal)`
directly. Matching uses filename and style/weight heuristics. A miss returns an
error so later providers can run. To choose the default without a search, call
`Default()` explicitly.

See the [resolver example](../README.md#use-legacy-providers) for a complete
pipeline. Embedded fallback metadata does not satisfy strict catalog matching.
