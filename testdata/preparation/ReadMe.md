# Controlled preparation fonts

`generate.py` creates original synthetic TrueType masters with one visible glyph,
two axes (`wght`, `wdth`), changing outlines, horizontal advances and GPOS kerning.
It uses no network or installed fonts. The generated TrueType fixtures and script
use the repository's license. The collection's final CFF face is the existing
`locate/fallbackfont/packaged/Go-Regular.otf`, with its existing license.

- `variable.ttf`: weight 100..900 (default 400), width 75..125 (default 100).
- `instance-default.ttf`: both default coordinates pinned by FontTools.
- `instance-700-125.ttf`: weight 700 and width 125 pinned by FontTools.
- `collection.ttc`: distinct static faces at 0/1, the variable face at 2 and CFF at 3.

Generated with FontTools 4.51.0. Rebuild explicitly with an interpreter that has
FontTools installed: `python generate.py`. Ordinary Go tests use these checked-in
bytes and controlled runners; they never invoke this generator or Python.

Opt into the real instancer test with `FONTFIND_TEST_FONTTOOLS_PYTHON=/path/to/python`
and `go test . -run '^TestFontToolsIntegration$' -count=1`. It compares usable
outlines, advances and static GPOS output with the expected instance and also
instances the selected variable collection face. No live service or host fonts
are used. Byte stability across FontTools releases is not promised.
