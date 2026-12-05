package locate_test

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/fontregistry"
	"github.com/npillmayer/fontfind/locate"
)

func verifiedResource(r fontfind.Request) fontfind.ScalableFont {
	f := fontfind.ScalableFont{Name: "Selected"}
	f.SetFSWithProvenance(fstest.MapFS{"face.ttf": &fstest.MapFile{Data: []byte("selected bytes")}}, "face.ttf", fontfind.Provenance{Provider: fontfind.ProviderFontconfig, Origin: "/catalog/face.ttf"})
	f.SetMatch(fontfind.MatchInfo{Requested: r, Actual: fontfind.Attributes{Family: r.Family, Weight: r.Weight, Slant: r.Slant}, Quality: fontfind.MatchExact, Evidence: fontfind.EvidenceFontconfig})
	return f
}

func TestStrictPipelineCacheIsolation(t *testing.T) {
	r := fontfind.Request{Family: "Selected", Weight: 400, Slant: fontfind.SlantUpright}
	reg := fontregistry.New()
	reg.StoreFont(fontregistry.NormalizeFontname(r.Family, 0, 0), fontfind.FallbackFont())
	calls := 0
	pipeline := locate.NewStrictResolverPipeline(reg, func(_ context.Context, r fontfind.Request) (fontfind.ScalableFont, error) {
		calls++
		return verifiedResource(r), nil
	})
	for range 2 {
		f, err := pipeline.Resolve(nil, r).Font()
		if err != nil || !f.Match().IsExact(r) || f.Provenance().Provider != fontfind.ProviderFontconfig {
			t.Fatalf("lost selected metadata: %+v, %v", f.Match(), err)
		}
		if data, err := f.ReadFontData(); err != nil || string(data) != "selected bytes" {
			t.Fatalf("cached bytes: %q, %v", data, err)
		}
		f.SetFS(fstest.MapFS{}, "replaced.ttf")
	}
	if calls != 1 {
		t.Fatalf("strict cache missed: calls=%d", calls)
	}
	for _, changed := range []fontfind.Request{{Family: r.Family, Weight: 400.01, Slant: r.Slant}, {Family: r.Family, Weight: 400, Slant: fontfind.SlantItalic}, {Family: r.Family + " ", Weight: 400, Slant: r.Slant}} {
		if fontregistry.StrictFontKey(changed) == fontregistry.StrictFontKey(r) {
			t.Fatal("numeric or literal request identity lost")
		}
	}
}

func TestStrictPipelineRejectsUnverifiedCacheAndProviders(t *testing.T) {
	r := fontfind.Request{Family: "Selected", Weight: 700, Slant: fontfind.SlantUpright}
	for _, bad := range []string{"unverified", "wrong weight", "wrong family", "wrong slant", "no evidence"} {
		t.Run(bad, func(t *testing.T) {
			f := verifiedResource(r)
			m := f.Match()
			switch bad {
			case "unverified":
				m.Quality = fontfind.MatchUnverified
			case "wrong weight":
				m.Actual.Weight = 400
			case "wrong family":
				m.Actual.Family = "Other"
			case "wrong slant":
				m.Actual.Slant = fontfind.SlantItalic
			case "no evidence":
				m.Evidence = ""
			}
			f.SetMatch(m)
			reg := fontregistry.New()
			reg.StoreFont(fontregistry.StrictFontKey(r), f)
			calls := 0
			p := locate.NewStrictResolverPipeline(reg, func(context.Context, fontfind.Request) (fontfind.ScalableFont, error) { calls++; return f, nil })
			for range 2 {
				got, err := p.Resolve(nil, r).Font()
				if !errors.Is(err, fontfind.ErrUnverified) || !errors.Is(err, fontfind.ErrNotFound) || got.Match().Quality != fontfind.MatchUnverified || got.Name != "Go-Regular.otf" {
					t.Fatalf("false strict success: %+v, %v", got.Match(), err)
				}
			}
			if calls != 2 {
				t.Fatal("unverified result accepted from cache")
			}
		})
	}
}

