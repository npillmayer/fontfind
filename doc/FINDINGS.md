# Reliability and open questions

These contracts complement the [discovery and preparation design](tyse-font-discovery-and-instancing.md)
and the [strict matching and resource contracts](HANDOFFS.md). Open work is
listed separately from the behavior callers can rely on.

## Truthful outcomes

Discovering a resource, matching its attributes and reading its bytes are separate
outcomes. Unknown metadata stays unknown; requested attributes do not become
claims about the selected font. Strict acceptance and confidence-based matching
have different contracts.

A readable fallback may accompany a failed lookup. The error must survive, and
the fallback must not be cached as a successful match for that request. Explicit
access to a default font is a separate operation. Wrapped errors retain their
causes so callers can distinguish absence, ambiguity, unsupported data and IO
failure.

## Promise and resource lifetime

A promise retains one result for repeated and concurrent observers; waiting does
not consume it. Search cancellation and cancellation of an individual wait are
separate. See the [promise lifecycle](PROMISE-LIFECYCLE.md).

A resource identifies where bytes can be read. Neither a catalog snapshot nor a
local path guarantees that later reads return the same version. Consumers that
need stable bytes retain an obtained snapshot, or verify the content identity
appropriate to their workflow. Resources needed through layout and rendering
must remain available for that lifetime.

## Cache identity and policy isolation

A registry belongs to one provider and fallback policy: a cache hit bypasses the
provider chain. Changing provider order, configuration or fallback policy calls
for a fresh registry. Global convenience functions share a registry; clients with
incompatible policies use separate registries and pipelines.

Request keys are opaque. They preserve literal patterns and numeric style/weight
without conflating case, whitespace, dotted names or the reserved fallback entry.
Strict requests use a separate namespace and verify selected attributes on hits.
Keys do not encode the provider policy itself.

Persistent managed caching has a different identity model. Content-addressed
objects identify bytes; references identify a remote URL/version or a preparation
input and policy. Reusing an object, avoiding a download and reusing a prepared
result are distinct outcomes. See [managed caching](tyse-font-discovery-and-instancing.md#managed-caching-and-google-fonts).

## Provider state and shared services

Reusable locators own their initialization state, including initialization
failures. New locators reload configuration or retry that initialization;
one-shot lookups initialize independently. Configuration stays immutable while
in use. Shared custom IO and logging services must support concurrent callers.

Registry logging observes a consistent snapshot and invokes user callbacks
outside registry locks. Logging must not alter provider configuration or lookup
policy. Separate registries and locators do not isolate shared disk-cache paths
or all host filesystem operations.

## Cancellation boundaries

Context-aware HTTP requests and external commands can cooperate with
cancellation. Synchronous filesystem calls and host directory enumeration may
not be interruptible while running. A context-aware wrapper around a legacy
provider cannot promise more than its underlying IO supports.

Operations check cancellation before accepting work or publishing output at
their supported boundaries. Cancellation after publication does not undo a
completed output. Results must let callers distinguish a failed operation with
no publication from a completed publication followed by a cleanup or reporting
error.

## Read limits and publication

Checking the length after reading a whole resource does not bound allocation.
A bounded read must enforce its limit while reading, including inputs with
unknown or misleading sizes, and preserve read and resource-closure errors.

Limits on managed downloads or catalog input do not establish a general limit
for `ReadFontData`, uncached local obtaining or legacy Google downloads. Their
compatibility and default-limit policies need separate decisions.

Complete-file publication and download coordination solve different problems.
Publication prevents readers from observing partial destinations. Coordination
avoids redundant work for the same destination. A cache can publish safely while
still allowing concurrent duplicate downloads. Complete unreferenced objects
may survive a later failure; they are different from partial objects.

## Open work

- [ ] **Caller-controlled bounded reads.** Define a size-limit error and preserve
  existing `ReadFontData` behavior while offering bounded allocation. Cover exact
  limits, oversized input, unknown or misleading sizes, read errors and closure.
  Decide separately whether legacy Google catalog and download reads should
  have default limits.
- [ ] **Broader cancellable provider IO.** Extend context-aware behavior through
  legacy providers, HTTP requests and traversal/copy boundaries, with compatible
  adapters and explicit limits for operations that cannot be interrupted.
- [ ] **Complete-file publication for legacy downloads.** The legacy Google
  download cache needs publication that protects its final destination on copy,
  close or cancellation failure, including suitable injectable IO capabilities
  and cleanup semantics. Managed-cache objects already have complete-file
  publication; this gap concerns the separate legacy cache.
- [ ] **Same-destination download coordination.** Consider in-process
  coordination for managed and legacy cache misses, including independent
  caller cancellation. Keep deduplication separate from publication correctness.
- [ ] **Optional cross-process cache coordination.** Decide whether its benefits
  justify portable locking and stale-lock recovery. This is separate from the
  project collector's exclusive-writer contract.

Product extensions are listed under [future directions](tyse-font-discovery-and-instancing.md#future-directions).
Native exporter validation is tracked under [open platform validation](HANDOFFS.md#open-platform-validation).
