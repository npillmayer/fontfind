package locate

import (
	"context"
	"errors"
	"fmt"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/fontregistry"
)

// StrictResolverPipeline accepts only verified exact matches and uses cache keys
// separate from legacy best-effort requests. Use a fresh registry when changing
// provider policy, just as with ResolverPipeline.
type StrictResolverPipeline struct {
	registry  FontRegistry
	resolvers []StrictFontLocator
}

// NewStrictResolverPipeline constructs an asynchronous exact-match resolver.
// Nil reg selects the global registry. Providers are tried in order, and cached
// fonts are accepted only when their MatchInfo verifies the requested attributes.
// Use a fresh registry when changing the provider configuration or order.
func NewStrictResolverPipeline(reg FontRegistry, resolvers ...StrictFontLocator) StrictResolverPipeline {
	if reg == nil {
		reg = fontregistry.GlobalRegistry()
	}
	return StrictResolverPipeline{registry: reg, resolvers: append([]StrictFontLocator(nil), resolvers...)}
}

// Resolve validates the request, checks the strict cache, then tries providers.
// A fallback never erases failure and is never cached as a strict success.
func (p StrictResolverPipeline) Resolve(ctx context.Context, request fontfind.Request) FontPromise {
	if ctx == nil {
		ctx = context.Background()
	}
	loader := &fontLoader{done: make(chan struct{})}
	go func() {
		loader.result = p.search(ctx, request)
		close(loader.done)
	}()
	return loader
}

func (p StrictResolverPipeline) search(ctx context.Context, r fontfind.Request) (result fontPlusErr) {
	if err := r.Validate(); err != nil {
		result.err = err
		return
	}
	if err := ctx.Err(); err != nil {
		result.err = err
		return
	}
	reg := p.registry
	if reg == nil {
		reg = fontregistry.GlobalRegistry()
	}
	key := fontregistry.StrictFontKey(r)
	cached, cacheErr := reg.GetFont(key)
	if err := ctx.Err(); err != nil {
		result.err = err
		return
	}
	if cacheErr == nil && cached.Match().IsExact(r) {
		result.font = cached
		return
	}
	var failures []error
	for _, resolve := range p.resolvers {
		if err := ctx.Err(); err != nil {
			result.err = errors.Join(append(failures, err)...)
			return
		}
		f, err := resolve(ctx, r)
		if canceled := ctx.Err(); canceled != nil {
			result.err = errors.Join(append(failures, err, canceled)...)
			return
		}
		if err == nil && f.Match().IsExact(r) {
			reg.StoreFont(key, f)
			result.font = f
			return
		}
		if err == nil {
			err = &fontfind.LookupError{Provider: f.Provenance().Provider, Op: "strict acceptance", Path: f.Path(), Err: fontfind.ErrUnverified}
		}
		failures = append(failures, err)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			result.err = errors.Join(failures...)
			return
		}
	}
	result.err = errors.Join(append([]error{fmt.Errorf("%w: %+v", fontfind.ErrNotFound, r)}, failures...)...)
	if f, err := reg.FallbackFont(); err == nil {
		info := f.Match()
		info.Requested, info.Quality = r, fontfind.MatchUnverified
		f.SetMatch(info)
		result.font = f
	} else {
		result.err = errors.Join(result.err, err)
	}
	return
}
