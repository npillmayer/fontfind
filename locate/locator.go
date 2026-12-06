/*
Package locate defines resolver function types and async font resolution helpers.

NewResolverPipeline combines legacy best-effort providers with a registry.
NewStrictResolverPipeline accepts only verified exact matches for fontfind.Request.
Both return a FontPromise whose result can be awaited repeatedly or concurrently.
The search context controls provider work; FontWithContext cancels only its wait.

An unsuccessful search can return a readable fallback together with an error.
Always check that error before treating the returned font as a successful match.
Use a fresh registry when provider policy changes, since cache hits bypass the
provider chain. ResolveFontLoc and ResolveFontLocWithContext use the shared global
registry; explicit pipelines accept an application-owned registry.
*/
package locate

import (
	"context"

	"github.com/npillmayer/fontfind"
)

// FontLocator resolves a scalable font for a descriptor.
type FontLocator func(fontfind.Descriptor) (fontfind.ScalableFont, error)

// FontLocatorWithContext is a context-aware variant of FontLocator.
// Implementations should respect cancellation/deadlines of ctx if possible.
type FontLocatorWithContext func(context.Context, fontfind.Descriptor) (fontfind.ScalableFont, error)

// StrictFontLocator resolves a literal family and numeric weight/slant request.
// Success requires verified exact selected attributes. Errors may accompany a
// usable fallback, whose Match information must remain truthful.
type StrictFontLocator func(context.Context, fontfind.Request) (fontfind.ScalableFont, error)
