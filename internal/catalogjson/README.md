# catalogjson

Use this internal helper when decoding saved catalog JSON into reader structs.
It applies `encoding/json` decoding and rejects repeated object members, including
different spellings that bind to the same struct field. Discard the destination
on any error.

The following example can run from a package inside the fontfind module:

```go
package main

import (
    "fmt"
    "log"

    "github.com/npillmayer/fontfind/internal/catalogjson"
)

func main() {
    var record struct {
        Family string `json:"family"`
        Weight int `json:"weight"`
    }
    data := []byte(`{"family":"Example","weight":400}`)
    if err := catalogjson.Unmarshal(data, &record); err != nil {
        log.Fatal(err)
    }
    fmt.Println(record.Family, record.Weight)
}
```

An object containing both `"weight"` and `"Weight"` is rejected for this struct,
even if the values agree. Map keys and unknown fields remain case-sensitive.
Repeated array records are allowed. Unknown fields follow normal `encoding/json`
behavior; validate the catalog's required fields and semantics after decoding.

Application callers should use `systemfont.InspectCatalog` or the provider's
catalog API instead of importing this internal package.
