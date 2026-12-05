# TySE: Font Discovery, Resolution, and Variable-Font Instancing

**Status:** Architectural proposal / implementation notes  
**Date:** 2026-12-05

## Executive summary

TySE should have a dedicated **font preparation layer** in front of its typesetting engine. Given a user-facing font request (for example, *Roboto Bold*, weight 700), that layer should discover available font faces, choose a suitable face, and—if the selected face is variable—materialize a static OpenType instance at the requested axis coordinates. The result should be an immutable, cacheable font file that TySE can parse, shape, typeset, subset, and embed in a PDF without needing to know how the font was originally distributed.

The font-discovery Go library already being extended for TySE is a natural home for this functionality and can expose a standalone CLI. Architecturally, however, **discovery**, **resolution**, and **preparation** should remain distinct components.

A practical implementation strategy is to start with FontTools `varLib.instancer` as a subprocess-backed instancing implementation, establish the Go API/CLI/cache contract, and only then consider a native Go instancer.

## 1. Motivation and scope

TySE's usual output is PDF. Its existing OpenType parsing and shaping infrastructure benefits from consuming concrete font outlines and metrics. Variable fonts complicate this because a design-space location must be selected and variation-dependent outlines, metrics, and layout data evaluated.

Rather than requiring the core typesetter to handle all of these variation mechanisms, the preparation layer can perform that work once per requested font instance. Benefits:

- A uniform static-font input contract for the typesetter and PDF pipeline.
- Reusable font instances across documents through a content-addressed cache.
- No repeated interpolation during text shaping and layout.
- A useful standalone CLI for inspection, resolution, and preparation.
- A clear future insertion point for licensing checks, diagnostics, font subsetting, and project-local or remote fonts.

This proposal concerns the **selection and preparation of fonts**. It does not prescribe the internals of TySE's text layout, math layout, or PDF painter.

## 2. Proposed architecture

```text
User font specification
  family = "Roboto"
  weight = 700
  style  = normal
  stretch = normal
  optional axes: opsz=12, ...
            |
            v
       Font discovery
    installed / project fonts
            |
            v
       Font resolution
   exact face / variable match / fallback
            |
       +----+----+
       |         |
  Static face  Variable face
       |         |
       |    Resolve axes
       |         |
       |    Static instancing
       |         |
       +----+----+
            |
            v
    Immutable prepared font
    + provenance / metrics
            |
            v
      TySE shaping/layout
            |
            v
      PDF glyph usage scan
            |
            v
      Optional subsetting
            |
            v
         PDF embedding
```

### Separation of responsibilities

| Component | Responsibility |
| --- | --- |
| **Discovery** | Enumerate candidate fonts, files and collection faces; read their metadata. |
| **Resolution** | Match family, weight, style, stretch and optional variation requests; apply policy for fallbacks. |
| **Preparation** | Instantiate variable fonts when necessary, cache results, record provenance, and return a concrete font face. |
| **TySE** | Shape/layout using prepared font data, then render and embed fonts in PDF. |

These can share a Go repository or executable while retaining separable APIs.

## 3. Matching and resolution policy

For a request such as `family=Roboto`, `weight=700`, `style=normal`:

1. Look for an appropriate installed static face (Roboto Bold).
2. Look for a compatible variable face whose relevant axis ranges cover the request (for example `wght=700`).
3. If necessary, apply defined fallback/substitution policy (for example a nearby static weight or another family).

An exact static face and a variable face instantiated at the exact requested coordinates are generally preferable to a mismatched static weight. The precise ranking should be a documented policy, not an accidental consequence of discovery order.

### Axis handling

- Use the font's `fvar` axis definitions (min/default/max), plus `avar` coordinate remapping where applicable.
- Map standard user-facing properties to standard axes where supported: `wght` for weight, `wdth` for width, `ital`/`slnt` for italic or slant. Do not blindly map arbitrary nonstandard axes.
- For a conventional `wght` axis, CSS weight 700 usually corresponds to axis coordinate 700, but check the actual axis range and semantics.
- Preserve the distinction between **requested CSS-like properties** and **resolved axis coordinates**. Record any clamping or substitutions as diagnostics.
- Unspecified axes should normally take their font-defined defaults unless an explicit policy says otherwise.
- A named instance can provide a useful starting set of coordinates but does not replace explicit axis resolution.

### Optical size (`opsz`)

Optical size is not necessarily a property of a family/weight pair. The same face may need distinct instances for 10 pt body text, 24 pt headings and 48 pt display text. A preparation API should therefore support an explicit `opsz` coordinate. If none is provided, initially use the font-defined default rather than guessing an optical size.

This argues for **on-demand instancing** and caching by the complete resolved axis tuple, not one static file per style name.

## 4. Suggested Go data model

Illustrative interfaces (adapt to the existing font-discovery package):

