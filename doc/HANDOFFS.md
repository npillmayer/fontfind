# Sibling-module handoffs

Status: 2026-12-04. The single-document milestone builds and runs against the
current sibling checkouts without changing them. These notes describe follow-up
contracts and limits; they are not external issue submissions.

The implemented path-based `--fonts` integration uses the existing sibling APIs
without changes: TySE parses tytui's YAML format and supplies selected faces to
typography's style mapper and OpenType services. The newly adopted installed-font
discovery extension will use byte-based loading: `ScalableFont.ReadFontData()`
feeds a retained `fontresource.Resource`, which the existing OpenType adapter
loads directly. Absolute local paths are not required for this sequence.

The handoffs are independent: FONTFIND-01 supplies verified matches from catalog
lookup and explicitly unverified directory fallback results, FONTFIND-02 supplies
local provenance for export and output protection, and FONTFIND-03 fixes
selected-font IO injection. Nil/system-IO byte loading already works. All fontfind
changes belong to that module's owner.

## FONTFIND-01: verified installed-font matches

Owner: `fontfind`. Status: implemented on 2026-12-04, including saved fontconfig
and macOS catalogs, targeted macOS file metadata, strict cache acceptance and
controlled tests. TySE still owns adopting the API before enabling its installed-
font discovery feature. The full offline suite passes with the race detector.

