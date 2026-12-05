# fontfind: Find and Obtain Fonts for TySE

**Status:** Saved-catalog matching and `fontfind find` implemented; obtaining and catalog management next  
**Date:** 2026-12-05

## Purpose

Follow the [README mission](../ReadMe.md#mission-statement):
“I want to find and obtain a certain font.”

fontfind manages catalogs, selects fonts from a few criteria, and obtains a
single concrete static font that an application can load. It serves TySE through
a Go library and provides the same capabilities through a CLI. Local fonts,
collections, variable fonts and Google Fonts belong to this scope.

This revision replaces the earlier Observation/Evidence framework, generic
per-field fact states, observation histories and public completeness/identity
machinery. Those proposed types and inspection interfaces are no longer the
implementation plan. The existing strict API remains unchanged.

## Library and CLI responsibilities

| Operation | Responsibility |
| --- | --- |
| Manage catalogs | Create/import, inspect and explicitly refresh catalogs for configured sources. |
| Find | Interpret ordered preferences, search catalogs and select a candidate with a confidence level and explanation. |
| Obtain | Read or download the selected resource, extract a collection face or instantiate a variable font when required, and load/cache the concrete result. |
| Cache/export | Store fonts in a configured shared cache or project folder and return bytes or a confirmed local path. |

The ordinary flow is:

```text
descriptor -> catalog search -> ranked selection -> obtain concrete font
                                                   -> TySE or exported file
```

Finding and obtaining remain separable so a CLI can explain a selection without
downloading or instantiating it. TySE owns shaping, layout, PDF rendering and
subsetting after glyph usage is known.

## Catalogs and targeted metadata reads

Catalogs are central. Use saved fontconfig catalogs where available, saved
macOS catalogs, the Windows PowerShell/WPF export, and the Google Fonts catalog
for online discovery. Catalog management and refresh are explicit operations;
ordinary lookup does not launch an exporter. Keep installed-catalog precedence
and existing readers as documented in the
[systemfont guide](../locate/systemfont/ReadMe.md).

A catalog entry needs practical information: family names, available numeric
weight/slant, a resource location, and collection or variation information where
available. Missing metadata stays unknown. It does not need a public history of
claims or a verification framework.

Search named families from catalog metadata first. Read candidate font files
only when extra information is needed, such as a collection index, macOS
weight/slant or variable-axis definitions. These reads remain separate from
catalog enumeration and use the retained source filesystem. Do not read every
installed font to build another metadata index.

Broader criteria such as “sans serif” need documented catalog classifications or
configured equivalence groups. Do not silently invent a classification from a
filename. The initial generic buckets and membership rules are defined below.

Directory scanning remains the existing host-based, best-effort, unverified
fallback. It does not become a source of verified matches.

## Descriptors and ordered preferences

Descriptors express preferences from most specific/preferred to less specific
or less preferred. The README example can be written as follows; file syntax
is illustrative YAML. The implemented CLI reads the equivalent JSON schema
documented below:

```yaml
name: [Helvetica, sans-serif]
weight: [400, semi, bold]
```

The request prefers an exact Helvetica family match, then a family containing
Helvetica, otherwise another sans-serif family. It prefers weight 400, otherwise
semibold, otherwise bold. Values within each list retain their order;
normalization must not discard that order.

Use numeric weight as the underlying value, preserving the existing 1..1000
range including fractions. Accept documented labels and synonyms through
equivalence buckets; they do not overwrite a font's actual numeric metadata.
Keep upright, italic and oblique distinct. Optional stretch and axis coordinates
can extend the descriptor when their selection rules are defined.

The new descriptor format belongs to the broader matching workflow. Its Go
representation is `matching.Request`, separate from the existing `Descriptor`
and strict `Request`. Descriptor-file decoding belongs to the CLI layer.

### Family names and generic buckets (agreed)

Each named family preference tries exact matches, then substring matches, before
advancing to the next preference. Compare catalog family names using Unicode NFC,
collapsed whitespace and case-insensitive comparison. Punctuation and words
remain significant. An exact match compares the full normalized name; a substring
match finds the normalized requested name inside the normalized catalog family
name. It is not a regular-expression match or limited to a name prefix.

Catalog-provided alternate names for the same family can match. Keep substitutes
as separate preferences rather than declaring them aliases of the requested
family. For example:

```yaml
name: [Helvetica, Arial, sans-serif]
```

The family search order is:

1. Exact Helvetica.
2. Families containing Helvetica, such as Helvetica Neue.
3. Exact Arial.
4. Families containing Arial.
5. Members of the sans-serif bucket.

Thus an eligible Helvetica Neue match precedes an eligible Arial match.
Similarly, Times can match Times New Roman. A substring match is rated
`MODERATE` when the other criteria are established; it never qualifies for
`HIGH`, even for the first family preference. Preference order determines
ranking; confidence describes the selected match. Report the actual selected
family and explain the substring match, for example “Requested Helvetica;
selected Helvetica Neue by family-name substring.” Do not relabel the result
as Helvetica.

The initial generic buckets are:

| Bucket | Meaning |
| --- | --- |
| serif | Known serif classification |
| sans-serif | Known sans-serif classification |
| monospace | Known fixed-width classification |

Membership can overlap: a font may be both serif and monospace. Use catalog
classification where available, or an explicit family-to-bucket assignment
stored alongside the catalog. Missing classification remains unknown; do not
infer membership merely from a filename or a substring of the family name.

Reserve these generic keywords in the new descriptor, with case-insensitive
comparison and normalized whitespace, and accept `sans serif` as an alias for
`sans-serif`. Other strings are family-name preferences. An explicit form such
as `{family: "sans-serif"}` forces family-name interpretation when a real name
collides with a keyword; quoting a scalar alone does not provide that distinction.
Generic preferences use bucket membership, not family-name substring matching.

Assuming the other first-choice criteria also match, `name: [sans-serif]` can
produce `HIGH` with known membership. Using the generic alternative in
`name: [Helvetica, sans-serif]` produces `MODERATE`. Unknown classification cannot
establish a `HIGH` generic match. Choosing among several eligible members is a
separate ranking decision; a bucket does not designate one universal substitute.
These rules apply only to the new matcher, leaving strict literal matching
unchanged.

### Weight buckets and aliases (agreed)

Named weights use the boundaries already implied by the existing
[`WeightLabel`](../selection.go) helper. Numeric requests remain exact; these
buckets apply when a descriptor requests a weight label.

| Bucket | Nominal weight | Numeric range |
| --- | ---: | --- |
| thin | 100 | 1 <= w < 150 |
| extra-light | 200 | 150 <= w < 250 |
| light | 300 | 250 <= w < 350 |
| regular | 400 | 350 <= w < 450 |
| medium | 500 | 450 <= w < 550 |
| semibold | 600 | 550 <= w < 650 |
| bold | 700 | 650 <= w < 750 |
| extra-bold | 800 | 750 <= w < 850 |
| black | 900 | 850 <= w < 950 |
| extra-black | 1000 | 950 <= w <= 1000 |

Midpoint values belong to the heavier bucket: 550 is semibold, for example.
Fractional numeric weights use the same intervals. Unknown, non-finite or
out-of-range values belong to no bucket. The nominal value identifies the
bucket's center; it never replaces the font's actual numeric metadata.

Request labels accept case, spacing and hyphen variations, including
`Semi Bold`, `semi-bold` and `semibold`. The initial additional aliases are:

- `normal` -> `regular`
- `semi` -> `semibold`

This normalization applies to weight request labels; it does not change literal
family-name matching or derive numeric metadata from a font's descriptive style
label. Resolve request aliases without changing preference order.

Assuming the other first-choice criteria also match:

- `weight: [semibold]` can match actual weight 580 with `HIGH` confidence.
- `weight: [600, semibold]` can match 580 with `MODERATE` confidence, using the
  second weight preference.
- `weight: [600]` does not match 580 through the exact branch.

In every case the result reports the actual weight, including any fractional
part. These are new-matcher semantics; the strict API remains unchanged.

### Ranking rules and first examples (agreed)

Rank eligible candidates in this order:

1. Confirmed matches before uncertain matches. A known match to a declared
   alternative precedes an earlier preference with required metadata missing.
2. Family preference, with exact matches before substring matches within each
   named preference. Generic preferences use known bucket membership.
3. Slant preference, then weight preference, within the same family match tier.
4. Distance from a named weight bucket's nominal value. For semibold, 600
   precedes 580 when both are available; both can qualify for `HIGH`.
5. Configured source order, then normalized family name and resource path.
   Catalog row order must not affect the result.

For equal filesystem-relative paths, use recorded provenance origin as a final
stable key. If winning rows still tie, return an ambiguity error, including for
duplicate rows. Do not equate opaque filesystems by guessing OS paths. Catalog
adapters should remove duplicate records or supply distinct source priorities
and resource origins where appropriate. Tied rows below a better candidate do
not prevent selecting that candidate.

The first implementation makes no approximation outside the listed choices.
Known metadata contradicting every listed choice makes a candidate ineligible.
Missing requested metadata can leave a plausible candidate at `LOW`, with the
actual values still unknown. Unspecified criteria impose no restrictions and
do not lower confidence merely because their metadata is missing.

Use this descriptor for the first controlled examples:

```yaml
name: [Helvetica, Arial, sans-serif]
weight: [400, semi]
slant: [upright, italic]
```

All examples use readable catalogs and supported static resources. Candidates
are upright unless explicitly marked otherwise:

| Available candidates | Selected result | Confidence |
| --- | --- | --- |
| Helvetica 400; Helvetica Neue 400 | Helvetica 400 | HIGH |
| Helvetica 600; Helvetica Neue 400 | Helvetica 600 | MODERATE |
| Helvetica Neue 600; Arial 400 | Helvetica Neue 600 | MODERATE |
| Helvetica 400 italic; Helvetica 600 upright | Helvetica 600 upright | MODERATE |
| Helvetica with unknown weight; Arial 400 | Arial 400 | MODERATE |
| Only Helvetica with unknown weight | Helvetica, weight still unknown | LOW |
| Only Helvetica 700 | No match | NONE |

Later support for broader approximation, additional attributes or obtaining a
font after a source failure must be explicit; it does not change these rules.

## Confidence and explanations

The new workflow has four match-confidence levels: `HIGH`, `MODERATE`, `LOW`
and `NONE`. These summarize the selected match, not numerical probabilities or
a proof of complete font validation. Confidence is returned with the result;
the request does not carry a minimum-confidence threshold.

The four levels have the following meanings for the first matching operation:

| Confidence | Meaning |
| --- | --- |
| HIGH | Known metadata establishes every specified first preference, with an exact family-name match or known membership in a directly requested generic bucket. |
| MODERATE | Known criteria are matched using a family-name substring or a later declared preference. |
| LOW | Selection is plausible but required metadata is unknown. |
| NONE | No acceptable candidate can be selected under the configured policy. |

### HIGH: all specified first choices satisfied (agreed)

The new matcher's exact branch satisfies the first preference of every specified
criterion using known catalog metadata or targeted metadata reads:

- **Family:** a named family matches in full under the existing normalization
  rules (NFC, collapsed Unicode whitespace and case folding, with punctuation
  literal). Substring matches are `MODERATE`, not part of this exact branch.
  If the first preference is a generic group, known membership in that group
  satisfies the criterion.
- **Weight:** a numeric request matches numerically, including fractions. A
  label such as semibold matches the agreed bucket above, including request-label
  aliases. The selected numeric weight remains unchanged.
- **Slant and stretch:** match the requested values when specified.
- **Explicit axes:** the requested coordinates are supported without clamping.

Unspecified criteria impose no additional restrictions in the new matcher.
Missing metadata needed to establish one of these matches prevents `HIGH`.
Unknown actual values are never filled from the request.

A first-choice bucket is a complete criterion in its own right. Its breadth does
not reduce confidence when the font is known to satisfy it. For the README
example, Helvetica at weight 400 receives `HIGH`; Helvetica semibold uses the
second weight preference and receives `MODERATE`. A request containing only
sans-serif and semibold can receive `HIGH` when both classifications are known.
Using an equivalence bucket does not automatically mean a fallback was used.

Several fonts may satisfy the same first choices and each qualify for `HIGH`.
Choosing among them is a separate tie-breaking policy. Loading, extraction and
instancing are also separate from match confidence and can fail after selection.
This definition applies only to the new matcher; the existing strict API keeps
its exactness, ambiguity and unsupported-candidate rules unchanged.

### Explanations and operational errors

Report the actual selected attributes and a short explanation, such as
“Helvetica was available only in semibold; used the second weight preference.”
Do not replace unknown attributes with requested ones.

Confidence and errors answer different questions. A successfully searched catalog
with no acceptable match can yield `NONE`; unreadable catalogs, failed downloads
and failed instancing remain operational errors. Missing metadata may lower
confidence or require targeted reading. An unsupported or unpreparable font
cannot become a successfully obtained font merely by assigning it `LOW`.

Confidence must not conceal operational failures. The first matching operation
ranks already supplied static entries and performs no IO; catalog access,
resource reads and preparation retain their own errors. Continuing after an
operational failure is a later integration policy, not an implicit `LOW` match.
This does not alter existing strict rejection rules.

## Obtaining one concrete font

For an ordinary static font, load and retain its bytes or make a managed cache
copy. For a collection, establish and extract the selected face; never silently
take face zero. For a variable font, resolve the requested coordinates and
produce a fully static instance.

Unspecified axes initially use the font-defined defaults. Keep the requested
properties distinct from the chosen coordinates, including an explicit optical
size when supplied. Out-of-range coordinates, clamping and substitution need
documented policy and an explanation; the precise policy remains open.

FontTools remains the proposed first optional instancing backend. Its use is
explicitly configured; discovery and ordinary static-font use require neither
Python nor FontTools. The module stays pure Go, without cgo or a custom native
helper. No automatic dependency installation is introduced.

Validate backend support and static output with controlled fonts before claiming
support for an input format. Instancing must produce consistent outlines,
metrics and layout behavior; deleting variation tables is insufficient.
Unsupported input or an unavailable backend produces a clear error. A native Go
backend can be considered later without changing the user workflow.

TySE receives retained bytes or a managed concrete file. An original file path
alone does not promise immutable contents. TySE keeps the selected resource
through layout and painting; PDF subsetting remains downstream. Its parser and
renderer still determine which output formats they support.

## Results, storage and provenance

Keep the user-facing result small:

- The selected or obtained font resource.
- Actual family, numeric weight and slant, plus a face index/axis tuple when relevant.
- Match confidence and a short explanation of alternatives or approximations.
- Existing provider/source provenance and an optional confirmed local path.

Read source bytes through retained IO. `Path()` keeps its filesystem-relative
meaning; `LocalPath()` remains optional. Do not infer OS paths for virtual
filesystems. Preserve Google Fonts download-cache provenance. Materialize bytes
explicitly if a subprocess or an export needs a local file.

Allow a configured shared cache or project-specific directory. Generated fonts
belong in that storage, not in installed font directories. Content hashing is an
internal cache tool: key generated results by the source bytes, face index,
complete axis tuple, backend/version and relevant preparation options. Hash and
process the same retained bytes, and publish completed outputs atomically.
A source filename or family/style pair alone is not a sufficient instance key.

Retain enough information to explain where a result came from and to reuse it.
No public digest graph, observation log or per-property proof model is required.

## Compatibility

The existing strict API remains unchanged: `systemfont.FindStrict`,
`FindLocalFontStrict`, `locate.NewStrictResolverPipeline`, `Request` and their
match, ambiguity, error and cache behavior retain their current contracts.

In particular, unsupported requested-family candidates continue to block strict
selection, even alongside a supported exact alternative. Directory fallback
cannot satisfy strict matching. The new confidence levels do not replace
`MatchInfo`, redefine `IsExact` or make `HIGH` synonymous with strict success.
Collection/variable-font preparation is introduced through the new workflow.

The completed work recorded in [HANDOFFS.md](HANDOFFS.md) remains the foundation.
The supplied-entry matching operation, saved-catalog adapters and `fontfind find`
are implemented. Catalog management and the obtaining extensions remain planned.

## CLI scope

Use [`github.com/urfave/cli/v3`](https://pkg.go.dev/github.com/urfave/cli/v3)
for the CLI. Keep its command/flag types in the CLI layer; the matching library
and TySE-facing API remain independent of command-line parsing. The first CLI
increment uses v3.14.0, pinned in `go.mod`.

The CLI should expose catalog management, finding from descriptor files,
obtaining/caching/exporting concrete fonts, and explicit collection extraction
or variable-font instancing. Library operations supply the implementation;
the CLI adds input/output handling and useful human-readable or JSON reports.

`fontfind find` implements descriptor-file input, preference flags and text/JSON
output as documented below. Add cache/project-folder configuration and explicit
catalog refresh as the corresponding library operations become available.
Google Fonts access, downloads and external instancing follow the caller's
configured source/backend policy.

## Implementation sequence (agreed)

Build one working path at a time: a minimal matching library first, with a thin
CLI in the same initial increment, then expand both together. Introduce types
only as needed by the working operation and its tests.

1. **Turn matching rules into concrete examples.** Use small controlled candidate
   lists and expected results for Helvetica versus Helvetica Neue, weight
   alternatives, generic buckets, missing metadata and ties. Settle the remaining
   ranking decisions through those examples, then make them permanent tests.
   Family exact-then-substring order, generic buckets, weight buckets/aliases and
   the agreed confidence behavior form the starting cases.
2. **Implement one small matching operation.** Given a descriptor and catalog
   entries, return the selected resource, actual attributes, confidence and a
   short explanation. Keep matching independent of CLI parsing, downloads and
   instancing. Reuse catalog/IO code where useful while keeping the new matching
   policy separate from strict acceptance.
3. **Connect existing catalog readers and expose `fontfind find`.** Read a
   descriptor file, search a saved catalog and print a useful result or JSON.
   Use urfave/cli/v3 and call the same library operation TySE will use. This
   completes the first increment; do not wait for all obtaining features before
   exercising the CLI.
4. **Add obtaining and catalog management.** Begin with loading/exporting ordinary
   static fonts through existing resource APIs. Add catalog refresh commands,
   cache configuration and Google Fonts integration using existing facilities
   where possible.
5. **Add collection extraction and variable-font instancing.** Extend the
   obtaining step with the optional backend, controlled support checks and cache
   handling. Ordinary matching and CLI operations should continue to use the
   same workflow.

The first deliverable is implemented: find a static font from a saved catalog using ordered
preferences and return its resource, actual attributes, confidence and explanation
through both Go and the CLI. TySE can begin using that library operation without
waiting for collection or variable-font support, then consume the obtaining
extensions as they become available.

Keep the existing strict API and its regression tests unchanged throughout.
The CLI must not implement a second copy of matching policy, and public type
design should follow the concrete use cases rather than precede them as a
separate framework-building phase.

Use controlled catalogs and fonts for exact-then-substring preference order,
generic membership and keyword/name collisions, weight labels, unknown metadata,
ties, errors, Google cache behavior and retained IO. Test extraction and
instancing separately, including output usability and source changes. Keep the
ordinary suite offline; real external-backend tests should be opt-in. Preserve
the full offline race and pure-Go checks as implementation develops.

### First matching operation (implemented)

[`matching.Match`](../matching/match.go) is a stateless, pure-Go operation:

```go
func Match(ctx context.Context, request Request, entries []Entry) (Result, error)
```

The small public types live in the `matching` sub-package so existing root
`Request`, `Descriptor`, legacy confidence types and strict APIs keep their
contracts. A request can be constructed as follows:

```go
request := matching.Request{
    Families: []matching.FamilyPreference{
        {Name: "Helvetica"}, {Name: "Arial"}, {Name: "sans-serif"},
    },
    Weights: []matching.WeightPreference{{Value: 400}, {Label: "semi"}},
    Slants:  []fontfind.Slant{fontfind.SlantUpright, fontfind.SlantItalic},
}
result, err := matching.Match(ctx, request, entries)
```

An omitted criterion is unrestricted; at least one criterion is required.
`FamilyPreference.Literal` provides the keyword/name override. Each weight
preference supplies exactly one numeric `Value` or bucket `Label`. Numeric
matching uses equality without a tolerance. Bucket membership uses direct
interval comparisons, preserving fractional values immediately below boundaries.

An `Entry` supplies the existing `fontfind.ScalableFont` resource, authoritative
`Actual` attributes, optional catalog `Aliases`, generic memberships and a
nonnegative `SourceOrder` (lower first). `Generics == nil` means unknown
classification; a non-nil empty slice means known membership in none of the
three buckets. Nonempty memberships are the complete known set and can overlap.
Legacy font name/style/weight fields and filenames never fill missing metadata.

The result contains `Font`, `Actual`, `Confidence` and `Explanation`. A successful
selection retains its filesystem, relative path, optional confirmed local path
and provenance, including Google Fonts download-cache provenance. Its strict
`MatchInfo` is cleared on the returned copy; `HIGH` is not strict acceptance.
Requests and entries are not mutated. Callers must not mutate shared input
slices while matching is in progress.

No selection returns `matching.None` (`NONE`) and nil error. Invalid requests
wrap `fontfind.ErrInvalidRequest`; invalid entries wrap `ErrInvalidCatalog`.
All supplied entries are validated, including nonmatching rows. Unresolved
winning ties wrap `ErrAmbiguous`; context cancellation is preserved. Errors
return `NONE` with no selected resource. A nil context is allowed.

This operation ranks supplied entries for supported static resources. It performs
no catalog loading, font reads, support validation, downloads or instancing.
The caller admits supported resources; confidence does not establish support.
Explicitly reading `result.Font.ReadFontData()` can fail separately. The catalog
adapter and CLI below call this same operation; its ranking policy remains
independent of loading and command-line parsing. `Request.Validate()` lets
callers reject malformed preferences before catalog IO.

Controlled tests in [`matching/match_test.go`](../matching/match_test.go) cover
the agreed examples in every candidate order, Unicode names and literal
punctuation, aliases, generic keyword collisions and overlapping memberships,
all weight boundaries and fractional precision, unknown metadata and known
contradictions, source/tie rules, malformed input, cancellation and concurrent
read-only calls. Tracked virtual filesystems verify no IO during matching,
retained read errors, unchanged provenance, optional local paths and separation
from strict acceptance. The existing strict regression tests remain unchanged.

Validated on 2026-12-05:

```sh
go test ./matching -count=1 -timeout=30s
go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=60s
CGO_ENABLED=0 go test ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=60s
```

All passed. The full suites omit only the live Google Fonts network test;
controlled Google Fonts, catalog, provenance, IO and strict-regression tests run.
The pure-Go suite was rerun with build-cache access after the sandbox blocked a
cache read. The new package includes an executable `ExampleMatch`.

### Saved-catalog adapter and CLI (implemented)

[`systemfont.MatchCatalogs`](../locate/systemfont/matching.go) is the Go operation
behind the CLI:

```go
result, err := systemfont.MatchCatalogs(ctx, request, systemfont.MatchOptions{
    Catalogs: []systemfont.CatalogSource{
        {Provider: fontfind.ProviderFontconfig, Path: "saved/fontlist.txt"},
    },
    Generics: map[string][]string{
        "Helvetica Neue": {"sans-serif"},
    },
}, nil) // nil IO uses normal OS file access
```

Supply either ordered explicit `Catalogs` or `AppKey`, not both. `AppKey` reuses
the existing saved-catalog locations and precedence: fontconfig, macOS, Windows;
only an absent catalog permits trying the next. Explicit catalogs all participate
in one match, with their argument order supplying `SourceOrder`. A missing or
malformed explicit catalog is an error. Empty catalogs and valid catalogs with no
eligible candidate return `NONE`; missing catalogs are operational errors.

The adapter reuses the existing readers and IO/resource binding on every host.
It performs no directory scanning, catalog refresh, exporter execution, network
access or font download. Each call reloads the catalog; targeted macOS metadata
reads are cached per resource path for that call. Nil IO uses OS files. Injected
IO retains its filesystem and provenance without deriving local paths from names.
Catalog paths are paths on the caller's filesystem; font paths have the meaning
recorded in the catalog and are not rebased beside the catalog file.

Fontconfig and Windows trust their saved numeric attributes and explicit static
support metadata without opening font files. Legacy fc-list rows and incomplete
support records are rejected with `ErrUnverified`. Missing weight/slant may
produce `LOW` only when static support is established. macOS reads the files
of exact/substring family matches or explicitly known generic members, using
the existing metadata reader. A macOS request must include family preferences;
weight-only queries cannot trigger a scan of all font contents. Unknown generic
classification cannot trigger font inspection either. Supply generic assignments
to establish the families to inspect for a generic-only request.

`Generics` maps literal catalog families/aliases to their complete memberships.
Missing keys mean unknown; `[]` means no memberships; `null` is invalid. The same
NFC/whitespace/case equivalence applies to the family keys. Membership aliases and
overlap follow the matcher rules. Conflicting assignments for equivalent names
or aliases are errors, never an arbitrary map-order choice. These catalogs do
not provide the needed generic classification themselves; names and filenames
are not used to invent one.

Identical records for one resource are collapsed. Windows localized names merge
as aliases, with a deterministic catalog name reported as `Actual.Family` and
registration scopes preserved. Conflicting weight/slant records for one path
are ambiguous. For non-Windows catalogs, conflicting family records are also
ambiguous. Resources in different explicit sources retain their source priority.

Unsupported or unreadable candidates in a named match or known generic group
block selection, even beside a supported alternative. Unknown-classification
candidates have lower priority than confirmed matches: their support or
inspection problems may be bypassed only if the result is fully known (`HIGH`
or `MODERATE`). Otherwise those problems return an error with no selection,
rather than `LOW` or `NONE`. Strict rejection rules remain unchanged. Reading
a selected fontconfig/Windows resource may still fail later; a catalog match
does not promise that its file is readable or has not changed.

Build the CLI from this checkout:

```sh
go build -o /tmp/fontfind ./cmd/fontfind
/tmp/fontfind find --catalog fontconfig:/path/fontlist.txt \
  --family Helvetica --family Arial --family sans-serif \
  --weight 400 --weight semi --slant upright --slant italic --json
```

Repeat `--catalog FORMAT:FILE` in source order; formats are `fontconfig`, `macos`
and `windows`. Without it, `--app-key` defaults to `fontfind`. Preference flags
are repeatable and ordered; commas are literal characters, not separators.
Omitting a criterion leaves it unrestricted. At least one criterion is required.
No confidence threshold is imposed by the command.

`--descriptor request.json` replaces all preference flags. The JSON file is:

```json
{
  "name": ["Helvetica", "Arial", "sans-serif"],
  "weight": [400, "semi"],
  "slant": ["upright", "italic"]
}
```

Use `{"family":"sans-serif"}` in the `name` array for a literal family whose
name collides with a keyword. Numeric JSON weights are numbers; strings are
bucket labels. `--generics groups.json` reads a separate object such as
`{"Helvetica Neue":["sans-serif"],"Example Mono":["serif","monospace"]}`.
Unknown/duplicate fields, null values, trailing JSON and unsupported descriptor
criteria are rejected. YAML decoding is not implemented in this increment.

Text and JSON output include the actual attributes, confidence, explanation,
relative `path`, optional confirmed `local_path`, provider, storage source and
origin. JSON uses `confidence`, `explanation`, `actual` and `resource` fields;
unknown actual values are `null`. Windows `scope` retains the existing numeric
bitset (1 system, 2 user, 3 both). `NONE` omits `actual` and `resource`.

Exit status is 0 for a selected font, including `LOW`; 1 for `NONE`; and 2 for
invalid input or operational errors. Results go to stdout; errors go to stderr
without a successful result. Help exits 0 without catalog IO. Output errors
propagate as command failures. The CLI calls the Go adapter and contains no
second implementation of matching policy.

Controlled integration tests cover all three saved formats, both filesystem
read interfaces, source ordering, catalog precedence, aliases and duplicate
conflicts, scoped macOS reads, generic assignments, support versus unknown
attributes, cancellation and concurrent calls. Command tests cover descriptor
and flag equivalence, literal commas/keywords, JSON and human output, local and
virtual provenance, empty/malformed input, help, output errors and exit codes.
Collection extraction, variable instancing, catalog management, obtaining/export
commands and Google Fonts catalog integration remain subsequent increments.

Validated on 2026-12-05 after connecting the catalog readers and CLI:

```sh
go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=60s
CGO_ENABLED=0 go test ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=60s
CGO_ENABLED=0 go build -o /tmp/fontfind-catalog-cli ./cmd/fontfind
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/fontfind-catalog-cli.exe ./cmd/fontfind
```

All passed. The full suites omit only the live Google Fonts network test and
include the existing strict regression tests. The pure-Go suite and CLI builds
were rerun with build-cache access after sandbox cache-read denials. The Windows
check is cross-compilation; native Windows execution was not performed.

## References

- [fontfind mission and existing APIs](../ReadMe.md)
- [Existing handoff contracts and validation](HANDOFFS.md)
- [Saved catalogs and exporters](../locate/systemfont/ReadMe.md)
- [TySE font-loading design](../../tyse/doc/DESIGN.md)
- [urfave/cli/v3 package documentation](https://pkg.go.dev/github.com/urfave/cli/v3)
- [FontTools instancer documentation](https://fonttools.readthedocs.io/en/latest/varLib/instancer.html)