```go
type FontQuery struct {
    Family  string
    Weight  int              // CSS-like 100..900 request
    Style   string           // normal, italic, oblique
    Stretch float64          // CSS-like percentage, e.g. 100
    Axes    map[string]float64 // explicit OpenType axis coordinates
}

type ResolvedFont struct {
    SourcePath  string
    SourceIndex int          // index of a face inside TTC/OTC
    Family      string
    PostScript  string
    Axes        map[string]float64 // fully resolved axis tuple
    IsVariable  bool
    Diagnostics []string
}

type PreparedFont struct {
    Path        string
    FaceIndex   int
    Family      string
    PostScript  string
    SourcePath  string
    SourceIndex int
    Axes        map[string]float64
    Generated   bool
    CacheKey    string
}
```

A useful high-level entry point could be:

```go
func (p *Preparer) Prepare(ctx context.Context, q FontQuery) (PreparedFont, error)
```

Internally, expose matching and instancing as independently testable operations:

```go
func (r *Resolver) Resolve(ctx context.Context, q FontQuery) (ResolvedFont, error)

type Instancer interface {
    Instantiate(ctx context.Context, src ResolvedFont, dst string) error
}
```

The API should also allow an *exact-match* mode that reports failure rather than substituting a font silently.

## 5. CLI design

A small command-line program such as `tyse-font` could provide three distinct operations:

### Resolve a user-facing request

```sh
tyse-font resolve \
  --family "Roboto" \
  --weight 700 \
  --style normal \
  --json
```

Output: selected source file/face, metadata, resolved axes, whether instancing is required, and any fallback decisions.

### Prepare a concrete face

```sh
tyse-font prepare \
  --family "Roboto" \
  --weight 700 \
  --style normal \
  --output ./fonts/ \
  --json
```

Output: path to the original static face or a generated, cached static instance, together with provenance information.

### Instantiate an explicit font file

```sh
tyse-font instantiate Roboto-VF.ttf \
  --axis wght=700 \
  --axis wdth=85 \
  --output Roboto-BoldCondensed.ttf
```

Machine-readable `--json` output is especially useful for build tooling and TySE integration. These commands illustrate a proposed interface, not currently implemented CLI flags.

## 6. Instancing implementations

### FontTools: recommended reference/initial backend

FontTools provides `varLib.instancer`:

```sh
python3 -m pip install fonttools

fonttools varLib.instancer \
  MyVariableFont.ttf \
  wght=700 wdth=85 \
  --static \
  -o MyFont-BoldCondensed.ttf
```

`--static` fixes unspecified axes at their defaults, producing a fully static font rather than a partially variable one. Without that option, an explicit axis may be pinned while other axes remain variable.

This is a good starting backend because it avoids coupling the initial CLI/cache work to the more difficult OpenType variation algorithms. Pin and test an explicit FontTools version in reproducible builds. The exact support for advanced font features should be tested against representative fonts.

**Reference:** https://fonttools.readthedocs.io/en/latest/varLib/instancer.html

### Go alternatives for investigation

- **seehuhn/go-sfnt** — https://github.com/seehuhn/go-sfnt . Investigate the `Font.Instantiate` API, variation handling, ability to write static fonts, and current license. At the time of this discussion it appeared particularly relevant as a pure-Go approach; verify the exact supported table coverage and licensing before adoption.
- **boxesandglue/textshape** — https://github.com/boxesandglue/textshape . Worth inspecting for variable-font processing, shaping, and potential subsetting/instancing integration. Verify whether it provides a complete static-file instancer for the intended input fonts.

A native Go backend could eventually replace the subprocess without changing the user-facing interface. Avoid integrating another entire font representation into TySE merely to obtain instancing, unless the tradeoff is worthwhile.

## 7. What instancing must resolve

Physical instancing is more than choosing a master outline. Depending on the font, a static output must account for:

| OpenType table / mechanism | Role |
| --- | --- |
| `fvar` | Axis definitions, limits, and named instances. |
| `avar` | Nonlinear coordinate mapping. |
| `gvar` | TrueType glyph-outline deltas. |
| `CFF2` | Variable CFF outline data. |
| `HVAR` / `VVAR` | Variation-dependent horizontal/vertical metrics. |
| `MVAR` | Font-wide metric adjustments. |
| `GDEF` / `GPOS` | Variation-indexed layout measurements where present. |
| `GSUB` FeatureVariations | Substitution choices conditional on variation coordinates. |
| `cvar` | Variation of TrueType CVT values used for hinting. |
| Other advanced variation mechanisms | May require extra handling; validate actual instancer support. |

The output must remain internally consistent for the glyph outlines, advances, font metrics and shaping/layout behavior actually used by TySE. Removing variation tables without evaluating their effects is not sufficient.

In particular, shape a test string both against the variable font at the chosen coordinates and against the generated static instance; glyph selection, glyph advances, and placements should agree within expected rounding tolerances.

## 8. Cache and provenance

Store generated instances in a dedicated TySE-managed cache, **not** in system font directories. A possible Unix-like location is:

