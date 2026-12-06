// Package fallbackfont supplies embedded Go fonts for explicit fallback use and
// legacy resolver chains. It requires no installed fonts or network access.
//
// Default returns the packaged regular font. Find and FindFallbackFont search
// filename, style and weight heuristically and return an error on a miss, allowing
// a resolver chain to continue. These resources have embedded provenance and no
// local OS path or verified strict match metadata.
package fallbackfont
