# Discovery and resource contracts

The FONTFIND identifiers name contract areas: verified installed-font matching,
resource identity and selected-font IO. They are independent of development order.

For TySE, discovery belongs to Hugo or user-driven preparation. TySE consumes the
collected files and their path-based mapping. General byte-based clients can load
retained resources without OS paths. See [project font collection](tyse-font-discovery-and-instancing.md#project-font-collection).

## FONTFIND-01: verified installed-font matches

### Selection and metadata authority

Strict requests carry a literal family, a finite numeric OpenType/CSS weight in
1..1000, including fractions, and an explicit slant. Results separate requested
attributes from actual attributes, quality and metadata evidence. Empty actual
family, zero weight and empty slant mean unknown. Display labels are derived from
numeric weight without replacing it.

Family comparison normalizes Unicode NFC, whitespace and Unicode simple case
folding while preserving words and punctuation. Strict matching requires the
literal family and exact numeric weight/slant; it does not choose a nearest
weight, a substring family or a default face.

| Catalog | Metadata authority |
| --- | --- |
| Fontconfig | Trusted family, numeric weight/slant and explicit support facts. Legacy style-only rows are unverified. |
| macOS `system_profiler` | Enabled, valid family/file records; numeric weight/slant come from targeted reads of the requested family's files. |
| Windows PowerShell/WPF | Cataloged family aliases, numeric weight/slant and explicit support facts. |

Discovery does not require opening every installed font to build a metadata
index. Complete fontconfig or Windows metadata is not reparsed for corroboration.
macOS reads use the retained IO source and leave unrelated families unopened.
Fontconfig weights are converted to the OpenType/CSS scale while preserving
fractions. Localized style labels are not numeric metadata. Older OS/2 sloped-face flags
that cannot distinguish italic from oblique cannot establish a strict slant.
Catalogs are snapshots, not freshness guarantees.

### Catalog precedence and ambiguity

Default installed-font discovery considers fontconfig, then macOS, then Windows.
It advances only when a catalog is absent. A present malformed, empty or
nonmatching catalog remains authoritative; none of those outcomes starts an
exporter or enables directory fallback.

Identical records can collapse. Conflicting metadata for one resource, or
multiple distinct best matches, is ambiguous. Registry scope, version labels,
export order and incidental file order do not choose a winner. Paths are not
silently canonicalized to conceal distinct catalog entries.

Strict selection accepts supported standalone static fonts. Collections,
variable fonts, unsupported formats, unreadable candidates and unresolved
metadata in the requested family remain failures, including when a usable
candidate exists beside them. Collection extraction and variable instancing
belong to a separate opt-in workflow. A `HIGH` confidence result there does not
constitute strict acceptance.

### Best effort, fallbacks and caches

Legacy best-effort lookup may use approximate patterns or nearby variants, but
reports actual metadata and quality rather than echoing the request. It can skip
unsupported candidates when a unique usable result exists; if selection fails,
the unsupported causes remain available in the error.

Directory scanning is a host-based filename search used when catalogs are absent
or the legacy application key is empty. Its results are unverified,
even when filenames resemble exact requests. It does not provide strict matches
or a file-derived metadata index.

A fallback with a lookup error remains unsuccessful. Strict pipelines have
separate cache keys and verify strict attributes on hits; best-effort or fallback
entries cannot satisfy them accidentally. Registry reuse is scoped to one
provider/fallback policy.

### Windows catalog design

Windows catalog generation is an explicit PowerShell operation using WPF's
physical-font metadata. The module stays pure Go, without cgo, a custom native
helper, inline compiled C# or P/Invoke. Embedded scripts let applications distribute
the exporter without a source checkout. Writing scripts and executing them are
separate capabilities. The bundle is written without overwriting existing target
entries, including identical copies or symlinks. Failure removes files created by
that call where possible and reports cleanup errors; unrelated files are retained.
The destination must not be modified concurrently.

The registry supplies an inventory of system and user registrations. Each
registered file is inspected independently so general WPF enumeration cannot hide
duplicate registrations. Registry display labels are retained as provenance;
family aliases, numeric weight and slant come from font metadata. Localized
aliases are preserved.

Registered basenames resolve against the appropriate system or user font
directory. Absolute drive and UNC paths retain their meaning. Relative paths
must not be guessed from the current directory; device paths, drive-relative
paths and traversal outside the registered location are invalid. Parsing a
Windows path on another OS does not establish a local OS path.

The catalog envelope carries `Version`, `Complete` and `Fonts`. Version 1 records
separate these facts:

| Area | Fields |
| --- | --- |
| Registration and location | `Name`, `RegistryValue`, `File`, `Scope` |
| Physical metadata | `FamilyNames`, `Weight`, `Slant` |
| Support | `Status`, `Reason`, `Format`, `FaceIndex`, `FaceCount`, `Variable` |

Missing support facts remain unknown; they do not become zero or false defaults.
WPF metadata alone does not prove that the module supports the font. Container
and variation facts must be explicit, including records for unsupported fonts.
Collections retain face identity so preparation can consider them separately;
strict selection never assumes face zero.

Strict results report the matching family alias. Registration scope is
provenance, not a preference for resolving duplicates. Family-associated
unsupported records must not disappear merely because a supported record exists.

Missing optional registry keys are harmless. Other registry failures,
unreadable files or failures to associate unsupported data with a family prevent
a complete export. Failed export preserves the previous catalog. Stable UTF-8
JSON uses arrays even for single records; readers accept an optional leading
UTF-8 BOM.

Ordinary lookup never runs PowerShell, scans the registry or refreshes a catalog.
See [catalog lifecycle](tyse-font-discovery-and-instancing.md#catalog-lifecycle)
for publication rules and the [systemfont guide](../locate/systemfont/README.md)
for exporter usage.

## FONTFIND-02: resource origin and local path access

A resource's identity separates discovery from storage:

| Property | Meaning |
| --- | --- |
| `Path()` | Name relative to the retained filesystem. |
| Provider | How the resource was discovered. |
| Source | Where its bytes are stored. |
| Origin | Selected catalog, file or remote identity supplied by the provider. |
| Registration scope | System/user provenance where available. |
| `LocalPath()` | Optional absolute OS path explicitly supplied by the retained filesystem. |

The local path, when known, refers to the same resource that byte loading uses.
It is not inferred from a basename, catalog label, origin string, cache directory
or an arbitrary `fs.FS`. Virtual and opaque filesystems omit it unless they
explicitly supply the mapping. Metadata getters do not probe files, download data
or materialize resources.

Known local roots are anchored without discarding meaningful symlink traversal.
A path is not a content-version lock or a lifetime guarantee. Callers that need
physical alias checks or stable contents must perform the appropriate identity
checks or retain bytes.

Rebinding a font to another resource clears prior provenance and match claims.
Registry hits and promises retain the selected resource's provenance rather than
reconstructing it from the request.

Google Fonts keeps its discovery provenance after downloading. An OS-backed
cache can expose the actual cached file's local path, including subsequent file
and registry hits. A virtual legacy cache cannot acquire an OS path from its
configured directory string. Getters do not initiate a download.

Obtaining produces an independent byte snapshot. Preparation distinguishes the
original source from the concrete prepared resource, and managed caching exposes
the managed copy as its own resource. Export and project collection explicitly
materialize bytes; they do not change the original resource's provenance.

Consumers can use confirmed local paths to protect inputs against output aliases.
They cannot infer that protection for opaque virtual sources by guessing a host
path. Retention and hashing remain separate from path reporting.

## FONTFIND-03: honor IO for selected-font filesystems

Saved catalog reads, targeted font metadata reads and subsequent selected-font
reads use the supplied IO. Selected resources retain that filesystem, including
its direct file-reading capabilities. Nil IO uses the OS.

The injected source is authoritative. A same-named host file must not override
virtual data, and a virtual read error must not trigger host fallback. Neither
origin strings nor optional local paths authorize reopening through the OS.
Metadata and byte loading use the same source.

Directory enumeration remains host-based through the directory scanner. The
selected result is then bound to the supplied filesystem. This boundary does not
promise virtual directory enumeration or interruptible host scans.

Explicit host output operations, such as catalog publication, caching and export,
have their own contracts. They do not change where selected-font reads occur.
Custom IO shared by concurrent clients must support concurrent use; retaining
its filesystem does not guarantee that its bytes are immutable.

## Open platform validation

- [ ] Validate the exporter on native Windows with PowerShell 5.1 and the intended
  .NET/WPF runtime combinations. Portable catalog handling does not establish
  that native execution works on every supported Windows configuration.
- [ ] Exercise system/user locations, Unicode aliases, duplicate registrations,
  unavailable WPF and failed refresh using controlled inventories. Avoid
  assumptions about installed Arial files, registry mutation and compiled helpers.

Cross-cutting IO and cache questions are kept in [open work](FINDINGS.md#open-work).
Broader discovery and preparation ideas are kept in [future directions](tyse-font-discovery-and-instancing.md#future-directions).
