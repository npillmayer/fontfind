# Font discovery and preparation for TySE

## Purpose and boundaries

Fontfind finds and obtains a concrete font. Its library and CLI connect saved
font catalogs to matching, byte access, local caching, preparation and project
collection. Installed fonts and Google Fonts share this workflow without hiding
their different storage and execution requirements.

For TySE, discovery happens during Hugo or user-driven preparation:

```text
HTML/CSS + explicit font requirements
                 |
          fontfind collection
                 |
       project/fonts/ + fonts.yaml
                 |
       TySE layout and rendering
```

Hugo owns producing requirements from its inputs. Fontfind does not analyze CSS
or discover which declarations a document uses. TySE expects fonts to be in place
and owns shaping, glyph-coverage fallback, layout, rendering and PDF subsetting.
It does not need discovery, downloading or instancing during typesetting.

The library defines policy independently of command-line parsing. The CLI uses
urfave/cli/v3 as a thin adapter with human-readable and structured reports.
Matching, obtaining, preparing, caching, exporting and collection are separate
operations. A caller can explain a selection without obtaining its bytes.

The module stays pure Go. OS commands and shell exporters are explicit
capabilities; there is no cgo dependency, custom native helper or automatic
backend installation. FontTools execution requires a caller-selected interpreter
and an available backend.

## Catalog discovery

Saved fontconfig, macOS, Windows and Google Fonts catalogs describe candidates.
Default installed-font discovery considers fontconfig, then macOS, then Windows,
advancing only when a catalog is absent. A present malformed, empty or nonmatching
catalog does not activate a later source. Google Fonts is explicitly selected.
When callers supply ordered catalogs, all supplied sources participate and their
order contributes to ranking.

An explicitly requested missing or malformed catalog is an operational error.
A valid empty catalog, or a valid catalog with no eligible result, can produce
`NONE`. Recorded font paths retain their meaning; they are not rebased beside an
imported catalog or treated as proof of a local OS path.

Family preferences scope discovery. Exact and substring family associations, or
known generic memberships, determine which files can need inspection. Complete
fontconfig and Windows static metadata is trusted without reopening every font.
macOS supplies enabled, valid family/file records; weight and slant require
reads of the associated family's files. Unknown generic classification does not
justify inspecting every installed font.

Static support is an admission requirement, including for `LOW` confidence.
Unsupported, unreadable or unresolved candidates known to be in a requested
family or generic bucket block selection even beside a valid candidate. Problems
in candidates whose generic classification is unknown may be bypassed by a fully
known `HIGH` or `MODERATE` match that outranks them; otherwise they remain errors,
rather than being hidden as `LOW` or `NONE`.

Identical records for one resource can collapse. Windows aliases can merge while
retaining registration scope; conflicting numeric metadata is ambiguous.
Conflicting family metadata for non-Windows records is also ambiguous. Explicit
sources remain distinct for source-order ranking. Neither incidental catalog
order nor an inferred physical-file identity resolves conflicting evidence.