The adopted [TySE discovery design](DESIGN.md#integrated-font-discovery) needs a
concrete family/weight/slant selection before layout. A successful lookup must
provide evidence about the selected font, rather than echoing the request.

Agreed scope: strict matching uses saved catalogs for discovery. The fontconfig
catalog is a trusted source of family, numeric weight and slant. On macOS, a saved
`system_profiler` JSON catalog supplies family and file locations; numeric weight
and slant are read only from the requested family's candidate files. Directory
scanning remains a best-effort filename lookup with unverified results; it does
not supply strict matches. This increment does not require opening every
discovered font to build a metadata index, adding a directory catalog cache,
or reparsing fonts to corroborate complete fontconfig metadata. The macOS route
uses the built-in catalog exporter and Go file readers, without cgo or a custom
native helper.

Implemented API and policy:

- [`fontfind.Request`](../selection.go) carries a literal family, numeric
  OpenType/CSS `Weight` in 1..1000 (including fractions), and explicit `Slant`.
  `ScalableFont.Match()` separates `Requested` from `Actual`, with `Quality` and
  `Evidence`. Empty actual family, zero weight and empty slant mean unknown.
  `WeightLabel` derives a display label without replacing the numeric weight.
- [`systemfont.FindStrict`](../locate/systemfont/systemfont.go) returns a
  context-aware strict locator; `FindLocalFontStrict` is the one-shot version.
  [`locate.NewStrictResolverPipeline`](../locate/strict.go) uses separate strict
  cache keys and verifies `Match().IsExact(request)` on provider and registry
  hits. An unverified cached object or readable fallback cannot satisfy it.
- Strict family comparison uses NFC, collapsed Unicode whitespace and case
  folding; punctuation is literal. Numeric weight/slant comparison is exact.
  Identical same-path records collapse. Conflicting same-path records or equally
  eligible distinct files produce `ErrAmbiguous`, independent of export order.
  Version and duplicate labels do not select a preferred file.
- The saved fontconfig file is `<UserConfigDir>/<appkey>/fontconfig/fontlist.txt`.
  The new `fontfind-fontconfig-v1` export has six tab-separated fields: escaped
  file, escaped primary family, numeric fontconfig weight, numeric slant, index,
  and variable flag. Weight conversion is piecewise and preserves fractions;
  style labels never override it. Complete catalog metadata is trusted without
  opening font files. Legacy style-only rows remain unverified.
- Only absence of that file permits trying
  `<UserConfigDir>/<appkey>/macos/fonts.json`, a saved
  `system_profiler -json SPFontsDataType -detailLevel full` export. A present
  fontconfig catalog, including an empty, legacy, malformed, unreadable or
  non-matching one, remains authoritative. Neither route invokes an exporter.
  Export/refresh commands and format details are in the
  [systemfont guide](../locate/systemfont/ReadMe.md#saved-catalogs-and-precedence).
- The macOS reader requires explicit enabled/valid file and face records. It
  filters literal family first and reads only those candidates' SFNT/OS/2 weight
  and version-aware selection flags through their retained injected filesystem.
  Catalog family/path remain trusted; localized styles are ignored. OS/2 v0–3
  sloped faces cannot distinguish italic from oblique and remain unverified.
  Missing, contradictory or insufficient metadata never becomes an exact match.
- TTC/OTC, multiple faces under one file, variable fonts, nonzero fontconfig
  face/named-instance indexes and unsupported containers return `ErrUnsupported`.
  A requested-family candidate with unresolved metadata or a read/unsupported
  error blocks strict selection; it is not silently discarded to assert uniqueness.
- Legacy `Find`/`FindLocalFont` still provide best effort: fontconfig patterns may
  be regexes, macOS families remain literal, and known nearby variants report
  approximation. Unsupported candidates do not block an otherwise unique usable
  best-effort match. If selection fails, their `ErrUnsupported` causes remain in
  the error chain; ambiguity and other failures still block success. This does
  not relax strict rejection of unsupported requested-family candidates.
  Directory scanning remains host-based and is used only when
  catalogs are absent (or appkey is empty). Every directory result is unverified
  with unknown actual family/weight/slant. System-font legacy `Style`/`Weight`
  fields use explicit unknown sentinels when not known/representable, never the
  requested values. `Path()` and FONTFIND-02 provenance semantics are preserved.
- `LookupError` wraps provider/operation/path and underlying errors. Both
  pipelines preserve provider failures for `errors.Is`/`errors.As`, including
  filesystem and cancellation causes. Catalog initialization and targeted macOS
  metadata are cached per locator. Cancellation is checked between synchronous
  operations, including after fontconfig resource binding and strict registry
  lookup, before accepting a result. Cached metadata is not a byte snapshot or
  a version lock.

Controlled fixtures are in [catalog_test.go](../locate/systemfont/catalog_test.go),
[macos_test.go](../locate/systemfont/macos_test.go),
[policy_test.go](../locate/systemfont/policy_test.go),
[regression_test.go](../locate/systemfont/regression_test.go),
[strict_test.go](../locate/strict_test.go) and
[selection_test.go](../selection_test.go). They cover numeric/slant combinations,
misleading labels, literal punctuation and normalization, duplicate order,
legacy/unreadable/unsupported metadata, targeted reads and retained sources,
virtual/host collisions, cache isolation, cancellation and wrapped failures.
The macOS collection fixture groups faces under one file's `typefaces` array,
matching the exporter; collection rejection occurs before opening its bytes.

Review fixes on 2026-12-05 add permanent controlled regressions for mixed
standalone/unsupported candidates in legacy and numeric fontconfig catalogs and
the macOS catalog/file-metadata routes. They check usable best-effort selection,
unsupported-only errors, ambiguity, strict rejection, regex matches and export
order. Cancellation fixtures cancel inside selected-font `DirFS` and strict
registry lookup, proving that neither boundary can publish a canceled exact
success; a canceled call does not poison the reusable catalog or mutate the
registry. The new regression tests reproduced the reviewed failures before the
fixes and pass afterward.

Validation on 2026-12-05, including the review regressions (all packages pass):

```sh
go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=60s
```

The live Google integration test is skipped; controlled Google/cache tests run.
Tests use saved synthetic catalogs and SFNT metadata fixtures, not installed fonts.

Agreed contract (implemented):

1. A compatible result/API that separates the requested descriptor from the
   actual selected family, weight and slant. Report provider and match quality:
   verified exact match, approximation, unknown/unverified result, or ambiguity.
   Unknown metadata must remain unknown; do not populate it from the request.
   For fontconfig, verification means comparing the request with the selected
   entry's trusted catalog metadata; it does not promise independent validation
   against the currently loaded bytes. For macOS, trust catalog family/location
   metadata and verify weight/slant from the candidate font data. Associate all
   reported metadata with the selected resource. Neither saved catalog promises
   freshness or discovery of fonts installed after export.
2. Strict catalog lookup must support literal family names and exact numeric
   weight/slant selection. Retain the OpenType/CSS numeric weight as authoritative
   and derive labels such as regular, semibold and bold from it. Descriptive
   style names must not override numeric weights. Match slant independently,
   distinguishing upright, italic and oblique where the evidence permits it.
   Document normalized-name and duplicate-candidate selection rules for both
   catalog adapters, including provider precedence when both are configured.
   Do not silently satisfy a missing variant with a nearby one. Broader matching
   can remain available to other clients if it reports its actual quality.
3. For fontconfig, document the richer saved catalog export and its format:
   entries must supply the actual family, file location, numeric weight and
   separate slant. Convert fontconfig's weight scale to OpenType/CSS numeric
   weights. Legacy catalogs with only descriptive style names cannot establish
   exact numeric weights; incomplete metadata must remain unverified.
4. On macOS, consume a saved JSON catalog produced by
   `system_profiler -json SPFontsDataType -detailLevel full`. Document its config
   location and explicit export/refresh workflow; do not invoke the command on
   each lookup or generate the catalog implicitly. Parse family/typeface records
   and their parent file paths, with a documented policy for enabled, valid and
   duplicate entries. First restrict candidates to the requested literal family,
   then read numeric weight and slant only from that family's candidate files.
   Do not open unrelated families' files or infer variants from localized style
   strings. Use OpenType numeric weight and version-aware selection flags;
   unavailable or ambiguous metadata remains unknown and cannot establish an
   exact match. Reads must use the same filesystem source as resource loading,
   including injected IO; a metadata-read failure must not fall back to host
   bytes. Read failures and unsupported formats remain distinguishable. Catalog
   entries may describe multiple faces in a collection, but TTC loading remains
   outside this increment: surface unsupported selection rather than silently
   choosing the first face or returning an entire collection as a selected face.
5. Keep directory scanning as a best-effort, unverified fallback. A filename
   match, including an exact filename match, is not verified family/weight/slant
   metadata. Do not infer the selected attributes from the request or require
   scanning font contents to upgrade these results. A missing, unusable or
   non-matching catalog must not become a successful strict lookup through a
   directory fallback; if a fallback object accompanies a strict lookup failure,
   preserve both the failure and the unverified quality.
6. Preserve structured/wrapped provider failures so clients can distinguish
   not-found, I/O failure, cancellation and unsupported/ambiguous selection.
   A usable fallback object must never erase the unsuccessful lookup status.
   Cache hits must preserve actual match metadata and quality, not just a font
   object. Keep existing APIs compatible where feasible.

Acceptance fixtures, owned and tested in fontfind:

- A controlled fontconfig catalog contains upright and italic faces at numeric
  weights 400 and 700; strict requests select the correct bytes and report the
  selected catalog attributes. Exercise numeric weight conversion and combined
  weight/slant selection. Verify that a face named "Bold" with numeric weight
  600 is reported as 600/semibold and cannot satisfy an exact weight-700 request.
- A controlled saved macOS JSON catalog maps requested-family records to fixture
  font files with known numeric weights and slants. Strict requests select the
  correct resource using file metadata, including combined weight/slant cases.
  Localized or misleading style strings do not affect numeric classification.
  Instrument candidate reads to prove that unrelated families' files are never
  opened and that no exporter process is invoked during lookup. Exercise missing
  files, unreadable sources, absent/insufficient metadata and unsupported TTC
  entries without fabricated exact results. Repeat with injected filesystems and
  cache hits, preserving selected metadata and its source.
- A catalog containing only weight 400 receives a weight-700 request: strict
  lookup fails. A broader lookup may return an explicitly non-exact result,
  never a successful exact-bold claim. Repeat for an absent family and
  unavailable italic/oblique variants through both strict catalog routes.
  Fontconfig entries lacking numeric metadata remain unverified; macOS catalog
  entries require the targeted file metadata before they can satisfy strict
  lookup.
- Literal family names containing regex punctuation are treated literally.
  Duplicate catalog names/versions follow the documented deterministic rule or
  surface ambiguity; reordering catalog entries cannot silently change policy.
- Controlled directory-lookup results remain unverified, including exact
  filename matches and repeated cached requests. Requested family/weight/slant
  values are not presented as selected metadata. Verify that directory fallback
  cannot turn a failed strict catalog lookup into success. No verified variant
  selection or complete family discovery is required from this route.
- Unreadable sources and cancellation preserve distinguishable causes; no-hit
  fallback results remain failures. Repeated cached requests retain truthful
  metadata. Use controlled I/O/catalogs rather than workstation-installed fonts.

TySE owns CSS-to-descriptor conversion, strict acceptance policy, job-local
registry construction, diagnostics and resource retention. For this increment,
it will accept exact matches from either complete trusted fontconfig metadata
or the saved macOS catalog plus targeted font-file metadata. It will reject
unverified directory results and non-nil resolution errors even when bytes are
available. Generic matching fixes stay in fontfind.
Existing cancellation limitations of synchronous legacy I/O remain explicit;
full interruptibility is not a requirement of this handoff.

## FONTFIND-02: resource origin and local path access

Owner: `fontfind`. Status: implemented for fontconfig, saved macOS catalog,
directory, Google Fonts and embedded providers, with controlled provenance/cache
tests. FONTFIND-01 adds macOS retained-source and symlink/local-path fixtures.
TySE integration for complete discovered-local-input protection and path export
is a separate application deliverable. This does not gate byte-based loading,
layout or selection inspection; existing explicit-input checks remain.

Agreed scope: keep `ScalableFont.Path()` unchanged as the path inside its retained
`fs.FS`. Add read-only provider/source information and a separate optional local
OS path. Record the discovery provider separately from the filesystem supplying
the bytes; a catalog path does not establish that a resource is a host file.
Embedded or virtual resources have no local OS path, and unknown local provenance
must remain absent. Missing local-path information does not prevent byte loading.
This contract also covers the existing Google Fonts provider: Google Fonts is
the discovery provider, while downloaded bytes may come from a local cache or
an injected virtual cache. An OS-backed cached file has a local path even though
the font originated remotely.

Original gap: [`ScalableFont.Path()`](../../fontfind/font.go) exposed only a path
inside a private `fs.FS`. The system provider's `wrapDirFS` separated a discovered
location into `IO.DirFS(directory)` and a basename; TySE could not recover the
directory from `Path()`.
`ReadFontData()` already supplies bytes from the resource's retained filesystem.
The missing absolute location matters when checking local output aliases or
exporting a usable path mapping, not when loading a font. Fixing IO injection
in FONTFIND-03 does not make arbitrary custom filesystems have local OS paths.
The [Google Fonts provider](../../fontfind/locate/googlefont/googlefonts.go)
similarly retained a cache filesystem and filename while exposing only the
relative filename through `Path()`. Both now have separate provenance accessors.

Implemented API in [provenance.go](../provenance.go):

- `ScalableFont.Provenance()` returns a copy with `Provider`, `Source` and `Origin`.
  The selected file name or download URL supplies `Origin`; it is a label, not a
  confirmed OS path or actual family/weight/slant metadata. FONTFIND-01 supplies
  verified matching separately through `Match()`.
- `ScalableFont.LocalPath() (string, bool)` returns a known absolute backing path
  independently of unchanged `Path()`. Both getters are side-effect free.
- `SetFSWithProvenance` binds bytes and origin together. `SetFS` clears previous
  provider/origin information; both replace any previous local path.
- Only filesystems explicitly implementing `LocalPathFS` provide a local path.
  System IO uses `LocalDirFS`, which anchors relative roots at construction and
  preserves symlink spelling (including root `..` traversal). Bare `os.DirFS`,
  virtual and opaque custom filesystems remain unknown. No host-file probing or
  materialization is used. Callers handle aliases with `os.Stat`/`os.SameFile`.
- A selected bare filename is bound through `IO.DirFS(".")`, so system IO
  supplies readable bytes and an absolute local path anchored at lookup time.
  `Path()` stays the basename; custom virtual filesystems still have no inferred
  local path.
- Google Fonts reports `google-fonts` discovery and `download-cache` storage,
  for OS-backed, virtual and opaque caches alike. Only known OS-backed caches
  expose a local path, including fresh downloads, file hits and registry hits.

Controlled tests: [provenance_test.go](../provenance_test.go),
[systemfont/provenance_test.go](../locate/systemfont/provenance_test.go),
[systemfont/io_test.go](../locate/systemfont/io_test.go) and
[googlefont/provenance_test.go](../locate/googlefont/provenance_test.go). They use
temporary files/catalogs and mocked Google responses; no installed-font scan or
live Google API is needed. The macOS-specific acceptance cases are covered by
[macos_test.go](../locate/systemfont/macos_test.go) and
[catalog_test.go](../locate/systemfont/catalog_test.go).
The 2026-12-05 review regression in
[regression_test.go](../locate/systemfont/regression_test.go) exercises bare
filenames through both legacy entry points, verifies host/local-path byte
identity, and retains the selected source after changing the working directory.
Virtual and missing-virtual cases preserve absent local paths and injected errors.

Agreed contract (implemented for the existing providers):

1. Preserve existing `Path()` and `ReadFontData()` behavior. Add read-only
   provider/source provenance for the selected resource and an explicitly
   optional absolute OS path when its actual backing file is known to be local.
   The separate `LocalPath() (string, bool)` accessor expresses availability
   without changing `Path()`. Distinguish a confirmed local path from a
   catalog/display label or an `fs.FS`-relative path. Provider/source information
   must distinguish how the
   resource was discovered (such as fontconfig, saved macOS catalog, directory
   lookup or Google Fonts) from where its bytes are supplied (such as a local
   installed file, downloaded-file cache, embedded resource or virtual storage).
   Preserve this information through the pipeline, registry and cache hits.
2. Keep the exposed local location associated with the same resource returned
   by the byte-loading API. Document symlink handling; return a usable absolute
   path that can be inspected with `os.Stat` for identity checks. TySE handles
   hard-link/symlink aliases using file identity rather than string comparison.
   Replacing a resource's filesystem/path must not retain stale provenance from
   its previous source.
3. For embedded or other non-local resources, report that no local path exists.
   An absolute-looking catalog name routed through custom IO is not evidence
   of a host file: provenance must describe the filesystem actually supplying
   the bytes. For an opaque filesystem without a known local backing location,
   leave the optional path absent. Do not fabricate an OS path, guess a private
   filesystem root, probe a same-named host file to infer provenance, or
   materialize/copy files as a side effect of asking for provenance.
4. For Google Fonts resolved into an OS-backed download cache, expose the
   absolute path of the cached file supplying `ReadFontData()`, on both fresh
   downloads and existing-file cache hits. Preserve Google Fonts as the discovery
   provider and identify the download cache as the byte source. Keep `Path()` as
   the cache-relative filename. Cover both the default user cache layout and
   configured `fonts-cache-dir` locations. With a virtual or opaque custom cache,
   omit the local OS path unless its actual local backing location is explicitly
   known. Provenance access must not trigger a download, refresh, copy or cache
   relocation. A cache path does not promise permanent availability or version
   locking. This adds provenance to existing Google Fonts functionality without
   redesigning network discovery or download-cache coordination.

Acceptance fixtures, owned and tested in fontfind:

- With ordinary system IO, fontconfig-catalog lookup, saved macOS-catalog lookup
  and directory lookup expose an absolute local location that opens the same
  bytes as `ReadFontData()` in the fixture. Repeat after caching; include filenames
  with spaces and multiple directories holding the same basename so no directory
  information is lost. Verify that `Path()` continues to return its original
  filesystem-relative value and that the optional accessor supplies the separate
  absolute location.
- Symlink-backed inputs follow the documented location contract and identify
  the expected resource. Embedded and synthetic non-local filesystems explicitly
  report no OS path rather than returning their internal relative name as one;
  this also holds for a virtual FS reached through injected IO using an
  absolute-looking catalog filename, even if a different host file exists at
  that name. Reading such a resource still returns the retained filesystem's
  bytes, and provenance access causes no file copying or materialization.
- Provenance belongs to the selected candidate, including under approximations;
  it does not reuse the original request's family string as an actual identity.
  Check provider/source distinctions after registry and cache round trips, and
  ensure that replacing a resource's filesystem/path cannot expose its former
  local location.
- Use mocked Google Fonts directory/download responses and controlled caches.
  For default and configured OS-backed cache locations, confirm that a fresh
  download and a later cache hit report Google Fonts provenance and the absolute
  cached-file path, while `Path()` stays relative and both paths load the expected
  bytes from their respective filesystems. Repeat after registry caching. With a
  virtual cache, verify that the same provider is reported but no OS path is
  inferred, even when a same-named host file exists. Asking for provenance must
  neither issue HTTP requests nor create or relocate files.

TySE will retain the selected bytes with their provenance, compute/report
SHA-256 using the existing
[`fontresource.Resource`](../../typography/fontresource/resource.go), and supply
that resource to the existing
[OpenType loader](../../typography/glyphing/adapter/opentype/loading.go).
It uses confirmed local provenance for discovered-file output-alias checks,
separately from loading. Until this contract is integrated, document that aliases
of discovered local fonts with hidden locations cannot be detected; keep checks
for all explicit inputs. Missing local metadata does not make a readable resource
unloadable. The later `fonts resolve` command can inspect such resources but
must fail path export explicitly. A saved path is not a font lock: versioned
hash verification remains application work.

## FONTFIND-03: honor IO for selected-font filesystems

Owner: `fontfind`. Status: implemented for fontconfig, directory fallback and the
saved macOS catalog added by FONTFIND-01. Controlled IO regression tests cover
legacy entry points and strict catalog lookup, including requested-family macOS
metadata reads and retained-source loading.
Nil/system-IO loading and TySE's byte-loading integration continue to work.

Agreed scope: route configured-catalog reads and candidate/selected-font reads
through the supplied IO and retain the resulting filesystem for loading. Apply
the same source rule to the macOS adapter's requested-family metadata reads.
Keep nil/system IO behavior unchanged and propagate custom-filesystem failures
without falling back to host files. Directory enumeration remains host-based
through `go-findfont`; virtualizing that search is outside this fix.

Current behavior in
[systemfont](../../fontfind/locate/systemfont/systemfont.go):

- `Find(appkey, nil)` and `FindLocalFont(appkey, nil, ...)` select `systemIO`;
  `USE_SYSTEM_IO` is nil. Its `DirFS` uses the OS-backed `LocalDirFS` wrapper,
  which adds explicit local-path provenance around `os.DirFS` (FONTFIND-02).
- The injected IO controls the configuration directory and filesystem used to
  read `fontconfig/fontlist.txt` or `macos/fonts.json`, via
  [catalog.go](../locate/systemfont/catalog.go).
- All successful lookup routes call `wrapDirFS`, which constructs the
  selected font's filesystem through the supplied `IO.DirFS`. The returned
  resource retains this filesystem. A bare filename uses `IO.DirFS(".")`
  instead of an invalid empty directory root. Directory enumeration still delegates
  directly to `go-findfont` and uses the host filesystem.
- [`ScalableFont.SetFS` and `ReadFontData`](../../fontfind/font.go) themselves
  already honor arbitrary `fs.FS` implementations and need no changes. The
  system provider now connects its injected IO to this existing behavior.

The existing [Google Fonts provider](../../fontfind/locate/googlefont/googlefonts.go)
already uses its injected `IO.DirFS` for cached-font loading. It does not have
this system-provider bypass. Preserve that behavior when adding its FONTFIND-02
cache provenance; this fix does not require redesigning Google's downloader.

Before the fix, an isolated Go overlay probe passed on 2026-12-04 without
modifying fontfind. It supplied a virtual fontconfig list naming a temporary host
file, with different font bytes available from custom `IO.DirFS`. The only
injected `DirFS` call was
for the configuration directory; the selected resource returned the host bytes
and a basename from `Path()`. Calling `SetFS` directly with the virtual font FS
returned the virtual bytes. This established the original bypass. Permanent
tests now live in [io_test.go](../locate/systemfont/io_test.go) and
[state_test.go](../locate/systemfont/state_test.go). The directory-route tests
use go-findfont's existing-path shortcut with controlled host files to exercise
result wrapping without relying on workstation-installed fonts.
The 2026-12-05 bare-filename cases in
[regression_test.go](../locate/systemfont/regression_test.go) also cover injected
virtual bytes and a missing virtual file despite a real host discovery candidate;
loading never switches to that host file.

Validation on 2026-12-04: the virtual-only, host-collision, missing-virtual and
unreadable-virtual regression cases fail against the original implementation
through a temporary Go overlay. They pass with the fix, as does the full offline
suite with the race detector:

```sh
go test -race ./... -skip '^TestResolveGoogleFont$' -count=1 -timeout=60s
```

The skipped test requires a live Google Fonts API key; Google fixture tests run.
Revalidated on 2026-12-05 with the same full offline race command, including the
permanent bare-filename source/provenance and catalog/cancellation regressions.

Required contract:

1. Construct the selected font's filesystem through the supplied IO for both
   existing lookup routes (fontconfig and directory fallback). For example, pass
   IO into `wrapDirFS` and use `io.DirFS(dir)` before `SetFS(fsys, basename)`.
   Keep `nil` normalization and system-IO behavior in both public entry points.
   The new saved macOS-catalog adapter must follow the same rule for its catalog
   and requested-family metadata reads, using the same filesystem source for
   selection and subsequent font loading.
2. `ReadFontData()` must read from that retained filesystem, including its
   `ReadFileFS` fast path where available. Do not reopen an OS path or silently
   fall back to a host file when reading from an injected filesystem fails.
   Filesystem errors must propagate; no absolute-path accessor is required.
   This also applies to candidate metadata reads: neither a catalog filename nor
   the optional local-path accessor may be used to bypass the retained source.
3. Keep the scope of injection explicit. This fix covers configured catalogs,
   the macOS adapter's targeted candidate reads and selected-font filesystems.
   Directory enumeration through `go-findfont` continues to use the host
   filesystem; only the filesystem attached to its selected result uses injected
   IO. There is no new virtual scanner contract or whole-directory metadata
   indexing requirement. Do not claim that this read fix virtualizes all lookup
   I/O or makes synchronous scans cancellable.

Acceptance fixtures, owned and tested in fontfind:

- Inject a virtual fontconfig list and font filesystem with no corresponding
  host font file. Lookup followed by `ReadFontData()` returns the virtual bytes.
- Where a host file and virtual file have the same catalog filename but different
  bytes, the injected bytes win. A missing/unreadable virtual font returns its
  read error even if a host file exists at that name.
- For the saved macOS catalog, give
  same-named host and virtual candidates different weight/slant metadata.
  Verify that strict selection uses the virtual metadata and that
  `ReadFontData()` uses the same source. Missing or unreadable
  virtual metadata must propagate its failure without consulting host bytes;
  unrelated families' files remain unopened.
- Exercise both `Find` and `FindLocalFont`, per-locator filesystem isolation,
  and repeated reads. Verify that retained resources keep the selected FS; test
  the shared wrapping path used by directory-lookup results as well.
- With nil/system IO, a controlled host fixture continues to return its file
  bytes. With custom IO, no local OS pathname is required or inferred. Keep
  directory-scan tests controlled separately from these filesystem-read tests.

TySE will use nil for ordinary installed-font lookup. Its byte-loading tests can
already use controlled providers returning resources initialized with `SetFS`;
the actual systemfont provider now also supports controlled font reads through
custom IO. TySE should not intercept font lists or reconstruct hidden roots to
work around the provider.

These handoffs do not require changing typography's retained-resource loading
API. Existing Google Fonts discovery and downloading remain module functionality;
their cache provenance is included in FONTFIND-02. Expanding network discovery,
redesigning download-cache coordination, font copying, TTC support and broader
PDF font capabilities remain outside this installed-font increment.