func TestPipelinesPreserveProviderFailures(t *testing.T) {
	r := fontfind.Request{Family: "Missing", Weight: 400, Slant: fontfind.SlantUpright}
	pathErr := &fs.PathError{Op: "open", Path: "fixture.ttf", Err: fs.ErrPermission}
	first := &fontfind.LookupError{Provider: fontfind.ProviderFontconfig, Op: "catalog", Path: "fontlist.txt", Err: pathErr}
	second := &fontfind.LookupError{Provider: fontfind.ProviderMacOS, Op: "font metadata", Path: "fixture.ttc", Err: fontfind.ErrUnsupported}
	for _, strict := range []bool{false, true} {
		reg := fontregistry.New()
		var promise locate.FontPromise
		if strict {
			p := locate.NewStrictResolverPipeline(reg,
				func(context.Context, fontfind.Request) (fontfind.ScalableFont, error) {
					return fontfind.NullFont, first
				},
				func(context.Context, fontfind.Request) (fontfind.ScalableFont, error) {
					return fontfind.FallbackFont(), second
				})
			promise = p.Resolve(nil, r)
		} else {
			p := locate.NewResolverPipeline(reg,
				func(context.Context, fontfind.Descriptor) (fontfind.ScalableFont, error) {
					return fontfind.NullFont, first
				},
				func(context.Context, fontfind.Descriptor) (fontfind.ScalableFont, error) {
					return fontfind.FallbackFont(), second
				})
			promise = p.Resolve(nil, fontfind.Descriptor{Pattern: r.Family})
		}
		f, err := promise.Font()
		if !errors.Is(err, fs.ErrPermission) || !errors.Is(err, fontfind.ErrUnsupported) || !errors.Is(err, fontfind.ErrNotFound) || f.Name != "Go-Regular.otf" || f.Match().Quality != fontfind.MatchUnverified {
			t.Fatalf("lost failures: strict=%v, %+v, %v", strict, f.Match(), err)
		}
		var detail *fontfind.LookupError
		var pe *fs.PathError
		if !errors.As(err, &detail) || detail != first || !errors.As(err, &pe) || pe != pathErr {
			t.Fatalf("error chain not preserved: %v", err)
		}
		if _, cacheErr := reg.GetFont(fontregistry.StrictFontKey(r)); cacheErr == nil {
			t.Fatal("fallback cached as success")
		}
	}
}

func TestStrictPipelineCancellationAndValidation(t *testing.T) {
	r := fontfind.Request{Family: "Requested", Weight: 400, Slant: fontfind.SlantUpright}
	for _, cancelAfterReturn := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		p := locate.NewStrictResolverPipeline(fontregistry.New(), func(context.Context, fontfind.Request) (fontfind.ScalableFont, error) {
			if cancelAfterReturn {
				cancel()
				return verifiedResource(r), nil
			}
			return fontfind.NullFont, &fontfind.LookupError{Provider: fontfind.ProviderMacOS, Err: context.Canceled}
		}, func(context.Context, fontfind.Request) (fontfind.ScalableFont, error) {
			calls++
			return verifiedResource(r), nil
		})
		f, err := p.Resolve(ctx, r).Font()
		cancel()
		if !errors.Is(err, context.Canceled) || calls != 0 || f.Match().Quality == fontfind.MatchExact {
			t.Fatalf("cancellation became success: %+v, %v", f.Match(), err)
		}
	}
	called := false
	p := locate.NewStrictResolverPipeline(fontregistry.New(), func(context.Context, fontfind.Request) (fontfind.ScalableFont, error) {
		called = true
		return verifiedResource(r), nil
	})
	for _, invalid := range []fontfind.Request{{}, {Family: "X", Weight: 0, Slant: r.Slant}, {Family: "X", Weight: 1001, Slant: r.Slant}, {Family: "X", Weight: math.NaN(), Slant: r.Slant}, {Family: "X", Weight: 400, Slant: fontfind.SlantUnknown}} {
		_, err := p.Resolve(nil, invalid).Font()
		if !errors.Is(err, fontfind.ErrInvalidRequest) || called {
			t.Fatalf("invalid request reached provider: %v", err)
		}
	}
}

type cancelOnGetRegistry struct {
	*fontregistry.Registry
	cancel context.CancelFunc
}

func (r *cancelOnGetRegistry) GetFont(key string) (fontfind.ScalableFont, error) {
	f, err := r.Registry.GetFont(key)
	r.cancel()
	return f, err
}

func TestStrictPipelineCancellationDuringCacheLookup(t *testing.T) {
	r := fontfind.Request{Family: "Requested", Weight: 400, Slant: fontfind.SlantUpright}
	for _, hit := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		reg := &cancelOnGetRegistry{fontregistry.New(), cancel}
		if hit {
			reg.StoreFont(fontregistry.StrictFontKey(r), verifiedResource(r))
		}
		calls := 0
		p := locate.NewStrictResolverPipeline(reg, func(context.Context, fontfind.Request) (fontfind.ScalableFont, error) {
			calls++
			return verifiedResource(r), nil
		})
		f, err := p.Resolve(ctx, r).Font()
		cancel()
		if !errors.Is(err, context.Canceled) || calls != 0 || f.Match().IsExact(r) || f.Path() != "" {
			t.Fatalf("cache hit=%v: canceled lookup returned %+v, %v; provider calls=%d", hit, f.Match(), err, calls)
		}
		if cached, err := reg.Registry.GetFont(fontregistry.StrictFontKey(r)); hit && (err != nil || !cached.Match().IsExact(r)) || !hit && err == nil {
			t.Fatalf("canceled lookup changed cache: %+v, %v", cached.Match(), err)
		}
	}
}