Directory scanning remains a separate host-based, best-effort filename fallback.
It is unverified and does not participate in strict catalog matching. The
[discovery contracts](HANDOFFS.md#fontfind-01-verified-installed-font-matches)
define strict acceptance and the Windows exporter design.

## Catalog lifecycle

Catalog inspection, import and refresh are explicit operations for a selected
provider, independent of the host platform. They are separate from targeted
inspection of a font file.

Inspection reports the reader's normalized records: resource identity, available
family/weight/slant, registration scope, macOS typeface identity and per-record
problems. It does not open fonts, execute exporters, download data or certify
freshness, accessibility, uniqueness or an eventual match. Unsupported and
unverified records remain visible. macOS includes enabled, valid typefaces but
leaves numeric metadata unknown; legacy fontconfig style names do not become
numeric weights. Windows aliases can produce multiple records for one file.
Record counts are therefore not necessarily counts of distinct physical fonts.

Import validates and publishes the same owned snapshot of the original catalog
bytes. It preserves unsupported and inactive records, unknown fields, formatting
and any supported BOM. It does not reserialize inspection results, rewrite font
paths, copy fonts, improve confidence or make a machine-specific catalog portable.
Reads honor the supplied IO; publication is to an explicit host destination or
the host configuration directory.

Refresh invokes the selected exporter or fetches Google metadata only through
explicit caller authorization. It must not filter unsupported entries to make
selection appear more certain. Refreshing Google metadata needs an API key;
obtaining an already selected Google font does not.

### Validation and publication

Malformed or incomplete catalogs fail before results or publication. JSON object
members must be unique, even when repeated values are identical or member names
use escaped spellings. Multiple spellings that target the same known schema
field, including case and Unicode simple-fold variants, are also conflicting.
Unknown extension fields and arbitrary map keys remain case-sensitive. Duplicate
records in arrays are a separate question governed by the catalog reader.

Catalog publication stages complete validated bytes before replacing the
destination. Read, validation or staging failure preserves the previous catalog.
Final symlinks and non-regular destinations are rejected. There is no delete-first
fallback. Replacement inherits platform rename guarantees, without a universal
atomic-replacement or crash-durability promise.

Concurrent publications are independent; the last successful replacement wins.
Cancellation or cleanup failure after publication does not roll it back.
Reusable locators can retain initialization state, so clients recreate them to
observe a newly published catalog.

## Descriptors and ordered preferences

A matching descriptor contains ordered family, weight and slant preferences.
At least one criterion is required by the pure matcher; catalog discovery
requires family preferences to bound its scope. Omitted criteria are
unconstrained. The single-font descriptor file is JSON; project requirements use
the separate YAML format described below.

```json
{
  "name": ["Helvetica", "Arial", "sans-serif"],
  "weight": [400, "semi", "bold"],
  "slant": ["upright", "italic"]
}
```

Preferences retain order through normalization. Numeric weight is finite in
1..1000, including fractions. Numeric requests are exact, without a tolerance.
Upright, italic and oblique are distinct. Requested values do not overwrite actual
font metadata. Descriptor files reject unknown or duplicate fields, null values,
trailing JSON and unsupported criteria rather than silently ignoring them.

### Family names and generic buckets

Each named family preference tries exact matches, then substring matches, before
advancing to the next preference. Comparison uses Unicode NFC, collapsed
whitespace and Unicode simple case folding. Words and punctuation remain
significant. Substring matching is neither a regular expression nor restricted
to the start of the family name.

For `[Helvetica, Arial, sans-serif]`, the order is exact Helvetica, families such
as Helvetica Neue, exact Arial, families containing Arial, then known sans-serif
members. Thus an eligible Helvetica Neue precedes an eligible Arial. Likewise,
Times can match Times New Roman. Substring matches are `MODERATE` when the other
criteria are known; the reported family remains the actual selected family.

Catalog-provided alternate names for the same family can match. Substitute
families remain separate preferences rather than being treated as aliases.

| Generic bucket | Required classification |
| --- | --- |
| serif | Known serif membership |
| sans-serif | Known sans-serif membership |
| monospace | Known fixed-width membership |

Membership can overlap. It comes from catalog classification or explicit
family-to-bucket assignments, never from a filename or a suggestive family name.
Assignments use normalized family keys and specify complete memberships: a
missing assignment means unknown, an empty list means known to belong to none,
and a null assignment is invalid. Conflicting normalized names or aliases are
errors.

Generic keywords are reserved; `sans serif` aliases `sans-serif`. An explicit
`{"family": "serif"}` preference forces literal family-name interpretation.
Quoting a scalar alone does not. Generic preferences use classification, not
substring matching. A first-choice known generic can qualify for `HIGH`; a later
generic preference yields `MODERATE`. Unknown classification cannot establish
`HIGH`.

### Weight buckets and aliases

Weight labels request equivalence buckets. They do not replace exact numeric
requests or derive metadata from localized font style labels.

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

Midpoints belong to the heavier bucket. Fractional weights use the same
intervals; unknown, non-finite and out-of-range values belong to no bucket. The
nominal weight serves ranking without changing actual metadata.

Request labels accept case, whitespace and hyphen variations. `normal` aliases
`regular`, and `semi` aliases `semibold`. Assuming other first choices match,
`[semibold]` can match actual weight 580 with `HIGH`; `[600, semibold]` matches 580
with `MODERATE`; `[600]` cannot match 580.

## Ranking and confidence

A known attribute contradicting all supplied preferences makes a candidate
ineligible. Missing requested metadata can leave a plausible candidate with
`LOW` confidence. Unknown metadata for an omitted criterion does not lower
confidence. Unsupported data is an admission error, not uncertain metadata.

Eligible candidates are ranked in this order:

1. Fully known matches before uncertain matches.
2. Family preference order, then exact before substring within that preference.
3. Slant preference order.
4. Weight preference order.
5. Distance from a requested weight bucket's nominal value.
6. Configured catalog source order.
7. Preparation cost: ordinary static resource, extraction, then instancing.
8. Normalized actual family, resource path and origin.
9. Numeric face index.

A tie remaining at the best rank is ambiguous; input order never decides.
Catalog adapters may collapse identical records before matching, while duplicate
indistinguishable entries supplied directly to the pure matcher remain ambiguous.
Ties among inferior candidates do not block a better result. Ranking does not
invent OS paths for virtual resources.

| Confidence | Meaning |
| --- | --- |
| `HIGH` | Every specified criterion satisfies its first preference with known metadata. First-choice weight and generic equivalence buckets count. |
| `MODERATE` | All specified criteria are established, but a substring family or a later preference is used. |
| `LOW` | A plausible candidate lacks metadata needed to establish one or more requested criteria. |
| `NONE` | No eligible match. |

Confidence describes the match, not a probability, a validation certificate or
backend availability. It is returned with actual attributes and an explanation.
There is no minimum-confidence request field. Applications decide whether to
accept the result. Missing metadata stays unknown; errors such as malformed
catalogs, ambiguity, unreadable fonts or failed preparation remain operational
errors. Failure does not silently select the next candidate.

For families `[Helvetica, Arial, sans-serif]`, weights `[400, semibold]` and
slants `[upright, italic]`, the following assume upright unless stated otherwise:

| Candidates | Selection |
| --- | --- |
| Helvetica 400; Helvetica Neue 400 | Helvetica 400, `HIGH` |
| Helvetica 600; Helvetica Neue 400 | Helvetica 600, `MODERATE` |
| Helvetica Neue 600; Arial 400 | Helvetica Neue 600, `MODERATE` |
| Helvetica 400 italic; Helvetica 600 upright | Helvetica 600 upright, `MODERATE` |
| Helvetica with unknown weight; Arial 400 | Arial 400, `MODERATE` |
| Only Helvetica with unknown weight | Helvetica, `LOW` |
| Only Helvetica 700 | `NONE` |

The pure matcher operates on supplied entries without IO. It validates their
metadata and ranks them; catalog/file support admission belongs to the provider
or caller supplying those entries.

## Resources, obtaining and exporting

A result identifies the retained resource, actual attributes, confidence and
explanation, provider/source provenance, and an optional preparation plan.
Unknown family/slant is empty and unknown numeric weight is zero; structured
reports represent unknown actual fields as null. Actual values are never filled
from the request merely to complete a report.

`Path()` remains relative to the retained filesystem. `LocalPath()` is optional
and requires an explicit mapping to a real OS-backed resource. Catalog labels,
remote origins and virtual filesystem paths do not establish that mapping.
Metadata reads and later byte reads use the retained source, without host fallback.
See the [resource contracts](HANDOFFS.md#fontfind-02-resource-origin-and-local-path-access).

Obtaining produces an owned byte snapshot of a concrete static font. Byte access
returns independent data. Subsequent source changes or caller mutations cannot
change the obtained snapshot. The resource itself may still identify mutable
storage; a path is not a content-version guarantee.

Ordinary obtaining accepts supported standalone static TrueType or CFF fonts.
It validates supported structure through the parser without certifying every
glyph, rendering behavior or catalog attribute. Collections and variable fonts
need explicit preparation. Ordinary obtaining does not silently extract,
instance, download or fall back.

After ordinary obtaining, source provenance still describes the original
resource. Preparation separates the original resource from the concrete prepared
font. Managed caching exposes the cached copy as its own resource while retaining
discovery provenance. These distinctions let clients choose owned bytes, a managed
local file or an explicitly exported project file.

Single-font export creates a new file without overwriting an existing file,
including identical bytes, a source alias or a symlink. The parent must exist.
The caller's extension does not convert the format. Complete-file publication
requires no-replace hard-link support and does not promise crash durability.
A late cleanup error can accompany a completed output path; the published file
is not rolled back. Export does not change the original source's provenance.

## Managed caching and Google Fonts

Managed caching uses immutable content-addressed objects keyed by SHA-256 of
the bytes. References separately identify a remote URL/version or a preparation
input and policy. Identical bytes can share one object across origins. Cache
configuration chooses an explicit shared or project-local host directory;
constructing the cache does not itself write files.

Objects and references use complete-file publication and integrity checks.
Existing corrupt objects or dangling references are errors, not permission to
overwrite or silently redownload. Publication requires filesystem hard-link
support. A later failure can leave a complete unreferenced object. Concurrent
misses may download the same source more than once without exposing partial
objects. This managed cache is separate from the legacy provider cache and does
not implicitly migrate or repair it.

An object-cache hit means the object already existed; it does not necessarily
mean no HTTP request occurred. A preparation reference hit means the prepared
result can be reused without instancing. A same-URL/same-version reference remains
authoritative until removed. Expiry, forced refresh, eviction and garbage
collection are separate future policies.

Google discovery uses a saved catalog of ordinary static TTF variants, including
static variants offered for variable families. `regular` and `italic` mean weight
400; numeric variant names and an italic suffix provide other weights/slants.
Known serif, sans-serif and monospace categories supply generic memberships.
Other categories remain unknown unless explicit complete assignments override
them, including an explicit empty membership.

A selected Google resource has remote provider/origin information and no local
path before obtaining. Its retained resource alone does not perform HTTP reads.
Obtaining requires the managed cache even for offline reuse. Download permission
allows a cache miss to fetch the selected variant; a cache hit needs neither
network permission nor an API key.

Downloads are limited to the supported Google font endpoint: HTTPS
`fonts.gstatic.com/s/`, with legacy HTTP links upgraded and redirects constrained.
There is no arbitrary-URL or CSS fallback. Managed font objects and downloads are
bounded at 64 MiB and fetched catalog metadata at 32 MiB. Remote variable designs, web-only
formats, collections and unknown variant names remain unsupported candidates,
including beside a supported variant in scope.

Catalog refresh is distinct from downloading selected font bytes. Refresh needs
an explicitly supplied API key; CLI refresh can read it from the environment.
Finding, obtaining cache hits and downloading known variants do not need that key.

## Targeted inspection and preparation

Targeted inspection reads one selected resource and reports faces, metadata,
axis definitions and a content digest. It does not execute helpers, download data
or write caches, and it does not certify complete rendering support.

Preparation produces one concrete static font. Static TrueType and CFF faces can
be extracted from collections. The face is explicitly identified; a direct
collection request supplies an index even for face zero. No operation silently
chooses a collection's first face. Extraction preserves the selected face's
outline/layout data, metrics and glyph identity rather than subsetting it.
Malformed or ambiguous containers fail.

Supported variable preparation covers ordinary TrueType `glyf`/`gvar` designs,
including those inside collections. CFF2, VARC and variable color/bitmap formats
remain unsupported. A backend's broader capabilities do not imply that fontfind
accepts every variation extension.

For direct preparation, explicit axes are finite coordinates with valid four-byte
ASCII letter/digit/underscore tags and must lie in the font's axis ranges.
Omitted axes, including hidden and custom axes, use font-defined defaults. Every
axis is pinned, so output is static. Static faces reject axis settings. There is
no automatic optical-size selection, clamping, partial instancing or implicit
named-instance choice.

FontTools is an explicitly selected external instancing backend. Collection
extraction is pure Go. Backend execution uses private staging data; it does not
mutate the caller's source or final output. The same owned input snapshot is
hashed and processed, without reopening an optional local path.

Output is checked as a supported static font, without variation tables and with
unchanged glyph count and units per em. The backend remains responsible for
instancing mathematics; these checks do not independently recompute it. Actual
output metadata is read separately from requested coordinates and catalog claims.
Names and style metadata are not automatically rewritten to echo the request.

Preparation-cache identity includes the source digest, face, full coordinate
tuple, preparation policy and backend version. A variable-font cache lookup
still needs the backend version identity, even when instancing can be skipped.

## Preparation-aware matching

Preparation-aware catalog matching is opt-in. Ordinary `MatchCatalogs` and strict
resolvers retain their static-only acceptance. A preparation plan contains the
face index, complete sorted axis tuple and source digest. The selected resource
remains the original resource; planned actual attributes describe the intended
concrete match.

A plan is data, not permission to run a backend. Execution requires explicit
backend/cache policy and checks the source digest against its owned input
snapshot before execution or publication. Changed content is unverified and
requires matching again. Ordinary static results have no plan and are not pinned
to a digest by this mechanism.

### Catalog association and admission

Family association precedes inspection. Declared standalone static fontconfig
and Windows resources retain catalog-only admission; collection and variation
candidates need targeted reads through retained IO. macOS reads its associated
family files. Matching does not enumerate directories, refresh catalogs, download
fonts or probe helpers.

Fontconfig face and instance records associate a family with a physical design.
Base, named-instance and variable-design rows for that face do not implicitly
pin named coordinates or assign a named instance's weight to the whole design.
Coordinates come from the inspected design and the request. Strict matching
continues to reject these non-static candidates.

Windows uses exported face indexes/counts and localized aliases. Stale counts,
missing evidence, unreadable data and general unsupported standalone statuses
are not waived. Known collection/variation statuses can be resolved by fresh
inspection, subject to the same support checks as execution.

macOS collections require every enabled, valid typeface record in scope to name
exactly one inspected PostScript identity, then agree with that face's family
names. Disabled, invalid and unlisted siblings cannot become candidates merely
because they share a family. Different families in a collection retain separate
generic classifications. Missing or stale identity is unverified; identity shared
by multiple faces is ambiguous. A collection without usable identities is not
expanded by family alone.

PostScript identity must remain distinguishable from outline validity so an
enabled malformed or unsupported face cannot disappear beside a healthy match.
Conflicting identity records leave identity unknown. Older standalone catalog
records without typeface identity retain their family association; when identity
is supplied, it is checked. No macOS route assumes face zero.

Indexed family disagreements, conflicting known static metadata and missing
family associations fail. Variable coordinates use fresh file metadata rather
than catalog named-instance weights. Unsupported or malformed in-scope faces
remain errors, including beside usable alternatives.

### Coordinates and selection

Explicit axes are hard constraints. An absent axis or out-of-range value makes a
candidate ineligible; malformed or non-finite coordinates are errors. Descriptor
preferences still apply alongside explicit coordinates.

A `wght` axis uses the first attainable numeric preference exactly, or the value
closest to the first attainable bucket's nominal weight. A 610..625 design can
satisfy semibold at 610 with `HIGH`, but cannot satisfy numeric 600. No numeric
request is clamped.

An `ital` axis can select 0 or 1 for nonitalic/italic preferences. Fractional
explicit `ital` values have unknown categorical slant. A `slnt` axis can select
zero for upright; otherwise its default or an explicit angle is used. No arbitrary
oblique angle is invented. A design whose default is upright needs an explicit
nonzero angle to offer oblique. Existing italic designs retain that classification
when no `ital` axis changes it. Other omitted axes use their defaults.

The common ranking order applies: source priority precedes preparation cost.
Confidence describes planned attributes independently of helper availability or
preparation success. Neither preparation nor caching promotes confidence; output
actual metadata is reported separately.

| Request and candidates | Selection |
| --- | --- |
| Bold; static 400 and variable weight 100..900 | Variable plan at 700, `HIGH` |
| Semibold; variable weight 610..625 | Variable plan at 610, `HIGH` |
| Numeric 600; only variable weight 610..625 | `NONE` |
| Equal descriptors/source; static 700 and variable supporting 700 | Static resource |
| Equal descriptors; earlier catalog variable and later static | Earlier catalog variable |
| Collection lists First 400 and Second 700; request First 700 | `NONE` |
| Numeric 400 plus explicit weight axis 700 | `NONE`, unless a later listed weight accepts 700 |

## Project font collection

Collection resolves explicit requirements into a self-contained project. Every
declared default, rule and ordered fallback is obtained as a concrete static
font, with preparation where enabled. All entries are required, even if a given
document does not use them. Coverage fallbacks are later TySE choices; they do
not silently recover from failed discovery or obtaining.

The project contains its consolidated input, a path-only mapping, collected
fonts and an ownership inventory:

```text
project/
  document.html
  fonts.yaml
  fonts/
    fontfind-<regular-sha256>.ttf
    fontfind-<bold-sha256>.ttf
    .fontfind-owned.json
```

Actual names contain the full 64 lowercase hexadecimal SHA-256 digest of obtained
bytes. The extension is `.ttf` or `.otf` according to actual format. Identical
bytes are stored once; several mapping entries can reference the same file.
All font references are relative to the mapping, so the project can move without
the source machine's fonts or cache. Virtual sources are supported without
inferring an OS path.

### Requirements-file format

Requirements are one YAML document with required `default` and optional ordered
`rules` and `fallbacks`. Every source is an explicit object specifying exactly
one of `path` or `find`. Bare path strings are not shorthand for source objects.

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

A path is nonempty; relative paths resolve beside the requirements file.
Programmatic requests supply their base directory. `find.name` is a nonempty
list. Weight/slant preferences are lists, including single choices; omission
leaves that criterion unconstrained. Literal-family objects and generic/weight
buckets keep the matching semantics above.

Outer rule fields select document styles independently of inner font preferences.
Family is an exact selector; omitted family/slant and omitted or zero weight are
wildcards. Nonzero integer weights in 1..1000 match exactly. Outer slant uses
`normal`, `italic` or `oblique`; inner `find.slant` uses `upright`, `italic` or
`oblique`. Selectors never supply implicit search criteria or change actual font
metadata. Rules and fallbacks retain order.

Optional `face` and `axes` sit beside `path` or `find`. `face` is a nonnegative
zero-based index allowed only with an explicit path, and required for a collection
even for index zero. With `find`, discovery selects the face. Axes follow the same
preparation and preference constraints; they do not authorize execution.

Unknown fields, duplicate keys, multiple documents, invalid types, aliases and
merge expansion are rejected. A source cannot combine path and find. Catalogs,
generic assignments, download permission, cache policy, backend selection and
pruning permission are caller options outside the requirements file.

### Mapping and reports

The generated mapping uses TySE's path-only schema:

```yaml
# Generated by fontfind collect.
default: fonts/fontfind-<regular-sha256>.ttf
fallbacks:
  - fonts/fontfind-<fallback-sha256>.ttf
rules:
  - family: serif
    weight: 700
    slant: normal
    path: fonts/fontfind-<bold-sha256>.ttf
```

Requirements and resolved mapping are separate formats. The mapping retains
selectors and ordering while replacing source specifications with project paths.
It does not include matching or preparation settings. A rule for serif/700/normal
can point to a different actual family or weight selected through its declared
preferences; the selector must not be rewritten from that metadata.

Reports carry actual metadata, confidence, original/concrete provenance,
preparation and cache details. Explicit paths have no fabricated match or
confidence. Unknown actual metadata is null. Entry order follows requirements,
while created, reused and pruned path lists count each physical output once.
TySE needs the mapping and fonts, not the collection report or ownership inventory.
Text and structured reports preserve the same distinction between selected and
prepared metadata. A pure no-match outcome is distinct from an operational
failure; a no-match error joined with a cleanup or reporting failure must still
be reported as an operational failure.

### Publication and repeat runs

Each run resolves current requirements and catalogs. A previous mapping is not a
lockfile for source selection. Identical obtained bytes produce identical names;
existing files are reused only after content verification. Corrupt, symlink or
non-regular destinations fail without being overwritten. Unchanged bytes and
mapping need not be rewritten, preserving their modification times.

All required fonts must be ready before the new mapping is published. Fonts are
published as complete new files; the mapping is published last as the project
commit point. Failures before that point leave the previous mapping and its
referenced fonts usable. Complete unreferenced new files may remain after a
failure.

The ownership inventory records files created by collection; merely reusing an
existing file does not claim ownership. Before mapping publication it
conservatively retains ownership of old and new files so interrupted publication
can be recovered. An existing mapping is replaceable only when it carries the
generated marker. Inputs, source fonts and unrelated output files must not be
overwritten. Alias protection uses confirmed source identity where available;
opaque virtual sources do not justify guessing host aliases.

Mapping replacement follows platform rename guarantees without delete-first
fallback or a general crash-durability promise. Late cancellation, cleanup or
reporting errors do not roll back a completed publication. Results distinguish
`not-published`, `published` and `unchanged`, including alongside an error, so
callers can tell whether a complete mapping is usable.

### Cleanup and concurrency

Normal runs retain old fonts, allowing consumers of an older mapping to finish.
Explicit pruning happens after publication and considers only previously owned
files absent from the current mapping. A file must still have its expected full
content identity before deletion. Unrelated, changed, unreadable, symlink and
non-regular files are retained. Shared caches are outside project pruning.

Verification streams the whole file with bounded memory. A download-size limit
must not make a larger valid uncached static font permanently unprunable.
Cancellation is checked before deletion, and interrupted pruning retains enough
ownership information for a later run.

Pruning requires a quiet project with no consumers relying on older mappings.
Collection has an exclusive-writer contract for a canonical project directory;
a competing writer receives a busy error. Stale ownership of the writer lock
requires explicit recovery, not automatic stealing. Applications must not modify
managed files concurrently.

## Compatibility

The legacy descriptor, strict numeric request and ordered matching descriptor
have separate meanings. Strict installed-font APIs retain exact catalog-based
matching and rejection of unsupported candidates. `HIGH` confidence does not
replace their quality/evidence contract. Opt-in preparation does not broaden
ordinary static matching or strict acceptance.

Filesystem-relative paths, optional confirmed local paths and retained IO keep
the [resource contracts](HANDOFFS.md). Directory enumeration stays host-based and
unverified. Downloads, catalog generation, backend execution, host output and
pruning remain explicit capabilities. Requirements and preparation plans describe
work without granting those capabilities.

## Future directions

These are open questions or optional extensions, not implicit changes to current
matching or execution policy:

- [ ] Define shared-cache expiry, forced refresh, eviction and garbage collection.
  Project pruning does not provide lifecycle management for shared caches.
- [ ] Discover and obtain remote variable Google designs. Ordinary Google static
  variants and local variable preparation are separate capabilities.
- [ ] Define explicit named-instance selection rather than inferring it from a
  catalog row or font style name.
- [ ] Evaluate additional outline/variation formats, including CFF2, VARC and
  variable color/bitmap fonts, with explicit support and validation contracts.
- [ ] Evaluate an optional native Go instancer or additional backends while
  preserving the no-cgo boundary and explicit backend selection.
- [ ] Define ordered stretch preferences and any axis integration into the
  single-font descriptor. Explicit preparation axes already have their own rules.
- [ ] Consider YAML for single-font descriptors separately from YAML project
  requirements.
- [ ] Decide whether broader approximation outside declared preferences, or
  continuation after operational failures, warrants an explicit policy. Neither
  is implied by `LOW`, and strict unsupported rejection must remain intact.
- [ ] Exercise the application boundary from Hugo-produced requirements through
  collection, project relocation and TySE consumption. Keep selector semantics,
  resource lifetime and input/output identity protection explicit; do not move
  discovery into the typesetter runtime.

Bounded reads, broader IO cancellation and download coordination are tracked in
[reliability open work](FINDINGS.md#open-work). Native Windows exporter validation
is tracked in [open platform validation](HANDOFFS.md#open-platform-validation).

## Related documents

Usage and command examples belong in the package guides:

- [Library usage](../README.md)
- [Matching](../matching/README.md)
- [Saved catalogs and exporters](../locate/systemfont/README.md)
- [Google Fonts](../locate/googlefont/README.md)
- [Project collection](../collection/README.md)
- [CLI usage](../cmd/fontfind/README.md)

Design references:

- [Strict matching and resource contracts](HANDOFFS.md)
- [Reliability and open questions](FINDINGS.md)
- [Promise lifecycle](PROMISE-LIFECYCLE.md)
- [TySE font-loading design](../../tyse/doc/DESIGN.md)
- [urfave/cli/v3](https://pkg.go.dev/github.com/urfave/cli/v3)
- [FontTools instancer](https://fonttools.readthedocs.io/en/latest/varLib/instancer.html)
- [OpenType SFNT and collection structure](https://learn.microsoft.com/en-us/typography/opentype/spec/otff)
- [OpenType name table and PostScript identity](https://learn.microsoft.com/en-us/typography/opentype/spec/name)
- [Registered weight axis](https://learn.microsoft.com/en-us/typography/opentype/spec/dvaraxistag_wght)
- [Registered italic axis](https://learn.microsoft.com/en-us/typography/opentype/spec/dvaraxistag_ital)
- [Registered slant axis](https://learn.microsoft.com/en-us/typography/opentype/spec/dvaraxistag_slnt)
