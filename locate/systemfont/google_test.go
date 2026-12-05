package systemfont

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

const googleCatalogFixture = `{"items":[{"family":"Example","version":"v1","category":"sans-serif","variants":["regular"],"files":{"regular":"https://fonts.gstatic.com/s/example/regular.ttf"}}]}`

type googleTransport func(*http.Request) (*http.Response, error)

func (f googleTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMatchingGoogleAndInstalledCatalogs(t *testing.T) {
	root := t.TempDir()
	fc := filepath.Join(root, "fontlist.txt")
	google := filepath.Join(root, "google.json")
	if err := os.WriteFile(fc, []byte("fontfind-fontconfig-v1\n/fonts/local.ttf\tExample\t80\t0\t0\tFalse\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(google, []byte(googleCatalogFixture), 0600); err != nil {
		t.Fatal(err)
	}
	sources := []CatalogSource{{fontfind.ProviderFontconfig, fc}, {fontfind.ProviderGoogleFonts, google}}
	for i := range 2 {
		if i == 1 {
			sources[0], sources[1] = sources[1], sources[0]
		}
		got, err := MatchCatalogs(nil, matchRequest("Example"), MatchOptions{Catalogs: sources}, nil)
		if err != nil || got.Confidence != matching.High || got.Font.Provenance().Provider != sources[0].Provider {
			t.Fatalf("source ordering: %+v %v", got, err)
		}
	}
	// Ranking preferences still precede source priority, including substrings.
	if err := os.WriteFile(google, []byte(strings.ReplaceAll(googleCatalogFixture, `"Example"`, `"Example Neue"`)), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := MatchCatalogs(nil, matchRequest("Example"), MatchOptions{Catalogs: sources}, nil)
	if err != nil || got.Font.Provenance().Provider != fontfind.ProviderFontconfig {
		t.Fatal("source preference displaced exact family", err)
	}
	if err := os.WriteFile(google, []byte(strings.Replace(googleCatalogFixture, `"version":"v1"`, `"version":"v1","axes":[{"tag":"wght"}]`, 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := MatchCatalogs(nil, matchRequest("Example"), MatchOptions{Catalogs: sources}, nil); !errors.Is(err, fontfind.ErrUnsupported) {
		t.Fatal("unsupported requested Google family ignored", err)
	}
	if err := os.WriteFile(google, []byte(`{}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := MatchCatalogs(nil, matchRequest("Example"), MatchOptions{Catalogs: sources}, nil); !errors.Is(err, fontfind.ErrInvalidCatalog) {
		t.Fatal("malformed catalog fell back", err)
	}
}

func TestGoogleCatalogRefreshControlled(t *testing.T) {
	for _, mode := range []string{"success", "status", "malformed", "network", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			destination := filepath.Join(t.TempDir(), "fonts.json")
			old := []byte("previous catalog")
			if err := os.WriteFile(destination, old, 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			client := &http.Client{Transport: googleTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.Host != "www.googleapis.com" || r.URL.Query().Get("key") != "controlled" || r.URL.Query().Get("capability") != "" {
					t.Fatal("wrong API request")
				}
				if mode == "network" {
					return nil, fs.ErrPermission
				}
				data := googleCatalogFixture
				status := 200
				if mode == "malformed" {
					data = `{}`
				}
				if mode == "status" {
					status = 403
				}
				if mode == "cancel" {
					cancel()
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(data))}, nil
			})}
			got, err := RefreshCatalog(ctx, RefreshOptions{Provider: fontfind.ProviderGoogleFonts, OutputPath: destination, GoogleAPIKey: "controlled", HTTPClient: client}, func(context.Context, string, ...string) ([]byte, error) {
				t.Fatal("Google refresh executed command")
				return nil, nil
			})
			if calls != 1 {
				t.Fatal("wrong number of API requests", calls)
			}
			if mode == "success" {
				if err != nil || got.Entries != 1 || got.Provider != fontfind.ProviderGoogleFonts {
					t.Fatalf("refresh: %+v %v", got, err)
				}
				assertCatalogFile(t, destination, []byte(googleCatalogFixture))
			} else {
				if err == nil || got != (RefreshResult{}) {
					t.Fatal("failed refresh accepted")
				}
				assertCatalogFile(t, destination, old)
			}
		})
	}
	config := setRefreshConfig(t)
	client := &http.Client{Transport: googleTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString(`{"items":[]}`))}, nil
	})}
	got, err := RefreshCatalog(nil, RefreshOptions{Provider: fontfind.ProviderGoogleFonts, AppKey: "app", GoogleAPIKey: "controlled", HTTPClient: client}, nil)
	want, pathErr := filepath.EvalSymlinks(filepath.Join(config, "app", "google", "fonts.json"))
	if err != nil || pathErr != nil || got.Path != want || got.Entries != 0 {
		t.Fatalf("config Google catalog: %+v %v %v", got, err, pathErr)
	}
	// The default installed catalog precedence must not silently enable Google.
	if _, err := MatchCatalogs(nil, matchRequest("Example"), MatchOptions{AppKey: "app"}, nil); !errors.Is(err, fontfind.ErrNotFound) {
		t.Fatal("default search switched to Google", err)
	}
}
