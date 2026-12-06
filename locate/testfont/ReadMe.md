# testfont

Place fixture fonts directly in a `testdata` directory beside your test file,
then embed that directory. This example expects `testdata/Example-Regular.ttf`:

```go
package myapp_test

import (
    "embed"
    "testing"

    "github.com/npillmayer/fontfind"
    "github.com/npillmayer/fontfind/locate/testfont"
)

//go:embed testdata/*
var fixtures embed.FS

func TestFontFixture(t *testing.T) {
    find := testfont.Find(fixtures)
    source, err := find(fontfind.Descriptor{
        Pattern: "Example-Regular", Style: fontfind.StyleNormal, Weight: fontfind.WeightNormal,
    })
    if err != nil {
        t.Fatal(err)
    }
    if source.Name != "Example-Regular.ttf" {
        t.Fatalf("selected %q", source.Name)
    }
    data, err := source.ReadFontData()
    if err != nil {
        t.Fatal(err)
    }
    if len(data) == 0 {
        t.Fatal("empty font fixture")
    }
}
```

Keep only fonts in that directory. The locator does not recurse and, on a name
miss, returns the last non-directory entry. Check the selected name when testing
discovery. Its filename-derived metadata is unverified; use controlled catalog
fixtures for strict-match tests.

For arbitrary `fs.FS` fixtures, bind a `fontfind.ScalableFont` directly with
`SetFS` instead. Neither embedded nor virtual sources require a local OS path.
