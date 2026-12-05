package main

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
	"golang.org/x/image/font/gofont/goregular"
)

const cliGoogleCatalog = `{"items":[{"family":"Example","version":"v1","category":"sans-serif","variants":["regular"],"files":{"regular":"http://fonts.gstatic.com/s/example/regular.ttf"}}]}`

type cliGoogleTransport func(*http.Request) (*http.Response, error)

func (f cliGoogleTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func invokeGoogle(t *testing.T, client *http.Client, args ...string) (int, string, string) {
	t.Helper()
	var out, stderr bytes.Buffer
	code := runWithServices(context.Background(), append([]string{"fontfind"}, args...), &out, &stderr, nil, nil, client)
	return code, out.String(), stderr.String()
}

func TestGoogleCLIRefreshFindDownloadOfflineAndExport(t *testing.T) {
	t.Setenv("GOOGLE_FONTS_API_KEY", "controlled-key")
	root := t.TempDir()
	catalog := filepath.Join(root, "fonts.json")
	cache := filepath.Join(root, "cache")
	export := filepath.Join(root, "export.ttf")
	metadataCalls, fontCalls := 0, 0
	client := &http.Client{Transport: cliGoogleTransport(func(r *http.Request) (*http.Response, error) {
		var data []byte
		if r.URL.Host == "www.googleapis.com" {
			metadataCalls++
			if r.URL.Query().Get("key") != "controlled-key" {
				t.Fatal("wrong API key")
			}
			data = []byte(cliGoogleCatalog)
		} else if r.URL.String() == "https://fonts.gstatic.com/s/example/regular.ttf" {
			fontCalls++
			data = goregular.TTF
		} else {
			t.Fatal("unexpected request", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})}
	code, out, stderr := invokeGoogle(t, client, "catalog", "refresh", "--provider", "google", "--output", catalog, "--json")
	if code != 0 || stderr != "" || metadataCalls != 1 || fontCalls != 0 || !strings.Contains(out, `"entries": 1`) {
		t.Fatalf("refresh: %d %q %q", code, out, stderr)
	}
	common := []string{"--catalog", "google:" + catalog, "--family", "Example", "--weight", "400", "--json"}
	code, out, stderr = invokeGoogle(t, client, append([]string{"find"}, common...)...)
	if code != 0 || stderr != "" || fontCalls != 0 || jsonReport(t, out).Resource.Source != fontfind.SourceRemote || jsonReport(t, out).Resource.LocalPath != "" {
		t.Fatalf("find fetched bytes: %d %s %s", code, out, stderr)
	}
	if _, err := os.Stat(cache); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("find created cache")
	}
	obtain := append([]string{"obtain", "--cache-dir", cache}, common...)
	code, out, stderr = invokeGoogle(t, client, obtain...)
	if code != 2 || out != "" || fontCalls != 0 || !strings.Contains(stderr, "explicitly allow download") {
		t.Fatal("implicit download", code, out, stderr)
	}
	code, out, stderr = invokeGoogle(t, client, append(obtain, "--download")...)
	if code != 0 || stderr != "" || fontCalls != 1 {
		t.Fatalf("download: %d %s %s", code, out, stderr)
	}
	got := jsonReport(t, out)
	if got.Resource.Source != fontfind.SourceDownloadCache || got.Resource.LocalPath != got.Obtained.CachedPath || got.Obtained.CacheHit == nil || *got.Obtained.CacheHit {
		t.Fatal("download provenance", out)
	}
	t.Setenv("GOOGLE_FONTS_API_KEY", "")
	client.Transport = cliGoogleTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("offline reuse contacted network")
		return nil, fs.ErrPermission
	})
	code, out, stderr = invokeGoogle(t, client, obtain...)
	if code != 0 || stderr != "" || !*jsonReport(t, out).Obtained.CacheHit {
		t.Fatal("offline cache miss", code, out, stderr)
	}
	code, out, stderr = invokeGoogle(t, client, append([]string{"export", "--output", export, "--cache-dir", cache}, common...)...)
	if code != 0 || stderr != "" || jsonReport(t, out).Obtained.ExportedPath == "" {
		t.Fatal("offline export", code, out, stderr)
	}
	data, err := os.ReadFile(export)
	if err != nil || !bytes.Equal(data, goregular.TTF) {
		t.Fatal("wrong export bytes", err)
	}
}

func TestLocalManagedCacheCLIAndValidation(t *testing.T) {
	h, _ := obtainCLIFixture(fontfind.ProviderFontconfig)
	cache := filepath.Join(t.TempDir(), "project-cache")
	for i := range 2 {
		code, out, stderr := invoke(t, h, "obtain", "--family", "Example", "--cache-dir", cache, "--json")
		if code != 0 || stderr != "" {
			t.Fatal(code, out, stderr)
		}
		got := jsonReport(t, out)
		if got.Resource.LocalPath != "" || got.Resource.Path != "face.dat" || got.Obtained.CachedPath == "" || got.Obtained.CacheHit == nil || *got.Obtained.CacheHit != (i == 1) {
			t.Fatal("virtual input provenance or cache reuse", out)
		}
	}
	for _, args := range [][]string{
		{"find", "--download", "--family", "Example"},
		{"find", "--cache", "--family", "Example"},
		{"obtain", "--cache-dir", "", "--family", "Example"},
		{"obtain", "--cache-dir", "dir", "--cache-app-key", "app", "--family", "Example"},
		{"obtain", "--cache-app-key", "../escape", "--family", "Example"},
		{"obtain", "--timeout", "0", "--family", "Example"},
	} {
		code, out, stderr := invoke(t, h, args...)
		if code != 2 || out != "" || stderr == "" {
			t.Fatal("invalid flags accepted", args, code, out, stderr)
		}
	}
	var stderr bytes.Buffer
	code := runWithServices(context.Background(), []string{"fontfind", "obtain", "--family", "Example", "--cache-dir", cache, "--json"}, failingWriter{}, &stderr, h, nil, nil)
	if code != 2 || !strings.Contains(stderr.String(), "font cached at") {
		t.Fatal("cached output lost after report failure", code, stderr.String())
	}
}

func TestGoogleCLIErrorsDoNotBecomeNoMatch(t *testing.T) {
	t.Setenv("GOOGLE_FONTS_API_KEY", "")
	catalog := writeFixture(t, "google.json", cliGoogleCatalog)
	client := &http.Client{Transport: cliGoogleTransport(func(*http.Request) (*http.Response, error) { return nil, fs.ErrPermission })}
	cache := filepath.Join(t.TempDir(), "cache")
	code, out, stderr := invokeGoogle(t, client, "obtain", "--catalog", "google:"+catalog, "--family", "Example", "--download", "--cache-dir", cache, "--json")
	if code != 2 || out != "" || stderr == "" {
		t.Fatal("download error hidden", code, out, stderr)
	}
	if _, err := os.Stat(cache); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("failed network call wrote cache")
	}
	code, out, stderr = invokeGoogle(t, client, "find", "--catalog", "google:"+catalog, "--family", "Missing", "--json")
	if code != 1 || stderr != "" || !strings.Contains(out, `"confidence": "NONE"`) {
		t.Fatal("no match", code, out, stderr)
	}
	code, out, stderr = invokeGoogle(t, client, "catalog", "refresh", "--provider", "google", "--output", catalog, "--json")
	if code != 2 || out != "" || !strings.Contains(stderr, "API key required") {
		t.Fatal("missing-key refresh", code, out, stderr)
	}
	data, _ := os.ReadFile(catalog)
	if string(data) != cliGoogleCatalog {
		t.Fatal("failed refresh replaced old catalog")
	}
}
