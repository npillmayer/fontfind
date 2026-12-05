# fontfind: Find and Obtain Fonts for TySE

**Status:** Simplified architectural proposal; new matching rules remain under discussion  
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
and field names are illustrative:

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

The new descriptor format belongs to the broader matching workflow. Its eventual
Go type must not silently change the existing `Descriptor` or strict `Request`.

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

### Remaining matching decisions

Decisions to discuss before implementing matching:

- How weight/slant preferences interact with the agreed family match tiers.
- When an approximation outside the listed alternatives is permitted.
- How ties and provider preferences are handled deterministically.

## Confidence and explanations

The new workflow has four match-confidence levels: `HIGH`, `MODERATE`, `LOW`
and `NONE`. These summarize the selected match, not numerical probabilities or
a proof of complete font validation. Confidence is returned with the result;
the request does not carry a minimum-confidence threshold.

The definition of `HIGH` and use of `MODERATE` for substring matches and later
declared preferences are agreed. The remaining approximation behavior is still
under discussion:

| Confidence | Meaning |
| --- | --- |
| HIGH | Known metadata establishes every specified first preference, with an exact family-name match or known membership in a directly requested generic bucket. |
| MODERATE | Known criteria are matched using a family-name substring or a later declared preference. |
| LOW | Selection depends on an approximation or uncertain metadata. |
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

Confidence must not conceal operational failures or promise uniqueness after
silently omitting troublesome candidates. Whether the new matcher can continue
to a declared alternative after a failure, and how it reports that failure, is
still to be defined. This does not alter existing strict rejection rules.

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
This proposal does not claim that the new CLI or broader helper is implemented.

## CLI scope

The CLI should expose catalog management, finding from descriptor files,
obtaining/caching/exporting concrete fonts, and explicit collection extraction
or variable-font instancing. Library operations supply the implementation;
the CLI adds input/output handling and useful human-readable or JSON reports.

Choose command names and flags after the descriptor and result behavior is
settled. Include cache/project-folder configuration and explicit catalog refresh.
Google Fonts access, downloads and external instancing follow the caller's
configured source/backend policy.

## Implementation order

1. Settle the remaining interactions between criteria, tie-breaking, provider
   preferences and approximation rules using small concrete examples. Family
   exact-then-substring order, generic buckets, weight buckets and aliases are
   agreed. `HIGH` requires every specified first choice, including directly
   requested buckets; family substring matches are `MODERATE`.
2. Implement catalog-based matching and concise results, keeping the strict API
   regression tests intact.
3. Expose catalog management and find/obtain operations through a small CLI.
4. Add collection extraction and the optional instancing backend, backed by a
   cache and explicit support checks.
5. Connect TySE to the obtained resource and validate real shaping/layout use.

Use controlled catalogs and fonts for exact-then-substring preference order,
generic membership and keyword/name collisions, weight labels, unknown metadata,
ties, errors, Google cache behavior and retained IO. Test extraction and
instancing separately, including output usability and source changes. Keep the
ordinary suite offline; real external-backend tests should be opt-in. Preserve
the full offline race and pure-Go checks as implementation develops.

## References

- [fontfind mission and existing APIs](../ReadMe.md)
- [Existing handoff contracts and validation](HANDOFFS.md)
- [Saved catalogs and exporters](../locate/systemfont/ReadMe.md)
- [TySE font-loading design](../../tyse/doc/DESIGN.md)
- [FontTools instancer documentation](https://fonttools.readthedocs.io/en/latest/varLib/instancer.html)
