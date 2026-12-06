# fontregistry

Create a registry for each resolver policy. Store and retrieve resolved resources
using opaque keys generated from requests:

```go
package main

import (
    "fmt"
    "log"

    "github.com/npillmayer/fontfind"
    "github.com/npillmayer/fontfind/fontregistry"
)

func main() {
    registry := fontregistry.New()
    key := fontregistry.NormalizeFontname("Go", fontfind.StyleNormal, fontfind.WeightNormal)
    registry.StoreFont(key, fontfind.FallbackFont())
    selected, err := registry.GetFont(key)
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(selected.Name)
}
```

For strict requests, generate keys with `fontregistry.StrictFontKey(request)`.
Usually a [resolver pipeline](../locate/README.md) manages keys and acceptance for
you. Use `fontregistry.New()` when constructing that pipeline; recreate both when
changing providers, their order or configuration. `GlobalRegistry()` is available
when sharing the application's resolution policy is intentional.

Check `GetFont`'s error even if it returns a usable fallback. A miss remains an
error. `FallbackFont()` requests the fallback directly. `StoreFont` retains an
existing entry rather than replacing it.

Use `fontfind.Cache` for persistent font bytes; this registry stores resource
descriptors in memory. Get API details with
`go doc github.com/npillmayer/fontfind/fontregistry`.
