package googlefont

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/internal/fontcache"
)

// FetchCatalog explicitly fetches the default static TTF Developer API catalog.
// The caller supplies the API key; this function never consults the environment
// or downloads font bytes. A nil client uses a two-minute HTTP timeout. Saved
// catalog reads and cached font downloads do not require an API key.
func FetchCatalog(ctx context.Context, apiKey string, client *http.Client) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("%w: Google Fonts API key required for catalog refresh", fontfind.ErrInvalidRequest)
	}
	u := defaultGoogleFontsAPI + url.Values{"key": {apiKey}, "sort": {"alpha"}}.Encode()
	data, err := fetch(ctx, u, client, 32<<20, true)
	if err != nil {
		return nil, err
	}
	if _, err := ValidateCatalog(data); err != nil {
		return nil, err
	}
	return data, ctx.Err()
}

// DownloadOptions makes network access explicit. AllowDownload=false can still
// obtain an existing managed cache entry, with integrity and static-font checks.
// Client is optional; custom transports support controlled tests. No download
// failures, corrupt cache entries or unsupported bytes fall back to another font.
type DownloadOptions struct {
	AllowDownload bool
	Client        *http.Client
}

// Obtain resolves a remote Google catalog selection into a managed static font.
// The cache identity includes the selected URL and catalog version (encoded in
// Path), rather than family/style alone. Hits do no network IO. Misses require
// AllowDownload; the downloaded bytes are validated before either object or
// reference is published. There is no expiry or implicit catalog refresh.
// Concurrent misses may download twice, but never publish partial cache files.
func Obtain(ctx context.Context, source fontfind.ScalableFont, cache *fontfind.Cache, options DownloadOptions) (fontfind.CacheResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	fail := func(err error) (fontfind.CacheResult, error) {
		return fontfind.CacheResult{}, &fontfind.LookupError{Provider: fontfind.ProviderGoogleFonts, Op: "obtain", Path: source.Path(), Err: err}
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	p := source.Provenance()
	if p.Provider != fontfind.ProviderGoogleFonts || p.Source != fontfind.SourceRemote || !fs.ValidPath(source.Path()) || cache.Directory() == "" {
		return fail(fmt.Errorf("%w: remote Google selection and initialized cache required", fontfind.ErrInvalidRequest))
	}
	u, err := fontURL(p.Origin)
	if err != nil {
		return fail(fmt.Errorf("%w: %v", fontfind.ErrInvalidRequest, err))
	}
	identity := "google-v1\x00" + source.Path() + "\x00" + u.String()
	root, err := filepath.EvalSymlinks(cache.Directory())
	var data []byte
	if err == nil {
		data, _, err = fontcache.Lookup(root, identity)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fail(err)
	}
	miss := err != nil
	if miss {
		if !options.AllowDownload {
			return fail(ErrDownloadRequired)
		}
		data, err = fetch(ctx, u.String(), options.Client, fontcache.MaxFontBytes, false)
		if err != nil {
			return fail(err)
		}
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	// Retain the selected URL and family; never reinterpret byte metadata as
	// catalog evidence. Ordinary Obtain performs the existing static checks.
	font := source
	font.SetFSWithProvenance(snapshotFS{data: data, name: source.Path()}, source.Path(), p)
	snapshot, err := fontfind.Obtain(ctx, font)
	if err != nil {
		return fail(err)
	}
	result, err := cache.Store(ctx, snapshot)
	if err != nil {
		return fail(err)
	}
	if miss {
		root, err = filepath.EvalSymlinks(cache.Directory())
		if err == nil {
			err = fontcache.Remember(ctx, root, identity, data)
		}
		if err != nil {
			return fail(err)
		}
	}
	return result, nil
}

type snapshotFS struct {
	data []byte
	name string
}

func (s snapshotFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
}
func (s snapshotFS) ReadFile(name string) ([]byte, error) {
	if name != s.name {
		return nil, fs.ErrNotExist
	}
	return s.data, nil
}

func fetch(ctx context.Context, target string, supplied *http.Client, limit int64, catalog bool) ([]byte, error) {
	client := http.Client{Timeout: 2 * time.Minute}
	if supplied != nil {
		client = *supplied
	}
	priorRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if catalog {
			if req.URL.Scheme != "https" || req.URL.Host != "www.googleapis.com" || req.URL.Path != "/webfonts/v1/webfonts" || req.URL.User != nil {
				return errors.New("Google catalog redirect outside API endpoint")
			}
		} else if u, err := fontURL(req.URL.String()); err != nil || u.Scheme != req.URL.Scheme {
			return errors.New("Google font redirect outside HTTPS font host")
		}
		if priorRedirect != nil {
			return priorRedirect(req, via)
		}
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		// net/http URL errors include the API key. Keep their cause without URL.
		var urlErr *url.Error
		for errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("Google request failed: %w", errors.Join(err, ctx.Err()))
	}
	if resp == nil || resp.Body == nil {
		return nil, errors.New("Google request returned no body")
	}
	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("Google request returned HTTP %d", resp.StatusCode)
		return nil, errors.Join(err, resp.Body.Close(), ctx.Err())
	}
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err := errors.Join(readErr, resp.Body.Close(), ctx.Err()); err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("Google response exceeds %d bytes", limit)
	}
	return data, nil
}