```text
~/.cache/tyse/fonts/
  <cache-key>.ttf
  <cache-key>.json
```

Use platform-appropriate cache paths, for example via Go's `os.UserCacheDir`.

The cache key should incorporate:

- Content hash or reliable fingerprint of the original font bytes.
- Source face index for TTC/OTC collections.
- All resolved variation-axis coordinates, in canonical order.
- Instancer/backend identifier and version.
- Any relevant preparation options.

Do not key only by family/style or source filename: a file may change, and different axes can generate different instances. Generate atomically (temporary file, validation, rename) so concurrent processes do not expose partial files.

Retain source path, source index, axis tuple, requested specification, actual resolved face and any substitutions. The output should be reproducible and diagnostics should make the resolution process visible:

```text
Requested: Roboto Bold
Resolved:  Roboto Variable
Axes:      wght=700, wdth=100
Generated: yes
Cached:    <cache-directory>/<key>.ttf
```

## 9. PDF pipeline and subsetting

Physical instancing is convenient for TySE's PDF-oriented pipeline, but it is conceptually separate from **font subsetting**.

- **Instancing** fixes a location in the font's variation design space and materializes suitable outlines, metrics and layout data.
- **Subsetting** eliminates glyphs and other data not needed in a particular PDF.

Recommended initial pipeline:

```text
variable source
   -> static instance
   -> TySE shaping and layout
   -> collect actually used glyph IDs
   -> subset static font
   -> embed in PDF
```

A PDF writer can, in principle, build a static subset directly from instantiated glyphs without generating a whole standalone font first. But producing a concrete reusable static font is a simpler architectural boundary for the first implementation.

Check font embedding permissions and licensing before storing, redistributing, or embedding derived fonts. Not all installed fonts grant the same rights.

## 10. Relationship to OpenType MATH

TySE is separately considering support for OpenType `MATH` tables for mathematical typesetting. Pre-instancing allows the math parser and layout engine to operate mostly against resolved static font data instead of tracking variation coordinates in every calculation.

However, **test the chosen instancer's handling of math-specific data**, including device/VariationIndex-based measurements where present. Pre-instancing simplifies the consumer; it does not automatically guarantee that every MATH-related variation was resolved correctly.

## 11. Recommended implementation sequence

1. **Define the Go contracts and CLI output.** Separate discovery, resolution and preparation; specify exact-match, substitution and axis policies.
2. **Implement deterministic matching.** Handle static faces, variable axes, source collection indices and useful diagnostics.
3. **Wrap FontTools as the first instancer.** Pin the backend version; accept explicit coordinates; validate that the result is fully static.
4. **Build a content-addressed cache.** Use source hashes, canonical axis tuples, backend version, atomic writes and provenance records.
5. **Connect TySE.** Return prepared font paths/faces to the existing parser/shaper; defer subsetting until glyph usage is known.
6. **Test against reference fonts.** Include TrueType `gvar` and CFF2 fonts; compare outline/metric and shaping behavior before/after instancing; exercise `opsz`, `wght`, `wdth`, and variable layout data.
7. **Evaluate a pure-Go backend.** Only after the API and test corpus are stable, decide whether implementing or adopting an internal instancer provides enough benefit.

## 12. Design decisions and remaining questions

**Recommended decisions**

- Expose font preparation from the existing discovery library, with its own CLI.
- Keep matching, resolution, instancing, and caching modular.
- Return a concrete immutable font face/file plus provenance to TySE.
- Use lazy, cache-backed instancing with a complete axis tuple.
- Start with FontTools to reduce implementation risk.
- Keep subsetting downstream of layout.

**Questions to settle during implementation**

- What is the exact priority between a static exact face and an equivalent variable instance?
- Should missing weights be clamped, synthesized, substituted, or rejected by default?
- How should `opsz` be requested for different text sizes and cached?
- What compatibility surface should the backend guarantee for TrueType, CFF2, advanced substitutions and MATH variation values?
- Should generated fonts be exposed as files, in-memory byte slices, or both?
- What licensing checks are expected in the CLI versus the PDF writer?

## References

- OpenType Font Variations overview: https://learn.microsoft.com/en-us/typography/opentype/spec/otvaroverview
- OpenType `fvar`: https://learn.microsoft.com/en-us/typography/opentype/spec/fvar
- OpenType `avar`: https://learn.microsoft.com/en-us/typography/opentype/spec/avar
- OpenType `gvar`: https://learn.microsoft.com/en-us/typography/opentype/spec/gvar
- OpenType `MATH`: https://learn.microsoft.com/en-us/typography/opentype/spec/math
- FontTools instancer: https://fonttools.readthedocs.io/en/latest/varLib/instancer.html
- FontTools repository: https://github.com/fonttools/fonttools
- Go `go-sfnt`: https://github.com/seehuhn/go-sfnt
- Go `textshape`: https://github.com/boxesandglue/textshape
