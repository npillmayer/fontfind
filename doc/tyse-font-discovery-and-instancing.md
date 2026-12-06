# fontfind: Find and Obtain Fonts for TySE

**Status:** Saved-catalog matching, import/inspection/refresh, obtaining/export, managed caching, Google Fonts, targeted preparation, opt-in preparation-aware matching and project font collection during Hugo preparation implemented in Go and CLI  
**Date:** 2026-12-06

## Purpose

Follow the [README mission](../README.md#mission-statement):
“I want to find and obtain a certain font.”

fontfind manages catalogs, selects fonts from a few criteria, and obtains
concrete static fonts that applications can load. It exposes these operations
through a Go library and CLI. Local fonts, collections, variable fonts and
Google Fonts belong to this scope.

For TySE projects, discovery and obtaining belong in the preparation phase with
Hugo. Hugo or the user supplies a font-requirements file; fontfind collects the
declared fonts into the project's `fonts/` directory and generates a path-based
style-to-font mapping beside the consolidated HTML/CSS input. TySE consumes the
completed project files. This replaces the earlier direction of adding discovery
to the TySE typesetting application's execution path.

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
| Collect project fonts (planned) | Resolve a requirements file, obtain all declared fonts into a project `fonts/` directory, and generate TySE's path-based mapping YAML. |

The ordinary flow is:

```text
descriptor -> catalog search -> ranked selection -> obtain concrete font
                                                   -> bytes, cache or exported file
```

The agreed TySE project flow is:

```text
Hugo/user -> consolidated HTML/CSS + font requirements
                                      |
                               fontfind collection
                                      |
                         project/fonts/ + project/fonts.yaml
                                      |
                                  TySE rendering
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
[systemfont guide](../locate/systemfont/README.md).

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

Ordinary static fonts can now be loaded into a retained byte snapshot with
`fontfind.Obtain` and exported to an explicit new file. `fontfind.Cache` stores
validated snapshots; `googlefont.Obtain` explicitly downloads or reuses a saved
Google selection. `InspectFont` and `Prepare` now handle one explicitly supplied
resource. A collection requires a chosen face; zero is never assumed. Variable
TrueType preparation resolves all coordinates and produces a static instance.
`MatchCatalogs` remains static-only. `MatchCatalogsForPreparation` now provides
opt-in preparation-aware selection, without changing strict rejection.

Unspecified axes use font-defined defaults. Requested coordinates remain distinct
from output metadata, including explicit optical size when supplied. Unknown axes,
non-finite and out-of-range coordinates are errors. There is no clamping or
automatic optical-size selection.

FontTools is the optional instancing backend, using an explicitly supplied Python
interpreter with release 4.51.0 or later. Collection extraction is implemented in
Go. Discovery and ordinary static-font use require neither Python nor FontTools.
The module stays pure Go, without cgo, a custom native helper or automatic
dependency installation. No production Python script is embedded or generated;
Go invokes FontTools' existing command-line modules directly.

Validate backend support and static output with controlled fonts before claiming
support for an input format. Instancing must produce consistent outlines,
metrics and layout behavior; deleting variation tables is insufficient.
Unsupported input or an unavailable backend produces a clear error. A native Go
backend can be considered later without changing the user workflow.

Library clients can receive retained bytes or a managed concrete file. In the
agreed TySE project workflow, fontfind materializes project files during Hugo
preparation and TySE loads those files through the generated mapping. An original
file path alone does not promise immutable contents. TySE retains the loaded
resources through layout and painting; PDF subsetting remains downstream. Its
parser and renderer still determine which output formats they support.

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

## Project font collection during Hugo preparation (implemented)

Obtaining has three useful outcomes: access to owned binary data, a font stored
in a managed local cache, or a font copied into a designated project directory.
`Obtain`/`ObtainedFont.Bytes`, `Cache`, and individual `Export` already provide
these building blocks. The `collection` package adds batch collection and mapping
generation through a library operation and a thin CLI command.

Hugo or the user supplies the consolidated HTML/CSS and an explicit requirements
file. Collection resolves every declared default font, style rule and ordered
coverage fallback. Each selection is obtained as a concrete static font, using
the existing collection extraction and variable-font preparation facilities
when enabled. Downloads and external instancing remain explicit capabilities
controlled by the caller. A requirements file does not grant those capabilities.

The CLI operation is `collect`:

```sh
fontfind collect --requirements font-requirements.yaml --output project/
```

The library API, CLI and publication contract are described below. Collection is
a separate operation; existing single-font obtain/export contracts remain unchanged. The
output is a directory of font files plus a mapping, for example:

```text
project/
  document.html
  fonts.yaml
  fonts/
    fontfind-<regular-sha256>.ttf
    fontfind-<bold-sha256>.ttf
    .fontfind-owned.json
```

The generated mapping uses TySE's existing schema:

```yaml
# Generated by fontfind collect.
default: fonts/fontfind-<regular-sha256>.ttf
rules:
  - family: serif
    weight: 700
    slant: normal
    path: fonts/fontfind-<bold-sha256>.ttf
```

The digest placeholders above stand for full SHA-256 values of the obtained
bytes; actual filenames contain 64 lowercase hexadecimal digits. All generated
font references are relative to the output mapping and point into the project's
`fonts/` directory.
The project is usable after relocation without the source machine's installed
fonts or managed cache. Project files come from the obtained snapshots, including
virtual source filesystems; no OS source path is inferred. Identical obtained
bytes are stored once, with multiple mapping entries referring to that file.

The requirements must distinguish document-style selectors from font search
preferences. A rule for CSS `serif / 700 / normal` can select a font whose family
or weight differs through declared preferences. The generated rule preserves
the document selector and points to the selected concrete font; it does not
replace selectors with actual font metadata. Match confidence, actual metadata,
preparation details and provenance belong in the collection report, separate
from TySE's path-only mapping. No new confidence threshold is added to matching.

`default` is required; rules and coverage fallbacks retain their input order.
All declared fonts are collected, including entries not used by a particular
document. Fallback entries describe later glyph-coverage alternatives in TySE;
they do not silently recover from failed discovery or obtaining. Fontfind uses
the supplied requirements; Hugo owns producing them from its preparation inputs.

Every required font must be ready before the new mapping is published. A failed
run must leave an existing project mapping and its referenced fonts usable.
Collection must not overwrite HTML/CSS inputs, source fonts or the requirements
file. The publication and repeat-run rules below govern this operation; the
existing no-overwrite `Export` API is not relaxed.

### Requirements-file format (agreed)

Use one YAML document with required `default` and optional ordered `rules` and
`fallbacks` lists. Every source is an explicit object: the default, each fallback
and each rule specifies exactly one of `path` or `find`. Bare path strings are
not accepted as shorthand anywhere in the requirements format.

```yaml
default:
  find:
    name: ["Gentium Plus", serif]
    weight: [regular]
    slant: [upright]

fallbacks:
  - path: assets/NotoSansHebrew-Regular.ttf

rules:
  - family: serif
    weight: 700
    slant: normal
    find:
      name: ["Gentium Plus", serif]
      weight: [bold, semibold]
      slant: [upright]

  - slant: italic
    path: assets/Body-Italic.ttf
```

`path` is a nonempty explicit font path. Relative paths resolve beside the input
requirements file. `find` contains the existing ordered descriptor fields
`name`, `weight` and `slant`. `name` must be a nonempty list; literal-family
objects such as `{family: "serif"}` retain their existing meaning. Numeric weight
values, weight bucket labels, generic names and family matching retain the
existing matching rules. Preference values use lists, including single choices.
Omitted weight/slant criteria are unconstrained.

Outer rule fields `family`, `weight` and `slant` select document styles with
TySE's existing semantics: omitted family/slant and omitted or zero weight match
any value; nonzero integer weights match exactly in 1..1000. Outer slant accepts
`normal`, `italic` or `oblique`. Inner `find.slant` uses fontfind's `upright`,
`italic` or `oblique`. Outer selectors never supply implicit search criteria or
replace a font's actual metadata. Rules and coverage fallbacks keep their order.

Optional per-font `face` and `axes` belong beside `path` or `find`, in the same
source object. `face` is a nonnegative, zero-based index allowed only with an
explicit `path`; it must be supplied for a collection, including index zero.
With `find`, catalog discovery selects the face. `axes` maps axis tags to numeric
coordinates and follows existing preparation validation and coordinate-selection
rules. Omitted axes use font-defined defaults; explicit coordinates do not
override incompatible search preferences. These settings describe the required
font and do not authorize downloads or external backend execution.

Catalog selection, download permission, cache configuration and the FontTools
interpreter are caller/CLI options, outside the requirements file. Unknown
fields, duplicate keys, multiple YAML documents, invalid field types and invalid
source choices are errors. An entry cannot combine `path` and `find`, and a
plain string cannot stand in for its source object.

The requirements and resolved output mapping are separate files. The explicit
source-object rule applies to requirements; generated `fonts.yaml` continues to
use TySE's existing output schema shown above, with path strings for its default
and fallbacks and a `path` field in each rule. Collection replaces source
specifications with project-relative paths and preserves rule selectors and
ordering. Preparation options and matching reports do not enter that mapping.
TySE needs only the resolved mapping and the collected fonts.

### Publication and repeat runs (agreed)

Project font files are immutable. Publish `fonts.yaml` last, as the commit point
for the new collection. A run that fails before that point preserves the prior
mapping and every font it references.

1. **Filenames and deduplication.** Store each concrete font as
   `fonts/fontfind-<full-sha256>.ttf` or `.otf`, deriving the digest from the
   obtained bytes and the extension from their actual format. Identical bytes
   share one file across requirements; different bytes receive different names.
   Family and style names belong in the collection report rather than filenames.

2. **Resolution and reuse.** Each run resolves all requirements against the
   currently configured catalogs and sources. The previous mapping does not pin
   discovery. Reuse an existing project file only after checking that its
   contents match the expected bytes. A corrupt or conflicting destination,
   symlink or non-regular file is an error, never silently overwritten. Existing
   download and preparation caches keep their current semantics. Generate the
   mapping deterministically and do not rewrite it when unchanged; an unchanged
   successful run preserves the output files' modification times.

3. **Ownership.** Identify the generated mapping by the constant comment
   `# Generated by fontfind collect.` Repeat runs may replace a recognized
   generated mapping, but an unrelated existing `fonts.yaml` is an error. Keep
   a small ownership inventory in `fonts/.fontfind-owned.json`, recording font
   files created by collection and their content digests. Reusing an identical
   pre-existing file does not establish ownership. This inventory supports safe
   cleanup; TySE does not need it to render the project.

4. **Publication sequence.** Validate requirements and destination constraints;
   resolve, obtain and prepare every required font; stage complete font files
   and the deterministic mapping; publish new fonts without overwrite; persist
   ownership conservatively; then replace `fonts.yaml` through a same-directory
   rename. The inventory must retain prior ownership as well as newly created
   files, including files still referenced by the previous mapping. Before the
   mapping commit, a failure may leave complete unreferenced fonts but must not
   leave the old mapping referring to partial or removed files. Retain files
   when ownership cannot be established. Mapping replacement follows the
   existing catalog-publication platform guarantees: no delete-then-rename
   fallback and no promise of cross-platform crash durability.

5. **Cleanup and pruning.** Normal runs remove their temporary files and retain
   older fonts. This allows a typesetter that already read the previous mapping
   to finish using it. Explicit `--prune`, only after successful collection, may
   remove obsolete files that are recorded as collector-owned, absent from the
   current mapping and still match their recorded content. Unknown files and
   shared caches are untouched; uncertain ownership means retention. Pruning
   verifies the entire regular file with a fixed-size streaming digest, including
   large static project fonts accepted without a managed cache. It does not
   inherit the managed cache's 64 MiB limit. Cancellation stops verification
   before deletion; unreadable, changed and non-regular files are retained.
   Pruning requires a quiet project: no typesetting process or other saved mapping may
   still depend on the older fonts. Retain enough inventory information to
   retry cleanup safely after an interruption.

6. **Concurrency and late failures.** Permit only one collection/prune operation
   at a time per project; competing invocations receive a clear busy error.
   An interrupted lock requires explicit recovery, never automatic stealing.
   Once the mapping has been published, cancellation or a cleanup/reporting
   failure does not roll it back. The result must distinguish completed
   publication from a subsequent error, so callers know the new project mapping
   is usable even when the operation reports a late failure.

### Collection acceptance and compatibility

Controlled acceptance tests cover multi-font requests, selector and order
preservation, shared outputs for identical bytes, relocation, retained virtual IO,
explicit download/backend capabilities, collection extraction and instancing,
reported confidence/provenance, failure before mapping publication and repeat
runs preserving an existing usable project. The generated mapping must be
consumable by TySE's current loader. Requirements tests cover explicit
source objects, rejection of scalar-path shorthand and mixed/missing sources,
relative input paths, independent selectors/preferences, per-font face/axis
settings, unknown/duplicate fields and single-document YAML validation.

Publication tests cover full content-based filenames and format extensions,
byte-verified reuse, changed source bytes, corrupt/conflicting destinations,
symlinks and non-regular files, deterministic mappings and unchanged modification
times. They distinguish collector-created files from reused unmanaged files,
reject an unrelated existing mapping, and protect requirements, source fonts and
HTML/CSS inputs. Inject failures and cancellation around staging, font
publication, inventory persistence, mapping replacement and cleanup; verify that
the previous project stays usable before commit and that late errors report
completed publication. Cover conservative inventories after interruption,
retention by default, pruning only obsolete owned and unchanged files after a
successful collection, unrelated/shared-cache preservation, concurrent busy
errors and explicit stale-lock recovery. Tests use synthetic catalogs/fonts and
injected IO/HTTP/backends, keeping the ordinary suite offline.

The module remains pure Go. This workflow introduces no cgo or custom native
helper, and it leaves the strict API, strict unsupported-candidate rejection and
host-based unverified directory fallback unchanged. TySE continues to own
shaping, coverage fallback, layout, rendering and subsetting.

### Collection library API and CLI (implemented)

The new `github.com/npillmayer/fontfind/collection` package composes existing
matching, obtaining, preparation and cache operations. It does not import CLI
types or change strict resolution. Its entry points are:

```go
func LoadRequirements(ctx context.Context, filename string,
    host systemfont.IO) (Requirements, error)

func Collect(ctx context.Context, requirements Requirements,
    options Options, host systemfont.IO) (Result, error)
```

`LoadRequirements` reads and validates YAML without opening fonts or performing
discovery. `Requirements` contains `Default Source`, `Fallbacks []Source` and
`Rules []Rule`, plus `Filename` and `BaseDir` for input protection and relative
paths. A `Source` has exactly one `Path string` or `Find *matching.Request`, with
optional `Face *int` and `Axes map[string]float64`. `Rule` contains its independent
`Family`, integer `Weight` and CSS `Slant` selectors plus `Source`. Applications
can construct these values directly; relative sources require a base directory.
Collection validates programmatically constructed requirements too.

Nil IO uses OS reads. Injected IO controls requirements, catalogs and selected
font resources; publication uses the host filesystem. Input locations retain
their filesystem meaning, and a virtual location never implies a local path.
Only explicit `LocalPathFS` capabilities supply OS identities for alias checks.
Requirements parsing uses the pure-Go `gopkg.in/yaml.v3` v3.0.1 dependency, one
document, string mapping keys and exact field names. YAML aliases and merge keys
are rejected rather than expanded. Requirements and generated metadata are
limited to 4 MiB each, with nesting limited to 64 levels.

`Options` contains:

| Field | Contract |
| --- | --- |
| `OutputDir string` | Required project directory; created as needed. |
| `Catalogs systemfont.MatchOptions` | Existing saved-catalog/app-key and generic membership selection, used by `find` requirements. Explicit paths need no catalog. |
| `Prepare bool` | Opt into targeted collection extraction and variable preparation; required for per-source face/axis settings. |
| `FontTools *fontfind.FontToolsBackend` | Explicit interpreter/runner for supported variable instancing; requires `Prepare`. |
| `Cache *fontfind.Cache` | Optional managed caching for local/prepared results; required for Google Fonts, including offline reuse. |
| `Download googlefont.DownloadOptions` | Existing explicit download permission and optional HTTP client; permission defaults to false. |
| `Prune bool` | Apply the agreed cleanup rules after successful collection; caller guarantees a quiet project. |

`Result.Publication` is `NotPublished` (`not-published`), `Published` (`published`)
or `Unchanged` (`unchanged`). `MappingPath` is the absolute project mapping path.
`Entries` report each requirement in default/fallback/rule order, identifying it
as `default`, `fallbacks[0]`, `rules[0]`, and so on. Entries include the
project-relative font path, original source and concrete resource provenance,
optional preparation details and cache location/hit. Only discovered selections
have `Match` confidence, actual metadata and explanation; explicit paths have a
nil match. Unknown actual fields remain nil/JSON null. `Created`, `Reused` and
`Pruned` list unique project-relative font files, independent of how many entries
share them. Partial reports before commit are diagnostic, not usable mappings.

A result remains meaningful alongside an error: published or unchanged means
the complete mapping is usable despite a subsequent cleanup failure. Mapping
publication is never rolled back. `ErrNoMatch` identifies the failing requirement;
`ErrBusy` identifies a competing project writer. Cancellation is checked between
synchronous operations. Late cancellation without requested pruning does not
undo a successful commit.

The per-project lock is the empty `.fontfind-collect.lock` directory in the
canonical project root. Writers acquire it exclusively and remove it on return.
After interruption, an operator confirms there is no active collection and
explicitly removes that empty directory before retrying. There is no automatic
lock stealing. Callers must not concurrently rename or mutate the project.

The CLI uses `--requirements FILE` and `--output DIRECTORY`, both required, plus
the existing catalog/app-key/generics, preparation/backend, cache/download,
timeout and JSON flags, and `--prune`. Face indices, axes and preferences belong
to individual requirements; there are no global descriptor/preference/face/axis
overrides. The default two-minute timeout covers the whole collection. A Google
catalog enables a managed cache automatically (using the default cache unless
configured); explicit cache flags also enable caching. Catalog refresh remains
a separate explicit command. Text reports display actual family, numeric weight
and slant separately for the selected match and prepared result, with unknown
fields explicitly marked as unknown. An explicit path does not acquire a
fabricated match or confidence. Text and JSON reports remain separate from the
TySE YAML mapping; `--json` writes the report to stdout, not into the project.

Successful publication or unchanged output exits 0, an unmatched requirement
without an accompanying operational failure exits 1 with its identity on stderr,
and validation/operational errors exit 2. A cleanup failure joined to a no-match
error retains both causes and exits 2; failure to write the no-match diagnostic
also exits 2. No success report is emitted before completion. A post-commit operation or report
failure identifies the usable mapping and exits 2. Google HTTP and FontTools
execution are injected in controlled tests; neither live services nor installed
fonts/backends are needed. Tests decode generated YAML against TySE's existing
path-only schema with unknown-field rejection and reopen every project font.

#### Project collection review corrections (2026-12-06)

Follow-up review found three gaps: accepted uncached fonts larger than 64 MiB
could never be pruned, a no-match error joined with a lock-cleanup failure was
misclassified as exit 1, and text reports omitted actual font metadata. These
are corrected without changing supported font sizes, matching policy, the
strict API, JSON report fields or the TySE mapping schema.

Pruning now computes SHA-256 over the full file using a 32 KiB buffer, with
cancellation checks between reads and before deletion. The CLI classifies the
complete wrapped/joined error tree, so only a pure no-match outcome becomes
exit 1. Text reports identify actual selected and prepared families, weights
and slants independently, preserving unknown fields and the absence of a match
for explicit paths. The implementation uses only Go's standard library in
addition to the module's existing dependencies.

Permanent controlled regressions reproduce all three original failures. They
collect a 64 MiB + 1 byte static font, retain it after a change past the former
read limit, and prune it after restoring its original content. Additional tests
cover complete reads ending with data plus EOF, read failures and cancellation;
no-match plus failed lock removal, nested/joined operational causes and failed
diagnostic output; substring selections, explicit prepared faces, distinct
selected/prepared metadata and unknown values in text reports.

Validation completed on 2026-12-06: the new permanent regressions first reproduced
the three review findings, then passed with the corrections. The full offline
race suite and full offline `CGO_ENABLED=0` suite both passed with these tests.
Both runs clear `GOOGLE_FONTS_API_KEY` and `FONTFIND_TEST_FONTTOOLS_PYTHON`, skip
only the live `TestResolveGoogleFont`, and use `-count=1 -timeout=90s`. Existing
consumer-schema tests decode independently of the mapping encoder types and
reopen the font paths taken from that YAML. No live Google requests, native
exporters or real FontTools process were needed. No dependencies were added;
the existing strict tests remain unchanged and pass in both full suites.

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
The supplied-entry matching operation, saved-catalog adapters and static-font
obtaining/export are implemented, including `fontfind find`, `obtain` and `export`.
Explicit catalog refresh, managed caching and Google Fonts integration are also
implemented. Targeted collection extraction and TrueType instancing are also
implemented, including opt-in preparation-aware catalog selection. Catalog import
and inspection are implemented as well. Project font collection is implemented;
cache lifecycle operations and additional outline formats remain future
extensions.

## CLI scope

Use [`github.com/urfave/cli/v3`](https://pkg.go.dev/github.com/urfave/cli/v3)
for the CLI. Keep its command/flag types in the CLI layer; the matching library
and TySE-facing API remain independent of command-line parsing. The first CLI
increment uses v3.14.0, pinned in `go.mod`.

The CLI should expose catalog management, finding from descriptor files,
obtaining/caching/exporting concrete fonts, explicit collection extraction
or variable-font instancing, and project font collection. Library operations
supply the implementation; the CLI adds input/output handling and useful
human-readable or JSON reports.

`fontfind find`, `obtain` and `export` share descriptor-file input, preference flags
and text/JSON output as documented below. `fontfind catalog refresh` explicitly
regenerates one installed-font catalog or fetches a Google metadata catalog.
`--catalog google:FILE` enables Google matching explicitly. Obtaining/export can
use a configured managed cache; `--download` allows a selected Google cache miss
to use the network.

`fontfind catalog import` and `catalog inspect` manage saved metadata without
executing exporters. External instancing already follows the caller's explicit
backend policy. The `fontfind collect` command composes the existing
library operations for Hugo project preparation and emits a resolved font mapping.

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
4. **Add obtaining, caching and catalog refresh (implemented).** Loading/exporting
   ordinary static fonts, explicit catalog refresh, managed cache configuration
   and Google Fonts integration are implemented. Catalog import and inspection
   are implemented too; cache lifecycle operations remain a separate extension.
5. **Add targeted collection extraction and variable-font instancing (implemented).**
   Explicit resource inspection/preparation, the optional FontTools backend,
   controlled support checks and preparation caching are implemented. Opt-in
   catalog selection of preparable faces/designs now uses the rules below;
   existing matching continues to admit supported static resources.
6. **Add project font collection for Hugo preparation (implemented).** Use the agreed
   explicit requirements-file format for batch resolution/obtaining, project
   font storage and generation of TySE's path-based mapping, following the agreed
   publication, reuse, ownership and pruning contract. The collection library
   API and thin `collect` CLI are implemented and covered by controlled fonts,
   IO, helpers and publication failures against TySE's current mapping contract;
   no discovery integration in the typesetting application is required.

The first deliverable is implemented: find a static font from a saved catalog using ordered
preferences and return its resource, actual attributes, confidence and explanation
through both Go and the CLI. These implemented operations are now the building
blocks for Hugo-stage project collection. TySE will consume the completed font
directory and path mapping rather than resolve requirements during typesetting.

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
Static-font obtaining/export, explicit refresh, managed caching and Google Fonts
integration and targeted preparation are implemented in the increments below.
Preparation-aware catalog selection and catalog import/inspection are also
implemented below. Cache lifecycle policies remain future work.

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

### Static obtaining and exporting (implemented)

[`fontfind.Obtain`](../obtain.go) accepts a selected `ScalableFont`, reads its
retained filesystem once and owns an independent snapshot of the returned bytes.
It returns `*ObtainedFont` with `Bytes()`, `Size()`, `Source()` and `Export()`:

```go
obtained, err := fontfind.Obtain(ctx, result.Font)
if err != nil {
    return err
}
data := obtained.Bytes() // caller-owned bytes for TySE or another font parser
exportedPath, err := obtained.Export(ctx, "project-fonts/selected.otf")
```

`Bytes()` returns a copy without IO. Changes to the original source or a caller's
byte slice cannot change the retained snapshot or later exports. `Source()`
returns a copy of the original resource and provenance; reading that resource
again may observe different bytes. Its relative `Path()`, optional `LocalPath()`
and Google Fonts download-cache provenance remain unchanged. No OS path is
inferred for an opaque filesystem. The snapshot can be used concurrently.

Obtaining checks the selected bytes, independent of their filename or saved
catalog claims. It accepts standalone static TrueType and OpenType/CFF SFNT
fonts with bounded, non-overlapping, uniquely named tables that the existing
`x/image/sfnt` parser can parse. Collections, variation tables, CFF2 and other
containers are rejected with `ErrUnsupported`; damaged directories and parser
failures wrap `ErrInvalidFont`. This checks container structure and parser
support, not every glyph or downstream renderer behavior. Controlled real-font
fixtures exercise parsing and loading an outline for both TrueType and CFF.

Obtaining does not reinterpret catalog family/weight/slant, promote confidence,
fill unknown attributes, or add strict acceptance. It does not retry another
candidate after a read or validation failure. Read errors preserve their causes
and provider/resource context; no font is returned on failure. Context is checked
before reading and after the synchronous read/validation operations. Existing
`ReadFontData()` and strict lookup keep their contracts.

`ObtainedFont.Export(ctx, destination)` writes the snapshot without rereading
the source and returns the completed file's absolute path. Its parent directory
must already exist. Parent symlinks are resolved while preserving the meaning
of symlink/`..` traversal; the destination file itself is never followed or
overwritten. Existing files, symlinks, source aliases and identical copies all
produce an error preserving `fs.ErrExist`. There is no overwrite option in this
increment. The output's extension is caller-selected; the bytes are unchanged.

Export stages a mode-0600 file in the destination directory, writes all bytes,
syncs and closes it, then publishes it with an atomic no-replace hard link. A
filesystem without hard-link support returns an error. This gives complete-file
visibility, without claiming directory durability after a system crash. A race
with another writer cannot clobber its file. Callers must not concurrently rename
the destination directory. Ordinary failures remove temporary files; cleanup
failures are reported. If publication succeeded but cleanup failed, the returned
path identifies the complete file alongside the error. Cancellation before
publication prevents export; cancellation after publication does not undo it.

The CLI adds two commands with the same catalog, descriptor, preference, generic
assignment and report flags as `find`:

```sh
/tmp/fontfind obtain --catalog fontconfig:/path/fontlist.txt \
  --descriptor request.json --json
/tmp/fontfind export --catalog fontconfig:/path/fontlist.txt \
  --descriptor request.json --output project-fonts/selected.otf --json
```

`obtain` loads and validates the selected bytes in memory and reports their
count; it creates no cache or output file. `export` additionally requires
`--output FILE` and writes the snapshot there. Neither command emits binary
font data to stdout. JSON adds `obtained.byte_count` and, for export,
`obtained.exported_path`. The existing `resource` fields continue to describe
the original source, so a virtual source's `local_path` remains absent even
after an explicit local export. Text output adds corresponding obtaining and
export lines. The CLI uses these library operations directly.

Exit 0 means the requested operation completed, including a `LOW` match. `NONE`
returns exit 1 without reading font bytes or creating an output. Read, validation,
export and report errors return exit 2. A successful match is not printed before
obtaining/export completes. If report output fails after publication, stderr
identifies the completed file; it is not rolled back. `find` remains unchanged.

Permanent controlled tests cover real TrueType/CFF snapshots, both source read
interfaces, source and caller-buffer mutation, original provenance (including
Google cache and virtual filesystems), unsupported/invalid bytes, read failures,
cancellation and concurrent calls. Export tests inject create, short-write,
write, sync, close, publication and cleanup failures, and exercise destination
collisions, competing writers, symlinks, relative paths and source aliases.
CLI tests cover all three saved catalog formats, flags/descriptors, preserved
confidence and unknown attributes, human/JSON output, exit codes, no-match/read
failures, destination protection and report failure after a completed export.

Managed caches, explicit Google downloads and catalog refresh follow below.
Targeted collection extraction and variable-font instancing also follow below.
The obtaining/export increment adds no dependencies or external execution.

Validated on 2026-12-05 after adding obtaining/export:

```sh
go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=60s
CGO_ENABLED=0 go test ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=60s
CGO_ENABLED=0 go build -o /tmp/fontfind-static-cli ./cmd/fontfind
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/fontfind-static-cli.exe ./cmd/fontfind
```

All passed. The full suites omit only the live Google Fonts network test and
include all existing strict regression tests. The pure-Go suite was rerun with
build-cache access after a sandbox cache-read denial. Windows was cross-compiled;
native Windows execution was not performed.

### Explicit catalog refresh (implemented)

Refresh is a separate, explicitly invoked operation in `locate/systemfont`:

```go
saved, err := systemfont.RefreshCatalog(ctx, systemfont.RefreshOptions{
    Provider: fontfind.ProviderFontconfig,
    AppKey:   "myapp",
}, nil)
```

`RefreshOptions` requires a provider: `ProviderFontconfig`, `ProviderMacOS` or
`ProviderWindows`. It accepts either `OutputPath` or `AppKey`, never both. With
neither, the app key is `fontfind`. The app key must be a single directory name.
Default destinations beneath `os.UserConfigDir()` are:

| Provider | Catalog beneath the app key |
| --- | --- |
| Fontconfig | `fontconfig/fontlist.txt` |
| macOS | `macos/fonts.json` |
| Windows | `windows/fonts.json` |

`OutputPath` is an explicit host file path. Relative paths are resolved from the
working directory; parent symlinks are resolved without changing the meaning of
symlink/`..` traversal. The returned `RefreshResult` contains `Provider`, absolute
`Path` and `Entries`. Entries counts parsed candidate records, including
unsupported/unverified entries and Windows family aliases, rather than distinct
files. A valid empty catalog is a successful refresh with zero entries.

The optional `CommandRunner` takes a context, program and separate arguments,
and returns stdout or an error. Nil uses `exec.CommandContext`; it does not
invoke a shell. The commands are:

- Fontconfig: `fc-list` with the existing versioned six-column numeric format;
  Go adds the `fontfind-fontconfig-v1` header.
- macOS: `system_profiler -json SPFontsDataType -detailLevel full`.
- Windows: `powershell.exe -NoProfile -NonInteractive -File <script> -OutputPath
  <staged-output>`, using both embedded PowerShell assets in a private temporary
  directory. JSON is read from the staged file, not stdout. No checkout is needed,
  and the module does not request an execution-policy bypass.

The default macOS/Windows runner requires the matching host platform. Fontconfig
can run wherever `fc-list` is installed. There is no provider inference or
exporter fallback. Missing commands, execution-policy restrictions, nonzero exits
and cancellations are returned as errors. Process errors include bounded stderr
and preserve their original causes. The library uses the caller's context; a
custom runner must honor it and finish all command writes before returning.
Custom runners also allow controlled execution on any host.

Go validates generated bytes through the existing catalog reader before writing
the destination. Refresh retains unsupported/unverified candidates; it does not
filter them out, raise confidence or change strict acceptance. It opens no font
files in Go. The explicitly invoked Windows exporter still performs its existing
WPF inspection. Strict matching and targeted metadata reads remain unchanged.

Exporters never receive the final catalog path. Command, validation and staging
failures leave the previous catalog intact. Parent directories are created with
mode 0700 as needed, and a mode-0600 file is staged in the destination directory,
fully written, synced and closed before publication. Existing regular catalogs
are replaced; final symlinks and other non-regular destinations are rejected.
Publication uses `os.Rename` with its platform guarantees: atomic replacement is
not guaranteed on non-Unix hosts. There is no delete-then-rename fallback or
crash-durability promise. Temporary cleanup errors are reported; newly created
parents may remain. Concurrent refreshes publish independently, with the last
successful rename winning. Callers must not concurrently rename destination
parents or substitute symlinks.

Cancellation observed before publication prevents it; cancellation after a
successful rename does not undo the refresh. Library errors return a zero result.
Refresh does not invalidate cached strict locators or registries: recreate them
to use the new catalog. `MatchCatalogs` rereads saved catalogs on each call.
Lookup, `find`, `obtain`, `export` and `WriteWindowsExporter` never execute refresh
implicitly. The read-only lookup IO interface keeps its existing scope, and no
OS path is inferred for a virtual filesystem.

The CLI uses this library operation directly:

```sh
/tmp/fontfind catalog refresh --provider fontconfig --app-key myapp --json
/tmp/fontfind catalog refresh --provider macos --output saved/fonts.json
/tmp/fontfind catalog refresh --provider windows --app-key myapp --timeout 5m
```

`--provider` is required. `--output FILE` and explicit `--app-key` are exclusive;
without either, the app key is `fontfind`. `--timeout` must be positive and defaults
to two minutes. Text and JSON report the provider, saved path and entry count
(`provider`, `path`, `entries` in JSON). Exit 0 means success, including an empty
catalog; any refresh error returns exit 2. Report failure after publication
identifies the completed catalog and does not roll it back.

Permanent controlled tests exercise all three command formats, embedded Windows
staging and cleanup, saved catalogs consumed by matching/strict lookup, retained
unsupported candidates, empty catalogs, cached readers, paths and symlinks,
concurrent refreshes, command/validation/cancellation failures and injected
create/write/short-write/sync/close/rename/cleanup failures. Tests of the default
process runner use only the Go test binary to check argument separation, bounded
stderr, exit errors, missing executables and cancellation. CLI tests cover flags,
help, defaults, timeouts, JSON/text reports, exit codes, preservation of existing
catalogs and report failures after publication. They also verify that `find`,
`obtain` and `export` do not invoke refresh. No controlled test runs a real font
exporter or relies on installed fonts.

The refresh increment adds no dependencies and leaves the strict API and existing
embedded exporters unchanged. Managed caching and Google access are described
below, followed by targeted font preparation.

Validated on 2026-12-05 after adding explicit refresh:

```sh
go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=60s
CGO_ENABLED=0 go test ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=60s
CGO_ENABLED=0 go build -o /tmp/fontfind-refresh-cli ./cmd/fontfind
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/fontfind-refresh-cli.exe ./cmd/fontfind
```

All passed. The suites omit only the live Google Fonts network test and include
the existing strict regression tests. The pure-Go suite needed build-cache access
after a sandbox denial. Windows was cross-compiled; native Windows/WPF execution
was not performed. Refresh tests use controlled catalog bytes and command runners.

### Catalog import and inspection (implemented)

`locate/systemfont` now exposes two explicit saved-file operations for all four
providers: fontconfig, macOS, Windows and Google Fonts. Provider selection is
required, independent of the current host platform. Neither operation runs an
exporter, enumerates directories, reads font files, downloads fonts or refreshes
metadata. The existing top-level `fontfind inspect` command still inspects a
targeted **font file**; `fontfind catalog inspect` reads a **saved catalog**.

```go
source := systemfont.CatalogSource{
    Provider: fontfind.ProviderMacOS,
    Path:     "saved/fonts.json",
}
report, err := systemfont.InspectCatalog(ctx, source, hostIO)
saved, err := systemfont.ImportCatalog(ctx, systemfont.ImportOptions{
    Source: source,
    AppKey: "myapp",
}, hostIO)
```

Both APIs read exactly the supplied catalog through `systemfont.IO`; nil uses
OS IO. `fs.ReadFileFS` is used when available; otherwise the file is opened,
read through `IO.ReadAll`, and closed, with read and close errors preserved.
There is no host fallback for virtual filesystems. Nil context is accepted;
cancellation is checked between synchronous operations. Invalid input,
filesystem errors, malformed catalogs and incomplete exports rejected by the
existing readers return an error and a zero result. No partial catalog is
reported or published after such a failure.

JSON object members must be unique. Windows, macOS and Google catalog readers
also reject multiple spellings that assign the same known schema field, as
described in the validation correction below. Invalid catalogs fail before
inspection results, matching or publication can succeed.

`CatalogInspection` contains `Provider`, the original IO `Path`, and `Records`.
Each `fontfind.CatalogRecord` contains:

| Field | Meaning |
| --- | --- |
| `Resource` | Original catalog file path or Google URL, never a confirmed local path. |
| `Attributes` | Reader-supplied family, OpenType/CSS numeric weight and slant; zero weight and empty slant mean unknown. |
| `Scope` | Windows registration bitset, where supplied. |
| `TypefaceName` | Saved macOS typeface identity, when supplied; not verified against font bytes. |
| `Problem` | An error explaining unsupported, unverified or unavailable metadata, retaining `errors.Is/As` causes. |

This is the existing reader's normalized view, not a dump of every exporter
field. Windows localized family aliases count as separate records; macOS
includes only enabled, valid typefaces. Records are sorted by resource, family,
typeface name and remaining metadata for deterministic reporting. macOS weight
and slant remain unknown, with an inspection-required diagnostic. Legacy
fontconfig style labels do not become numeric metadata. A nil record problem
means the catalog supplies sufficient ordinary static metadata; it does not
certify freshness, file accessibility, valid bytes, uniqueness or an eventual
strict match. Targeted preparation may resolve some reported problems.

Unsupported/unverified records are successful inspection results, with their
problems attached. They are never filtered to make the catalog appear usable.
The inspection does not claim global catalog completeness beyond the existing
reader checks or introduce an Observation/Evidence framework.

`ImportOptions` accepts `Source` and either `OutputPath` or `AppKey`, never both.
Destination rules are shared with refresh, including the default app key
`fontfind`, single-component app keys, and `google/fonts.json` for Google.
Source reads can be virtual; destination writes use an explicit host path or
the host config directory. `ImportResult` contains `Provider`, absolute published
`Path` and reader-record count `Entries`. Empty valid catalogs succeed with zero
entries. Importing onto the same file is permitted.

Import validates and publishes the same owned snapshot of the **original bytes**,
including unsupported entries, inactive records, unknown exporter fields, BOMs
and formatting. It does not reserialize inspection records, rewrite font paths,
copy fonts, infer OS paths or make a machine-specific catalog portable.
Importing also does not upgrade metadata confidence or change strict acceptance.

Import and refresh share publication code: mode-0700 parents as needed,
mode-0600 same-directory staging, complete write/sync/close before rename,
rejection of final symlinks/non-regular destinations, and preservation of the
previous catalog on read, validation or staging failure. `os.Rename` retains its
platform guarantees, including no atomic replacement guarantee on non-Unix
systems. There is no delete-first fallback. Cleanup errors are reported;
created parents may remain. Concurrent publications have the same last-successful-
rename behavior as refresh. Cancellation observed before rename prevents
publication; late cancellation does not undo a successful rename. Cached strict
locators/registries must be recreated; matching reloads catalogs per call.

```sh
fontfind catalog inspect --provider macos --input saved/fonts.json --json
fontfind catalog import --provider windows --input exported/fonts.json --app-key myapp
fontfind catalog import --provider google --input saved/google.json --output project/google.json --json
```

Both commands require `--provider` and `--input FILE`. Import accepts either
`--output FILE` or explicit `--app-key`; without either it uses `fontfind`.
Inspection requires an explicit source and has no implicit provider precedence.
Both accept `--json` and a positive `--timeout` (default two minutes). Help and
invalid arguments perform no catalog IO. Both exit 0 on success, including empty
catalogs and inspections with record problems, and 2 on operation errors.

Import text/JSON reports provider, saved path and entry count, matching refresh.
Inspection JSON contains `provider`, `path`, `entries` and `records`; each record
has `resource`, `actual`, optional `scope`, optional `typeface_name`, and optional
`problem` with `kind` (`unsupported`, `unverified` or `error`) and `message`.
Unknown attributes are JSON `null` and text `unknown`; empty records are `[]`.
No `local_path` or matching confidence is fabricated. A report-write failure
after import identifies the completed destination and does not undo publication.

Permanent controlled tests cover all four saved formats, both filesystem read
interfaces, no font/network/exporter IO, deterministic records, unknown numeric
metadata, Windows aliases/scopes, macOS active identities, preserved Google URLs,
unchanged raw bytes, default/custom destinations and same-file import. They
exercise malformed/incomplete catalogs, missing sources, read/close errors,
cancellation, caller-owned input mutation after validation, invalid destinations
and destination symlinks. The existing staged-publication failure table now runs
for both import and refresh, including create/write/short-write/sync/close/rename,
cancellation and cleanup failures. Imported catalogs retain strict and matching
rejection of unsupported siblings. CLI tests cover text/JSON reports, empty
catalogs, help, argument validation, config defaults, virtual-source isolation,
exit codes and report failures after publication.

The module remains pure Go with no new dependencies. Matching, preparation,
`ScalableFont.Path()` and the strict API retain their existing behavior. Directory
enumeration remains host-based and is not used by these operations.

Validated on 2026-12-06 after adding import and inspection:

```sh
GOOGLE_FONTS_API_KEY= FONTFIND_TEST_FONTTOOLS_PYTHON= go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
GOOGLE_FONTS_API_KEY= FONTFIND_TEST_FONTTOOLS_PYTHON= CGO_ENABLED=0 go test ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
```

Both passed, including the permanent catalog regressions and existing strict
compatibility tests. The live Google test is omitted and external FontTools
integration is opted out. Controlled tests use saved synthetic catalogs, virtual
filesystems, temporary destinations and injected failures; no installed fonts,
native exporters or network services are required.

#### Conflicting catalog JSON fields (corrected)

Review found that ordinary `encoding/json` decoding could discard contradictory
metadata before validation. For example, a Windows record containing
`"Variable": true, "Variable": false`, or an envelope containing
`"Complete": false, "Complete": true`, could pass inspection and import, then
produce an exact strict match. The existing readers supplied the last value;
preserving the raw imported bytes alone did not preserve rejection of those
conflicting facts.

The three saved JSON readers now use a shared internal, standard-library-only
decoder check. It retains JSON syntax, type and nesting-depth validation, then
checks object-member assignments before any decoded catalog is used:

- Repeated member names in any object are rejected, including nested metadata
  and map entries. JSON escapes are decoded before comparing names.
- Known schema fields use the same case-insensitive Unicode matching as Go's
  JSON decoder. `Variable`/`variable`, `Status`/`ſtatus`, and escaped spellings
  cannot assign the same field twice.
- Even identical repeated assignments are rejected. There is no first-value,
  last-value or value-merging policy for duplicate object members.
- Distinct map keys and unknown extension fields remain case-sensitive, as in
  their existing decoding. Separate records in arrays retain each reader's
  existing duplicate-record and alias handling; they are not duplicate members.

Conflicting fields return `ErrInvalidCatalog`, with provider/source context at
the existing API boundaries. Import and refresh fail before destination staging
and leave the previous catalog intact. Inspection returns no partial report;
ordinary matching, preparation-aware matching and direct strict lookup also
reject the catalog, without opening fonts or trying another source. CLI import
and inspection exit 2 with diagnostics and no success output, for both text and
JSON modes. The Windows UTF-8 BOM remains supported. Valid imports still preserve
the exact original bytes, including extension metadata and array records.

Permanent controlled tests exercise both overwrite orders, envelope flags and
arrays, variable/support/face-count metadata, nested family aliases and Google
file URLs, null assignments, case variants, escaped names and Unicode folds.
They cover both catalog IO interfaces, import preservation, injected refresh
responses and staging cleanup, inspection, both matching adapters, direct strict
lookup and CLI reports. Positive tests retain valid duplicate records, distinct
case-sensitive extension keys, unknown large numeric values, BOMs and exact
strict matches. Decoder tests also cover syntax/type errors, trailing input,
depth limits and fuzz seeds.

The correction adds no dependencies or cgo. Public strict APIs, numeric matching
rules, unsupported-candidate rejection, font resource paths and directory fallback
are unchanged; contradictory JSON is now classified as an invalid catalog.

Validated on 2026-12-06 after the correction:

```sh
GOOGLE_FONTS_API_KEY= FONTFIND_TEST_FONTTOOLS_PYTHON= go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
GOOGLE_FONTS_API_KEY= FONTFIND_TEST_FONTTOOLS_PYTHON= CGO_ENABLED=0 go test ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
```

Both full offline suites passed, including the new decoder, publication, strict
lookup and CLI regressions. The live Google test is omitted and external
FontTools integration remains opted out. Exporter and HTTP responses in the new
tests are injected; no native exporter or live service is used.

### Managed caching and Google Fonts (implemented)

This increment adds explicit managed storage and Google catalog matching to the
same workflow. It does not change `fontfind.Obtain`, ordinary `Export`, the legacy
Google locator/cache, strict lookup, installed-catalog precedence or directory IO.
There are no new dependencies, cgo, native helpers or automatic installations.

```go
cache, err := fontfind.NewCache(fontfind.CacheOptions{Directory: "project-fonts/cache"})
// For a local/embedded/virtual selected resource:
cached, err := cache.Obtain(ctx, selected.Font)
// Or cache an existing validated snapshot without rereading its source:
cached, err = cache.Store(ctx, snapshot)
// For a remote Google catalog selection, network permission is explicit:
cached, err = googlefont.Obtain(ctx, selected.Font, cache, googlefont.DownloadOptions{
    AllowDownload: true,
})
```

`CacheOptions` accepts `Directory` (an explicit host path) or `AppKey`, exclusively.
Without either it uses `os.UserCacheDir()/fontfind/fonts/managed-v1`; an app key
replaces `fontfind`. Relative paths are anchored at construction, without removing
symlink/`..` traversal. Construction performs no filesystem writes. A project
directory uses exactly the configured root. The managed layout is separate from
the legacy Google cache; old family/style-named files are not implicitly trusted
or migrated.

`CacheResult` contains `Font` (an immutable `*ObtainedFont`), absolute `Path` and
`Hit`. Hit means the same content object existed, including a concurrent winner
or bytes already cached for another origin; it does not necessarily mean no HTTP
request occurred. `Font.Source()` describes the cache file: provider, original
origin and match metadata are retained, with storage `managed-cache` or, for
Google, `download-cache`. Its `Path()` is relative to the retained cache filesystem
and `LocalPath()` identifies the explicit materialization. The original source
and snapshot remain unchanged. No OS path is inferred from a virtual input.

Objects use SHA-256 of the validated bytes and a `.sfnt` suffix. Identical bytes
deduplicate across providers/versions while each returned resource retains its
own provenance. Google references map the selected URL/version identity to an
object digest; they do not contain API keys. Both are published through synced,
closed, mode-0600 temporary files and atomic no-replace hard links. Parent
directories are created with 0700. The destination filesystem must support hard
links. The cache is caller-owned storage; do not concurrently rename its parents
or substitute symlinks. No crash-durability guarantee is made.

Reuse verifies object bytes against their content digest and revalidates Google
font support. Final object/reference symlinks, conflicting data, malformed
references and dangling references fail with `ErrInvalidCache`; they do not cause
silent repair or a download retry. Read/write/close/cleanup errors retain their
causes. Failed publication can leave a complete unreferenced object; partial
objects/references are never published. Concurrent misses may download more than
once, with identical completed results reusing the winner. Cancellation before
publication prevents it; later failure/cancellation does not undo an object
already stored. There is no expiry, eviction, forced refresh or garbage collection
in this increment. A same-URL/same-version reference remains authoritative until
the caller removes it; changed URLs or catalog versions select a new reference.
Managed objects/downloads are limited to 64 MiB per font.

`googlefont.FetchCatalog(ctx, apiKey, client)` explicitly retrieves and validates
the Developer API JSON, without font downloads. `systemfont.RefreshCatalog` now
accepts `ProviderGoogleFonts`, `GoogleAPIKey` and optional `HTTPClient`; it publishes
that JSON through the existing refresh flow. Its default destination is
`os.UserConfigDir()/appkey/google/fonts.json`. The CLI reads `GOOGLE_FONTS_API_KEY`
only for explicit Google refresh; the library requires the key as an argument.
Saved catalog matching and cached/downloaded font obtaining need no API key.
Catalog responses are limited to 32 MiB. HTTP operations use the context; nil
clients have a two-minute timeout, and injected clients support controlled tests.
HTTP status, transport, body read, close and cancellation failures are errors,
not empty catalogs or `NONE`. Standard HTTP URL errors omit the API-key URL.

The [Google Developer API](https://developers.google.com/fonts/docs/developer_api)
returns static TTF variants by default, including instances of variable families.
Refresh requests neither VF nor WOFF2 capability. `regular` and `italic` mean
weight 400; numeric variant names and their `italic` suffix supply numeric weight
and slant. Categories `serif`, `sans-serif` and `monospace` map to those generic
buckets. Other/missing categories leave classification unknown; configured
`Generics` assignments can override it, including an explicit empty membership.
The saved catalog supplies metadata without inspecting remote font files.

`googlefont.ValidateCatalog` validates saved metadata and counts variants;
`CatalogEntries` produces family-scoped entries for `matching.Match`.
`systemfont.MatchCatalogs` accepts explicit Google `CatalogSource` values alongside
installed catalogs, preserving configured source order and all existing ranking
rules. Google is never an implicit fallback for the installed app-key search.
Missing/malformed catalogs and unsupported in-scope variants (axes, web/collection
containers, unknown variant names) remain errors even alongside a supported
alternative. Unknown generic scope is handled conservatively when it includes
an unsupported Google candidate. Downloaded static support is checked again by
the existing `fontfind.Obtain` validator; failure never retries another candidate.

A remote selection reports provider `google-fonts`, source `remote`, its catalog
URL as origin, a stable filesystem-relative URL/version identity and no local
path. Reading that resource directly returns `googlefont.ErrDownloadRequired`;
it never initiates HTTP. `googlefont.Obtain` consults the managed reference first.
A miss with `AllowDownload=false` returns the same sentinel. An allowed miss
downloads only the selected variant, validates it and publishes its object and
reference. Google font URLs are restricted to `fonts.gstatic.com/s/`, with legacy
HTTP URLs upgraded to HTTPS. Redirects stay on the corresponding HTTPS Google
endpoint. No arbitrary-URL fetcher or CSS/webfont fallback is introduced.

The CLI flow is:

```sh
# Requires GOOGLE_FONTS_API_KEY; refreshes metadata only.
fontfind catalog refresh --provider google --output catalogs/google.json --json
fontfind find --catalog google:catalogs/google.json --family Roboto --weight 400 --json
fontfind obtain --catalog google:catalogs/google.json --family Roboto --weight 400 \
  --cache-dir project-fonts/cache --download --json
# Later, the saved catalog and cache suffice without network permission or key.
fontfind export --catalog google:catalogs/google.json --family Roboto --weight 400 \
  --cache-dir project-fonts/cache --output project-fonts/Roboto.ttf
```

Repeat `--catalog` to combine Google and installed sources in priority order.
`find` has no download/cache flags and performs neither HTTP nor cache writes.
For `obtain`/`export`, `--cache` opts local resources into managed storage;
`--cache-dir` and `--cache-app-key` imply it and are mutually exclusive. Cache app
key defaults to `fontfind` independently of the catalog `--app-key`. Google
obtaining always uses the managed cache. Only `--download` allows an HTTP cache
miss. `--timeout` defaults to two minutes for obtaining/export and must be positive.
Existing local obtaining without cache flags still only returns an in-memory
snapshot; `export` keeps its no-overwrite contract.

JSON adds `obtained.cached_path` and `obtained.cache_hit`; text gives the same
information. A downloaded/reused Google `resource` now identifies the cached
bytes, including `local_path` and download provenance. For local or virtual input,
the original resource report remains separate from the cached copy. Confidence
and actual attributes do not change during obtaining. Exit codes remain 0 for
success, 1 for `NONE`, 2 for operational errors. Report errors after caching or
export identify the completed file. Cache state is not rolled back if a later
export or report fails.

Permanent controlled tests cover local/virtual provenance, immutable snapshots,
content reuse, source/version changes, corruption and dangling references,
symlinks, concurrent writers/downloads, cancellation, publication/cleanup
failures, metadata/variant/generic decoding, unsupported siblings, mixed-source
ranking, missing keys, HTTP statuses/read/close failures, bounded responses,
redirect policy and key-safe error reports. CLI tests exercise refresh, offline
find, explicit download, offline cache reuse/export, local cache configuration,
flags, no-match/error separation and report failure after caching. HTTP responses
are injected; these tests require no Google account, live network or host fonts.

Validated on 2026-12-05 after adding managed caching and Google integration:

```sh
GOOGLE_FONTS_API_KEY= go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
GOOGLE_FONTS_API_KEY= CGO_ENABLED=0 go test ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
CGO_ENABLED=0 go build -o /tmp/fontfind-google-cli ./cmd/fontfind
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/fontfind-google-cli.exe ./cmd/fontfind
```

All passed, including existing strict and legacy Google regression tests. The
full suites skip only the pre-existing live Google test and clear ambient API
credentials; controlled HTTP tests inject their own clients and keys. An earlier
invalid-provider test used `google`, which is now supported; it has been changed
to the still-unsupported `directory` provider. Windows was cross-compiled; native
Windows execution was not performed. No module dependencies changed.

### Targeted extraction and instancing (implemented)

Preparation starts with an explicitly chosen `ScalableFont`, preserving its
retained filesystem. The library adds:

```go
info, err := fontfind.InspectFont(ctx, source)
face := 2 // chosen from info.Faces; zero also needs an explicit pointer for TTC/OTC
prepared, err := fontfind.Prepare(ctx, source, fontfind.PrepareOptions{
    FaceIndex: &face,
    Axes: map[string]float64{"wght": 700, "wdth": 125},
    FontTools: &fontfind.FontToolsBackend{Python: "/path/to/python"},
    Cache: cache, // optional existing fontfind.Cache
})
data := prepared.Font.Bytes()
path, err := prepared.Font.Export(ctx, "project-fonts/concrete.ttf")
```

`InspectFont` reads one resource and reports whether it is a collection, then
`FaceInfo` for each face: zero-based index, font-table `Actual` attributes, outline
kind and `Axis` records (`Tag`, `Min`, `Default`, `Max`). It performs no process
execution, directory scan, download or cache write. It validates container/table
bounds and axis metadata, without certifying full outline or renderer support.
Missing attributes stay unknown; unsupported outline kinds can be reported.
Inspection does not rewrite catalog evidence. Preparation rereads and validates
its own snapshot, so a preceding inspection does not pin a changing file.

`PrepareOptions.FaceIndex` must be explicit for a collection, even a one-face
collection or index zero. A standalone font accepts nil or zero. Invalid indexes
fail; there is no face-zero fallback. TTC/OTC versions 1 and 2, shared tables and
static TrueType/CFF faces are supported. Go copies the selected face's tables,
relocates offsets, aligns tables, rebuilds directory checksums and recalculates
`head.checkSumAdjustment`. Invalidated collection/per-face signatures are omitted.
It preserves selected layout/outline/metric data; it does not subset or renumber
glyphs. Duplicate/overlapping directories, duplicate table tags, overlaps within
a face, tables intersecting collection headers/directories and out-of-bounds
data fail. Input/output are limited to 64 MiB, collections to 4096 faces and SFNT
directories to 4095 tables. Tables shared across different faces remain valid.

Axes are read from `fvar` in Go. Requested user-space coordinates must be finite
and within the declared range; unknown axes are errors. Omitted axes are pinned
to their font-defined defaults, including hidden/custom axes. Four-character
ASCII letter/digit/underscore tags are supported. Coordinates are sorted by tag
and retained as the complete `[]AxisCoordinate` tuple, including defaults; map
order and negative zero do not create different cache identities. No clamping,
automatic optical size, named-instance inference,
partial instancing or fallback coordinates are introduced by direct `Prepare`.
The opt-in catalog matcher below resolves descriptor weight/slant into coordinates
before execution. A static face rejects
axis settings. Metadata derived from the static output can differ from the chosen
coordinates and remains a separate `Actual` value. No name-table/style-name
rewrite beyond FontTools' defaults is requested (`--update-name-table` is not used).

Variable preparation supports ordinary TrueType `glyf`/`gvar` faces, including
those inside collections. CFF2, VARC and variable color/bitmap formats are rejected
before backend execution. This increment does not claim CFF2-to-CFF conversion or
support for every variation extension accepted by future FontTools versions.
Malformed/unsupported input and unavailable backend capabilities return errors.

`FontToolsBackend` requires an explicit interpreter path/name with FontTools
release 4.51.0 or later. Nil/empty configuration cannot start an external process.
Static extraction never uses it. Go runs `python -m fontTools.ttx --version`, then
`python -m fontTools.varLib.instancer` on a private standalone input file, passing
every resolved axis as a separate scalar argument and using an explicit output
path plus `--no-recalc-timestamp`. Pinning all axes produces a full static instance
without relying on newer `--static` CLI support. The existing FontTools command
updates variation-dependent outlines, metrics and layout data. No shell, native
helper, cgo, production Python wrapper or automatic installation is involved.
The optional `PreparationRunner` is an explicit execution capability for controlled
tests/hosts; it must honor cancellation and finish all writes before returning.

The input is read once through `ReadFontData` and copied. Hashing and processing
use those same bytes, even if a source filesystem returns a borrowed buffer.
Neither `Origin` nor `LocalPath` is reopened. Processes receive only private staged
paths, never the source or final destination. Staging uses a private directory,
bounded output reads and cleanup on both success and failure. The default runner
preserves process/context causes and bounds captured stderr/stdout. Context is
checked between synchronous stages and controls the subprocess. No failed or
partial backend output is cached/exported.

Output must pass the existing standalone static SFNT checks and `x/image/sfnt`
parser, with no remaining variation tables/CFF2/VARC and unchanged glyph count
and units per em. These checks do not independently reproduce the instancer's
mathematics; the selected backend is trusted to implement its transformation.
Controlled real-backend tests verify usable changed outlines, advances and GPOS
kerning against synthetic expected instances.

`PreparedFont.Font` is an immutable `*ObtainedFont` with the existing byte/export
methods. `PreparedFont.Source` retains the original resource and metadata.
`Font.Source()` describes concrete prepared memory (storage `prepared`) or its
explicit managed file (`managed-cache`), retaining the original provider/origin
but clearing strict `MatchInfo`. A prepared Google-origin resource is derived
managed storage, not a byte-for-byte download-cache entry. `Actual`, `FaceIndex`,
resolved `Axes` and `Backend` describe the output operation; no matching confidence
is assigned or promoted. Virtual inputs gain no inferred OS path. Only explicit
cache/export materialization provides a local file.

Optional preparation caching reuses the existing immutable object/reference
store. Reference keys contain the source-byte digest, face, full coordinate tuple,
preparation-policy version and backend/version. Changed input, face, coordinates
or backend version cannot reuse a stale transformation. Cache hits verify output
integrity and static support. FontTools version identification still runs on a
variable preparation hit, but instancing does not. `CacheHit` specifically means
reuse of a preparation reference; identical newly generated output can deduplicate
without being a preparation hit. Existing cache publication, collision, cleanup
and corruption behavior applies. A later reference/export/report failure can
leave a complete reusable object; it never exposes a partially written font.

The CLI adds explicit targeted operations:

```sh
fontfind inspect --input selected.ttc --json
fontfind prepare --input selected.ttc --face 1 --output concrete.otf --json
fontfind prepare --input variable.ttf --axis wght=700 --axis wdth=125 \
  --fonttools-python /path/to/python --cache-dir project-fonts/cache \
  --output project-fonts/concrete.ttf --json
```

Both commands require `--input FILE`, accept a positive `--timeout` (default two
minutes), and support human/JSON reports. `prepare` accepts repeatable, unique
`--axis TAG=VALUE` flags, `--face`, `--fonttools-python`, optional `--cache`/
`--cache-dir`/`--cache-app-key` and `--output FILE`. Without output/cache flags it
returns an in-memory result report. Export keeps its existing no-overwrite
contract. Inspection JSON reports source and faces; preparation JSON reports
original `source`, concrete `resource`, actual attributes, face, full axes,
backend and `obtained` byte count/cache/export locations. Unknown attributes use
null. Neither command fabricates a confidence level or emits binary font data on
stdout. Success exits 0; usage, source, backend and publication errors exit 2.
Report failures identify any completed output or cache file.

Without `--prepare`, `find`, ordinary `obtain`/`export`, Google obtaining and all strict APIs retain
their existing static-support contracts and never invoke preparation implicitly.
In particular, unsupported requested-family candidates still block catalog/strict
selection. Preparation-aware catalog matching is implemented below. Remote
variable download selection, named-instance choice and additional outline
backends remain future work.

Permanent offline tests use original synthetic fonts with changing outlines,
advances and kerning, a shared-table collection with distinct faces, a variable
collection face and the repository's existing CFF fixture. They cover face
selection, TTC versions/signatures/checksums, static usability, complete default
tuples, invalid coordinates/containers, unsupported formats, original versus
prepared provenance, borrowed-buffer mutation, cache identity/corruption,
concurrent preparation, process errors/cancellation/stderr limits, staging cleanup,
CLI JSON/text/flags, destination protection and report errors after publication.
Ordinary tests never auto-detect or execute Python. The generator is explicit and
uses no installed fonts/network. The opt-in `TestFontToolsIntegration` uses
`FONTFIND_TEST_FONTTOOLS_PYTHON` and synthetic inputs only.

Validated on 2026-12-05:

```sh
GOOGLE_FONTS_API_KEY= FONTFIND_TEST_FONTTOOLS_PYTHON= go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
GOOGLE_FONTS_API_KEY= FONTFIND_TEST_FONTTOOLS_PYTHON= CGO_ENABLED=0 go test ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
FONTFIND_TEST_FONTTOOLS_PYTHON=/path/to/python GOOGLE_FONTS_API_KEY= go test -race . -run '^TestFontToolsIntegration$' -count=1 -timeout=90s
CGO_ENABLED=0 go build -o /tmp/fontfind-prepare-cli ./cmd/fontfind
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/fontfind-prepare-cli.exe ./cmd/fontfind
```

All passed. The opt-in integration was run with the already installed FontTools
4.51.0 interpreter, without installing anything. Full offline suites skip the
pre-existing live Google test and leave external-backend testing opted out; they
include all strict and legacy regressions. Windows was cross-compiled, not run
natively. No Go module dependencies changed.

### Preparation-aware catalog matching (implemented)

This is an explicit extension of the broader workflow. `MatchCatalogs` and every
strict resolver retain their previous static-only contracts. Applications opt in
with `systemfont.MatchCatalogsForPreparation`; the CLI uses `--prepare` on
`find`, `obtain` or `export`. No default command starts instancing implicitly.

```go
result, err := systemfont.MatchCatalogsForPreparation(ctx, request,
    systemfont.MatchOptions{AppKey: "fontfind"},
    systemfont.PreparationOptions{Axes: map[string]float64{"wdth": 100}}, host)
// Check err and result.Confidence before obtaining.
if result.Preparation != nil {
    concrete, err := result.Preparation.Prepare(ctx, result.Font,
        &fontfind.FontToolsBackend{Python: "/path/to/python"}, cache)
    // concrete.Font is an ObtainedFont, ready for Bytes or Export.
    _ = concrete
    _ = err
}
// A nil plan uses ordinary Obtain, or googlefont.Obtain for a remote selection.
```

`matching.Entry` and `matching.Result` now have an optional
`*fontfind.PreparationPlan`: a face index, sorted complete axis tuple and SHA-256
source digest. `Result.Font` remains the original retained resource; `Actual`
describes the planned concrete match. The plan is data, not permission to execute
a helper. Its `Prepare` method accepts explicit backend/cache policy and checks
the digest against the owned input snapshot before helper execution or cache
publication. Changed content returns `ErrUnverified` and requires matching again.
Ordinary static results have no plan and keep their existing resource lifetime.
This is one execution guard, not an observation/evidence framework.

Admission and targeted reads:

- Family preferences are required. Named exact/substring associations or known
  generic memberships scope reads before inspection. Unknown generic membership
  cannot cause an all-font scan. Unresolved uncertain candidates follow the
  existing rule: a fully known match may outrank them; otherwise return an error.
- Fontconfig and Windows keep catalog-only admission for declared standalone
  static resources. Collection/variable candidates are inspected through retained
  IO, once per provider/path per call. macOS inspects its associated family files.
  No directories are enumerated, exporters run, downloads started or helpers
  probed during matching. Virtual filesystem paths remain virtual.
- Fontconfig's low 16 index bits identify the face. Base, named-instance and
  variable-design rows for that face are combined as catalog family associations;
  coordinates come from the inspected design and this request. A named-instance
  row never implicitly pins its named coordinates or supplies its nominal weight
  as the weight of the variable design. The adapter also accepts fontconfig's
  internal variable-design high-bit marker; normal exported variable patterns
  clear that marker and carry `variable=true`. Strict lookup still rejects these
  variable/named-instance rows.
- Windows uses exported face indexes/counts and localized aliases. Missing
  evidence, unsupported formats, unreadable records and general unsupported
  standalone statuses are not waived. Known collection/variation statuses may be
  resolved by inspection; inspected support and metadata still decide admission.
- macOS has no face index. For a collection, every enabled, valid typeface record
  must supply `_name`, matching exactly one inspected PostScript name (name ID 6).
  The catalog family is then checked against the face's available
  legacy/typographic family names. Only those individually identified faces may
  participate: disabled, invalid and unlisted siblings cannot become candidates
  merely because they share a family. Different families sharing a collection
  retain separate generic classifications. No face-zero assumption is made.
- Indexed family disagreements, stale Windows face counts, conflicting known
  static metadata and missing macOS family associations fail. Variable design
  coordinates use fresh file metadata rather than catalog named-instance weights.
  Unknown metadata stays unknown. Malformed files and unsupported in-scope faces
  block selection even beside a valid alternative; they are not returned as LOW.
- Inspection and execution share support checks: static TrueType/CFF extraction
  and ordinary TrueType variation are supported. CFF2, VARC and variable
  color/bitmap formats remain unsupported. Google remains a source of ordinary
  static variants; remote variable-font downloads are not added by this increment.

Coordinate and ranking rules:

- `matching.InstanceCoordinates` resolves inspected designs without IO. Explicit
  axes are hard constraints. An absent axis or out-of-range value makes that
  candidate ineligible; malformed/non-finite requests are errors. No numeric
  request is clamped, and all descriptor criteria still apply alongside axes.
- A `wght` axis uses the first attainable numeric weight exactly, or the supported
  value closest to the first attainable bucket's center. Thus a 610..625 design
  can satisfy semibold at 610; it cannot satisfy numeric 600. Bucket boundaries,
  aliases and confidence meanings remain those of the existing matcher.
- `ital` may select 0 or 1 for a requested nonitalic/italic choice. Fractional
  explicit ital coordinates have unknown categorical slant. `slnt` can select
  zero for upright; otherwise its default or an explicit angle is used. No
  arbitrary oblique angle is invented. A slnt design whose default is upright
  needs an explicit nonzero angle to offer oblique. Existing italic designs
  retain that classification when no ital axis changes it.
- Other omitted axes, including width, optical size and custom axes, retain their
  fvar defaults. The output plan pins every axis. There is no automatic stretch,
  optical-size selection, partial instancing or named-instance choice.
- Knownness, family preference/match tier, slant preference, weight preference,
  bucket-center distance and configured source order keep priority. Equivalent
  choices then prefer ordinary static resources, extraction, and instancing in
  that order, followed by normalized family/path/origin and numeric face index.
  Indistinguishable entries still return `ErrAmbiguous`; input order never decides.
  `matching.Match` copies the selected plan and axes and performs no IO.
- Confidence refers to the planned attributes, independently of helper availability
  and future preparation success. `PreparedFont.Actual` comes separately from the
  static output tables; neither preparation nor cache reuse promotes confidence.

Examples:

| Request/candidates | Selection |
| --- | --- |
| Example bold; static 400 and variable wght 100..900 | Variable plan at 700, HIGH |
| Example semibold; variable wght 610..625 | Variable plan at 610, HIGH |
| Example numeric 600; only variable wght 610..625 | NONE |
| Equal descriptors/source; static 700 and variable supporting 700 | Static resource |
| Equal descriptors; earlier catalog variable and later static | Earlier catalog variable |
| Collection lists First 400 and Second 700; request First 700 | NONE |
| Numeric 400 plus explicit wght=700 | NONE, unless a later listed weight accepts 700 |

CLI examples:

```sh
fontfind find --prepare --catalog fontconfig:fontlist.txt \
  --family Example --weight bold --json
fontfind export --prepare --catalog windows:fonts.json \
  --family Example --weight 700 --axis wdth=100 \
  --fonttools-python /path/to/python --cache-dir project-fonts/cache \
  --output project-fonts/concrete.ttf --json
```

`--axis` and `--fonttools-python` require `--prepare`. Explicit axes use repeatable
flags (also alongside the existing descriptor file); its JSON schema is unchanged.
`find` reports the plan without accepting/executing a backend. `obtain`/`export`
execute only the selected plan; variable plans require `--fonttools-python`.
Static extraction needs no backend. Existing cache and no-overwrite export rules
apply. No alternate candidate is selected silently after an execution failure.
JSON adds `preparation` to the match report. After execution, original `resource`
and planned `actual` remain; `obtained.resource`, `obtained.actual` and
`obtained.backend` describe concrete prepared bytes. Cache paths/hits and export
paths retain their previous fields. Exit 1 still means NONE; operational errors
exit 2 without a success report.

Controlled tests use the existing synthetic collection/variable/CFF fixtures,
in-memory fontconfig/macOS/Windows catalogs, virtual ReadFile/Open-only filesystems,
temporary caches and injected runners. They cover face/alias association, named
fontconfig rows, family-scoped reads, per-family generic memberships, strict and
ordinary rejection, coordinate/bucket/slant choices, static laziness, ranking,
unsupported siblings, missing/malformed resources, cancellation, stale source
digests/counts, cache reuse, source/prepared provenance and CLI JSON/text/flags.
`TestPreparationMatchingFontToolsIntegration` optionally exercises the real
catalog-to-CLI-export path on synthetic input, with the same explicit interpreter
environment variable as the earlier backend integration test.

Validated on 2026-12-06; all passed:

```sh
GOOGLE_FONTS_API_KEY= FONTFIND_TEST_FONTTOOLS_PYTHON= go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
GOOGLE_FONTS_API_KEY= FONTFIND_TEST_FONTTOOLS_PYTHON= CGO_ENABLED=0 go test ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
FONTFIND_TEST_FONTTOOLS_PYTHON=/path/to/python GOOGLE_FONTS_API_KEY= go test -race . ./cmd/fontfind -run '^(TestFontToolsIntegration|TestPreparationMatchingFontToolsIntegration)$' -count=1 -timeout=90s
CGO_ENABLED=0 go build -o /tmp/fontfind-preparation-matching ./cmd/fontfind
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -o /tmp/fontfind-preparation-matching.exe ./cmd/fontfind
```

The full suites skip the pre-existing live Google test and opt out of external
backends. The explicit integration used the already installed FontTools 4.51.0
interpreter with synthetic fonts. Windows was cross-compiled, not executed
natively. No Go dependencies or cgo requirements were added.

#### macOS collection admission corrections (2026-12-06)

Review exposed two gaps in family-only collection expansion: a disabled bold
sibling could satisfy a weight request, and an enabled sibling with malformed
outlines could lose its family metadata and be silently skipped beside a healthy
match. Both are now covered by permanent controlled regressions.

The saved `_name` is retained for preparation matching. Every enabled record in
the requested family must resolve before ranking proceeds. Missing/stale names,
unreadable identity metadata and family conflicts return `ErrUnverified`; a name
shared by multiple file faces returns `ErrAmbiguous`. Repeated identical catalog
records still collapse, and catalog order cannot decide which face is enabled.
A collection without usable typeface identities is rejected rather than expanded
by family. Older standalone catalogs without `_name` retain their family
association, since a single-face resource cannot hide an inactive sibling. When
a standalone record supplies `_name`, it is checked too.

`FaceInfo.PostScriptName` is read directly from the bounded SFNT `name` table in
pure Go, independently of renderer/outline parsing. Macintosh Roman and
Unicode/Windows UTF-16BE identity records must agree on one valid ASCII PostScript
identifier. Missing, malformed, conflicting or unsupported identity records leave
it unknown. This allows an enabled face with a truncated `maxp` table, for example,
to retain its identity and report the original `ErrInvalidFont`. Known unsupported
enabled faces still return `ErrUnsupported`; neither failure can be hidden by a
healthy alternative. Container structure checks continue to apply to the file.

The change is confined to targeted inspection and preparation admission. Ordinary
`MatchCatalogs`, strict resolvers, weight/slant authority, ranking, retained IO and
path provenance keep their previous contracts. No dependency, cgo requirement,
automatic helper execution or live-catalog test was added.

Permanent tests cover enabled/disabled/invalid/unlisted same-family siblings,
duplicate and reordered records, missing/stale/ambiguous identities, malformed
enabled faces alongside a valid match, identifiable malformed inactive faces,
family conflicts, standalone compatibility, ReadFile/Open-only virtual filesystems,
strict rejection, extraction usability, name-table encodings/bounds/conflicts and
CLI NONE/error reporting with no export or helper invocation. A fuzz target also
checks the bounded PostScript identity reader.

Validation after these corrections on 2026-12-06 — both full suites passed:

```sh
GOOGLE_FONTS_API_KEY= FONTFIND_TEST_FONTTOOLS_PYTHON= go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
GOOGLE_FONTS_API_KEY= FONTFIND_TEST_FONTTOOLS_PYTHON= CGO_ENABLED=0 go test ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=90s
```

These runs include the permanent library/CLI regressions, strict/legacy checks
and fuzz seed cases. The pre-existing live Google test is skipped, and external
FontTools execution remains opted out. No installed fonts or live catalogs are
used by the new tests.

## References

- [fontfind mission and existing APIs](../README.md)
- [Existing handoff contracts and validation](HANDOFFS.md)
- [Saved catalogs and exporters](../locate/systemfont/README.md)
- [TySE font-loading design](../../tyse/doc/DESIGN.md)
- [urfave/cli/v3 package documentation](https://pkg.go.dev/github.com/urfave/cli/v3)
- [FontTools instancer documentation](https://fonttools.readthedocs.io/en/latest/varLib/instancer.html)
- [OpenType SFNT and collection structure](https://learn.microsoft.com/en-us/typography/opentype/spec/otff)
- [OpenType name table and PostScript identity](https://learn.microsoft.com/en-us/typography/opentype/spec/name)
- [Registered weight axis](https://learn.microsoft.com/en-us/typography/opentype/spec/dvaraxistag_wght)
- [Registered italic axis](https://learn.microsoft.com/en-us/typography/opentype/spec/dvaraxistag_ital)
- [Registered slant axis](https://learn.microsoft.com/en-us/typography/opentype/spec/dvaraxistag_slnt)
- [Fontconfig face and instance index implementation](https://github.com/fontconfig/fontconfig/blob/main/src/fcfreetype.c)
