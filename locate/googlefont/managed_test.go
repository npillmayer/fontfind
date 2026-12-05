package googlefont

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
	"golang.org/x/image/font/gofont/goregular"
)

type managedTransport func(*http.Request) (*http.Response, error)

func (f managedTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func managedResponse(data []byte) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), Header: make(http.Header)}
}
func managedCatalog(version string) []byte {
	data, _ := json.Marshal(map[string]any{"items": []catalogFamily{{Family: "Example Neue", Version: version, Category: "sans-serif", Variants: []string{"regular", "600italic"}, Files: map[string]string{"regular": "http://fonts.gstatic.com/s/example/regular.ttf", "600italic": "https://fonts.gstatic.com/s/example/semi.ttf"}}}})
	return data
}
func managedRequest() matching.Request {
	return matching.Request{Families: []matching.FamilyPreference{{Name: "Example"}}, Weights: []matching.WeightPreference{{Value: 400}}}
}
func managedSelection(t *testing.T, data []byte) fontfind.ScalableFont {
	t.Helper()
	entries, err := CatalogEntries(nil, data, managedRequest(), nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := matching.Match(nil, managedRequest(), entries)
	if err != nil || result.Confidence != matching.Moderate {
		t.Fatalf("match: %+v, %v", result, err)
	}
	return result.Font
}

func TestSavedGoogleCatalogMetadataAndScopedRejection(t *testing.T) {
	data := managedCatalog("v1")
	entries, err := CatalogEntries(nil, data, managedRequest(), nil)
	if err != nil || len(entries) != 2 || entries[1].Actual.Weight != 600 || entries[1].Actual.Slant != fontfind.SlantItalic {
		t.Fatalf("metadata: %+v, %v", entries, err)
	}
	font := managedSelection(t, data)
	if _, ok := font.LocalPath(); ok {
		t.Fatal("remote catalog inferred local path")
	}
	if font.Provenance().Source != fontfind.SourceRemote || !fs.ValidPath(font.Path()) {
		t.Fatal("wrong remote resource", font.Provenance())
	}
	if _, err := font.ReadFontData(); !errors.Is(err, ErrDownloadRequired) {
		t.Fatal("remote resource implicitly downloaded", err)
	}
	generic := matching.Request{Families: []matching.FamilyPreference{{Name: "sans-serif"}}}
	got, err := matching.Match(nil, generic, entries)
	if err != nil || got.Confidence != matching.High {
		t.Fatalf("category: %+v, %v", got, err)
	}
	unknown := bytes.ReplaceAll(data, []byte(`"sans-serif"`), []byte(`"display"`))
	unknownEntries, err := CatalogEntries(nil, unknown, generic, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err = matching.Match(nil, generic, unknownEntries)
	if err != nil || got.Confidence != matching.Low {
		t.Fatal("display category invented generic membership", got, err)
	}
	overridden, err := CatalogEntries(nil, unknown, generic, map[string][]string{"Example Neue": {"sans serif"}})
	if err != nil {
		t.Fatal(err)
	}
	got, err = matching.Match(nil, generic, overridden)
	if err != nil || got.Confidence != matching.High {
		t.Fatal("explicit generic override", got, err)
	}
	if _, err := CatalogEntries(nil, []byte(`{"items":[]}`), generic, map[string][]string{"Example": nil}); !errors.Is(err, fontfind.ErrInvalidRequest) {
		t.Fatal("empty catalog hid invalid options", err)
	}
	for _, change := range []string{"axes", "woff2", "variant"} {
		var catalog struct {
			Items []catalogFamily `json:"items"`
		}
		_ = json.Unmarshal(data, &catalog)
		switch change {
		case "axes":
			catalog.Items[0].Axes = []json.RawMessage{json.RawMessage(`{"tag":"wght","start":100,"end":900}`)}
		case "woff2":
			catalog.Items[0].Files["600italic"] = "https://fonts.gstatic.com/s/example/semi.woff2"
		case "variant":
			catalog.Items[0].Variants[1] = "unknown"
			delete(catalog.Items[0].Files, "600italic")
			catalog.Items[0].Files["unknown"] = "https://fonts.gstatic.com/s/example/unknown.ttf"
		}
		bad, _ := json.Marshal(catalog)
		if n, err := ValidateCatalog(bad); err != nil || n != 2 {
			t.Fatalf("unsupported catalog could not be saved: %d %v", n, err)
		}
		if _, err := CatalogEntries(nil, bad, managedRequest(), nil); !errors.Is(err, fontfind.ErrUnsupported) {
			t.Fatalf("unsupported sibling hidden (%s): %v", change, err)
		}
		unrelated := matching.Request{Families: []matching.FamilyPreference{{Name: "Unrelated"}}}
		if rows, err := CatalogEntries(nil, bad, unrelated, nil); err != nil || len(rows) != 0 {
			t.Fatal("inspected unrelated family", err)
		}
	}
	for _, data := range [][]byte{[]byte(`{}`), []byte(`{"items":null}`), []byte(`{"items":[]} {}`), bytes.ReplaceAll(managedCatalog("v1"), []byte("fonts.gstatic.com"), []byte("attacker.test"))} {
		if _, err := ValidateCatalog(data); !errors.Is(err, fontfind.ErrInvalidCatalog) {
			t.Fatalf("invalid catalog accepted: %s %v", data, err)
		}
	}
	if n, err := ValidateCatalog([]byte(`{"items":[]}`)); err != nil || n != 0 {
		t.Fatal("empty catalog", err)
	}
}

func TestGoogleManagedDownloadOfflineReuseAndVersionIdentity(t *testing.T) {
	cache, _ := fontfind.NewCache(fontfind.CacheOptions{Directory: filepath.Join(t.TempDir(), "cache")})
	font := managedSelection(t, managedCatalog("v1"))
	var calls atomic.Int32
	client := &http.Client{Transport: managedTransport(func(r *http.Request) (*http.Response, error) {
		calls.Add(1)
		if r.URL.String() != "https://fonts.gstatic.com/s/example/regular.ttf" {
			t.Fatalf("wrong variant or insecure download: %s", r.URL)
		}
		return managedResponse(goregular.TTF), nil
	})}
	if _, err := Obtain(nil, font, cache, DownloadOptions{Client: client}); !errors.Is(err, ErrDownloadRequired) || calls.Load() != 0 {
		t.Fatal("cache miss downloaded without permission", err)
	}
	if _, err := os.Stat(cache.Directory()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("offline miss wrote cache")
	}
	first, err := Obtain(nil, font, cache, DownloadOptions{AllowDownload: true, Client: client})
	if err != nil || first.Hit || calls.Load() != 1 {
		t.Fatalf("download: %+v, %v", first, err)
	}
	for range 2 {
		got, err := Obtain(nil, font, cache, DownloadOptions{Client: client})
		if err != nil || !got.Hit || got.Path != first.Path || calls.Load() != 1 || !bytes.Equal(got.Font.Bytes(), goregular.TTF) {
			t.Fatalf("offline reuse: %+v, %v", got, err)
		}
		f := got.Font.Source()
		local, ok := f.LocalPath()
		if !ok || local != got.Path || f.Provenance().Source != fontfind.SourceDownloadCache || f.Provenance().Origin != font.Provenance().Origin {
			t.Fatal("lost download provenance")
		}
	}
	changed := managedSelection(t, managedCatalog("v2"))
	if _, err := Obtain(nil, changed, cache, DownloadOptions{Client: client}); !errors.Is(err, ErrDownloadRequired) {
		t.Fatal("stale version reused", err)
	}
	if _, err := Obtain(nil, changed, cache, DownloadOptions{AllowDownload: true, Client: client}); err != nil || calls.Load() != 2 {
		t.Fatal("new version was not fetched", err)
	}
	if err := os.WriteFile(first.Path, []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Obtain(nil, font, cache, DownloadOptions{AllowDownload: true, Client: client}); !errors.Is(err, fontfind.ErrInvalidCache) || calls.Load() != 2 {
		t.Fatal("corruption retried download", err)
	}
}

type brokenBody struct {
	io.Reader
	readErr, closeErr error
}

func (b brokenBody) Read(p []byte) (int, error) {
	if b.readErr != nil {
		return 0, b.readErr
	}
	return b.Reader.Read(p)
}
func (b brokenBody) Close() error { return b.closeErr }

func TestGoogleDownloadFailuresLeaveNoPublishedFonts(t *testing.T) {
	font := managedSelection(t, managedCatalog("v1"))
	for _, mode := range []string{"status", "read", "close", "collection", "invalid", "variable", "cancel", "transport"} {
		t.Run(mode, func(t *testing.T) {
			cache, _ := fontfind.NewCache(fontfind.CacheOptions{Directory: filepath.Join(t.TempDir(), "cache")})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			broken := errors.New("controlled HTTP failure")
			client := &http.Client{Transport: managedTransport(func(r *http.Request) (*http.Response, error) {
				resp := managedResponse(goregular.TTF)
				switch mode {
				case "status":
					resp.StatusCode = 503
				case "read":
					resp.Body = brokenBody{readErr: broken}
				case "close":
					resp.Body = brokenBody{Reader: bytes.NewReader(goregular.TTF), closeErr: broken}
				case "collection":
					resp = managedResponse([]byte("ttcf collection"))
				case "invalid":
					resp = managedResponse([]byte{0, 1, 0, 0})
				case "variable":
					data := bytes.Clone(goregular.TTF)
					copy(data[12:16], "fvar")
					resp = managedResponse(data)
				case "cancel":
					cancel()
				case "transport":
					return nil, broken
				}
				return resp, nil
			})}
			result, err := Obtain(ctx, font, cache, DownloadOptions{AllowDownload: true, Client: client})
			if err == nil || result.Font != nil {
				t.Fatal("failed bytes accepted")
			}
			if mode == "read" || mode == "close" || mode == "transport" {
				if !errors.Is(err, broken) {
					t.Fatal("lost cause", err)
				}
			}
			if _, err := os.Stat(cache.Directory()); !errors.Is(err, fs.ErrNotExist) {
				t.Fatal("failed download published cache")
			}
		})
	}
}

func TestGoogleFetchCatalogAndHTTPPolicy(t *testing.T) {
	const key = "controlled-secret"
	calls := 0
	client := &http.Client{Transport: managedTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "www.googleapis.com" || r.URL.Query().Get("key") != key || r.URL.Query().Get("capability") != "" {
			t.Fatal("unexpected API request")
		}
		return managedResponse(managedCatalog("v1")), nil
	})}
	if _, err := FetchCatalog(nil, "", client); !errors.Is(err, fontfind.ErrInvalidRequest) || calls != 0 {
		t.Fatal("missing key contacted API", err)
	}
	if data, err := FetchCatalog(nil, key, client); err != nil || !bytes.Equal(data, managedCatalog("v1")) || calls != 1 {
		t.Fatal("catalog fetch", err)
	}
	client.Transport = managedTransport(func(r *http.Request) (*http.Response, error) { return nil, fs.ErrPermission })
	if _, err := FetchCatalog(nil, key, client); !errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), key) {
		t.Fatal("API key exposed or cause lost", err)
	}
	client.Transport = managedTransport(func(r *http.Request) (*http.Response, error) {
		return nil, &url.Error{Op: "controlled", URL: r.URL.String(), Err: fs.ErrPermission}
	})
	if _, err := FetchCatalog(nil, key, client); !errors.Is(err, fs.ErrPermission) || strings.Contains(err.Error(), key) {
		t.Fatal("nested HTTP URL error exposed API key", err)
	}
	client.Transport = managedTransport(func(r *http.Request) (*http.Response, error) {
		resp := managedResponse(nil)
		resp.StatusCode = 302
		resp.Header.Set("Location", "https://other.test/font.ttf")
		return resp, nil
	})
	if _, err := fetch(context.Background(), "https://fonts.gstatic.com/s/example/regular.ttf", client, 1024, false); err == nil {
		t.Fatal("cross-host redirect allowed")
	}
	client.Transport = managedTransport(func(r *http.Request) (*http.Response, error) { return managedResponse([]byte("123456789")), nil })
	if _, err := fetch(context.Background(), "https://fonts.gstatic.com/s/example/regular.ttf", client, 8, false); err == nil {
		t.Fatal("response limit ignored")
	}
	client.Transport = managedTransport(func(r *http.Request) (*http.Response, error) { <-r.Context().Done(); return nil, r.Context().Err() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := FetchCatalog(ctx, key, client); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("deadline lost", err)
	}
}

func TestGoogleConcurrentDownloads(t *testing.T) {
	cache, _ := fontfind.NewCache(fontfind.CacheOptions{Directory: t.TempDir()})
	font := managedSelection(t, managedCatalog("v1"))
	client := &http.Client{Transport: managedTransport(func(*http.Request) (*http.Response, error) { return managedResponse(goregular.TTF), nil })}
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := Obtain(nil, font, cache, DownloadOptions{AllowDownload: true, Client: client}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if _, err := Obtain(nil, font, cache, DownloadOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := filepath.WalkDir(cache.Directory(), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.HasPrefix(d.Name(), ".fontfind-") {
			t.Error("leaked temporary file", path)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
