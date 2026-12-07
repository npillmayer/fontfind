# Promise lifecycle

A font promise represents one asynchronous search. It retains the completed
font/error pair so that awaiting a result observes it without consuming it.

## States and completion

A promise is either pending or completed. Completion is irreversible. Every
observer of a completed promise receives the same font/error pair, whether the
search succeeded, failed, returned a fallback with an error, or was canceled.
Repeated and concurrent awaits are supported.

The search owns completion. It must be able to finish even if nobody awaits its
result, or if all current waiters have left. Completion notifies observers; the
result belongs to the promise rather than to any one waiter.

Retaining a result preserves the selected resource and its provenance. It does
not freeze the contents of a mutable file. Obtaining an owned byte snapshot is a
separate operation.

## Search and wait cancellation

| Context | Scope |
| --- | --- |
| Search context supplied to `Resolve` | Controls the search and is passed to cooperating resolvers. |
| Wait context supplied to `FontWithContext` | Controls only that caller's wait. |

Canceling a wait returns `NullFont` and the wait context's error. It does not
cancel the search, affect other waiters, consume the result, or prevent a later
await. A nil search or wait context has background-context semantics.

Search cancellation is cooperative. A provider can stop at supported boundaries,
but adapting a legacy provider does not make its underlying IO interruptible.
An uncooperative provider can keep a search pending after its context is canceled.
See [cancellation boundaries](FINDINGS.md#cancellation-boundaries).

## Completion and cancellation arriving together

An observed completed result takes precedence over wait cancellation. If
cancellation wakes a pending waiter, completion is checked again before returning
the wait error. Completion after that check is still a concurrent event; the
contract does not impose a total order on those events.

This policy lets callers retrieve an available result with an already canceled
wait context, without allowing one canceled waiter to erase it for others.

## Result meaning

A readable fallback and an unsuccessful lookup can coexist in the retained
font/error pair. Awaiting does not turn a fallback into a successful match or
change cache acceptance. Provider ordering, matching and fallback policy belong
to the resolver, outside the promise lifecycle.

See the [locate usage guide](../locate/README.md) for API examples.
