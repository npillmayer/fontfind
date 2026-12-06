# fontcache

Use this internal package for content-addressed objects and opaque identity
references. Application callers should use `fontfind.Cache` or
`googlefont.Obtain`, which validate font support before storage.

## Store and retrieve validated bytes

This example runs from within the fontfind module. It obtains valid font bytes,
stores them in a temporary cache, and publishes a reference only after storage:

```go
package main

import (
    "context"
    "fmt"
    "log"
    "os"

    "github.com/npillmayer/fontfind"
    "github.com/npillmayer/fontfind/internal/fontcache"
)

func main() {
    ctx := context.Background()
    obtained, err := fontfind.Obtain(ctx, fontfind.FallbackFont())
    if err != nil {
        log.Fatal(err)
    }
    root, err := os.MkdirTemp("", "fontcache-example-")
    if err != nil {
        log.Fatal(err)
    }
    defer os.RemoveAll(root)
    data := obtained.Bytes()
    if _, _, err := fontcache.Store(ctx, root, data); err != nil {
        log.Fatal(err)
    }
    identity := "example-v1:packaged-go-regular"
    if err := fontcache.Remember(ctx, root, identity, data); err != nil {
        log.Fatal(err)
    }
    saved, path, err := fontcache.Lookup(root, identity)
    if err != nil {
        log.Fatal(err)
    }
    fmt.Println(len(saved), path)
}
```

Use `Object(root, Digest(data))` to retrieve directly by digest. `Store` reports
whether identical bytes were already present. Keep the root and input bytes
stable during each call and supply a non-nil context. The filesystem must support
hard links; entries are never overwritten to repair conflicts.

Use `errors.Is(err, fs.ErrNotExist)` for an absent object/reference and
`errors.Is(err, fontcache.ErrCorrupt)` for malformed or altered cache data.
A reference with a missing target is corrupt, rather than a download cache miss.
Objects are limited to `MaxFontBytes` (64 MiB); storing bytes does not itself
validate that they form a supported font.
