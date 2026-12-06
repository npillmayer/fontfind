# locate

## Resolve with strict catalog matching

Save an installed-font catalog under app key `myapp` first, for example with
`fontfind catalog refresh --provider macos --app-key myapp` on macOS. Then:

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/npillmayer/fontfind"
    "github.com/npillmayer/fontfind/fontregistry"
    "github.com/npillmayer/fontfind/locate"
    "github.com/npillmayer/fontfind/locate/systemfont"
)

func main() {
    pipeline := locate.NewStrictResolverPipeline(fontregistry.New(),
        systemfont.FindStrict("myapp", nil))
    request := fontfind.Request{
        Family: "Noto Sans", Weight: 400, Slant: fontfind.SlantUpright,
    }
    selected, err := pipeline.Resolve(context.Background(), request).Font()
    if err != nil {
        log.Fatal(err) // a fallback alongside this error is not an exact match
    }
    fmt.Println(selected.Match().Actual, selected.Path())
}
```

Choose a family and exact numeric weight/slant present in your catalog. Reuse the
pipeline while its provider policy stays the same; create a fresh registry and
locator after catalog changes. For ordered preferences and match confidence, use
[systemfont.MatchCatalogs](systemfont/README.md).

## Use legacy providers

The convenience functions accept `fontfind.Descriptor`, whose style and weight
are `golang.org/x/image/font` enums. This example needs no installed fonts:

```go
package main

import (
    "fmt"
    "log"

    "github.com/npillmayer/fontfind"
    "github.com/npillmayer/fontfind/locate"
    "github.com/npillmayer/fontfind/locate/fallbackfont"
)

func main() {
    request := fontfind.Descriptor{
        Pattern: "Go-Regular", Style: fontfind.StyleNormal, Weight: fontfind.WeightNormal,
    }
    promise := locate.ResolveFontLoc(request, fallbackfont.Find())
    selected, err := promise.Font()
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(selected.Name)
}
```

Pass more locators to try them in order. These convenience functions share the
global registry. For independent policies use `NewResolverPipeline` with
`fontregistry.New()` and `FontLocatorWithContext` functions. Adapting a legacy
locator in a wrapper does not make its work cancellable.

## Wait with a deadline

Call `promise.FontWithContext(waitCtx)` to bound one wait. A canceled wait leaves
the search and other waiters running. Pass a context to `pipeline.Resolve` to
control the search itself; providers must cooperate with cancellation. Repeated
or concurrent calls on a completed promise return its same font and error.

Use `errors.Is` and `errors.As` to inspect retained lookup, filesystem and context
errors. Always inspect the error before accepting a returned fallback as a match.
