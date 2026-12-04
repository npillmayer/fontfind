# locate

## Purpose

`locate` orchestrates font resolution across one or more providers.

It exposes async resolution primitives and a context-aware variant for cancellation/deadline control.

A promise retains one search result: repeated and concurrent awaits return the
same font and error. Completion does not require a waiter. `FontWithContext(ctx)`
cancels only that wait; other waiters and the search can continue. An observed
completed result takes precedence over wait cancellation, and a nil wait context
means `context.Background()`.

The context passed to `Resolve` or `ResolveFontLocWithContext` controls the search.
Resolvers must honor that context to interrupt work; adapting a legacy locator
does not make its I/O cancellable.

## API

- `type FontLocator`
- `type FontLocatorWithContext`
- `type StrictFontLocator`
- `type FontPromise`
- `type FontRegistry`
- `type ResolverPipeline`
- `ResolveFontLoc(desc, resolvers...) FontPromise`
- `ResolveFontLocWithContext(ctx, desc, resolvers...) FontPromise`
- `NewResolverPipeline(reg, resolvers...) ResolverPipeline`
- `(ResolverPipeline).Resolve(ctx, desc) FontPromise`
- `NewStrictResolverPipeline(reg, resolvers...) StrictResolverPipeline`
- `(StrictResolverPipeline).Resolve(ctx, request) FontPromise`

Resolution flow:

1. Try registry cache.
2. Try resolvers in order.
3. Cache successful result.
4. Return fallback font with error when unresolved.

`ResolveFontLoc*` uses the global registry. Use `ResolverPipeline` when clients need their own registry instance.

Reuse a registry only while the resolution policy remains compatible: cache hits
bypass the provider chain. For a change of provider order, provider configuration,
or fallback policy, construct a new `fontregistry.New()` and pass it to the new
pipeline. Request keys preserve exact patterns and numeric style/weight, but do
not encode policy identity. The global convenience functions share this same
cache limitation.

Strict pipelines take `fontfind.Request` (literal family, OpenType/CSS weight
1..1000 and explicit slant). They accept only results whose `Match().IsExact`
validates the selected attributes. Strict cache keys are separate from legacy
descriptor keys, and unverified or mismatched cached results are rejected.
`systemfont.FindStrict` supplies a strict saved-catalog locator. See
[systemfont](systemfont/ReadMe.md) for export and matching policy.

Both pipelines preserve wrapped provider failures on unsuccessful resolution.
Use `errors.Is`/`errors.As` for lookup, filesystem and cancellation causes.
Fallback fonts remain accompanied by failure and unverified match quality;
they are never cached as successful strict matches. Cancellation prevents
continuing to another provider as if the canceled search were a normal miss.

## Example Applications

### 1. Resolve through a resolver chain

```go
promise := locate.ResolveFontLoc(desc, systemResolver, googleResolver, fallbackResolver)
sf, err := promise.Font()
```

For clients who need their own registry instance, create a custom pipeline:

```go
registry := fontregistry.New() // implements locate.FontRegistry
pipeline := locate.NewResolverPipeline(registry,
	systemResolver,
	googleResolver,
	fallbackResolver)
sf, err := pipeline.Resolve(context.Background(), desc).Font()
```

### 2. Context-aware waiting

```go
ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
defer cancel()

promise := locate.ResolveFontLocWithContext(ctx, desc, ctxResolver)
sf, err := promise.FontWithContext(ctx)
```

### 3. Custom registry pipeline

```go
reg := newClientRegistry() // implements locate.FontRegistry
pipeline := locate.NewResolverPipeline(reg, ctxResolver)
sf, err := pipeline.Resolve(context.Background(), desc).Font()
```
