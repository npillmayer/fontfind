package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
)

func invokeCatalogFile(t *testing.T, data string, args ...string) (int, string, string, *cliFS) {
	t.Helper()
	h, saved, fonts := cliFixture(data)
	var out, stderr bytes.Buffer
	runner := func(context.Context, string, ...string) ([]byte, error) {
		t.Error("catalog file operation executed exporter")
		return nil, fs.ErrPermission
	}
	client := &http.Client{Transport: cliGoogleTransport(func(*http.Request) (*http.Response, error) {
		t.Error("catalog file operation used network")
		return nil, fs.ErrPermission
	})}
	code := runWithServices(context.Background(), append([]string{"fontfind"}, args...), &out, &stderr, h, runner, client)
	if fonts.reads.Load() != 0 {
		t.Fatal("catalog inspection opened font files")
	}
	return code, out.String(), stderr.String(), saved
}

func TestCatalogCLIRejectsConflictingJSONFields(t *testing.T) {
	const face = `{"File":"C:\\Fonts\\Regular.ttf","Scope":"System","FamilyNames":[{"Name":"Example"}],"Weight":400,"Slant":"upright","Status":"supported","Format":"sfnt","FaceIndex":0,"FaceCount":1,"Variable":true,"variable":false}`
	for _, tc := range []struct{ format, data string }{
		{"windows", `{"Version":1,"Complete":true,"Fonts":[` + face + `]}`},
		{"windows", `{"Version":1,"Complete":false,"Com\u0070lete":true,"Fonts":[]}`},
		{"macos", `{"SPFontsDataType":[{"path":"/fonts/collection.ttc","path":"/fonts/regular.ttf","enabled":"yes","valid":"yes","typefaces":[{"family":"Example","enabled":"yes","valid":"yes"}]}]}`},
		{"google", `{"items":[{"family":"Example","axes":[{"tag":"wght"}],"axes":[],"variants":["regular"],"files":{"regular":"https://fonts.gstatic.com/s/example/regular.ttf"}}]}`},
	} {
		for _, operation := range []string{"inspect", "import"} {
			for _, asJSON := range []bool{false, true} {
				destination := filepath.Join(t.TempDir(), "catalog")
				old := []byte("previous catalog")
				if err := os.WriteFile(destination, old, 0600); err != nil {
					t.Fatal(err)
				}
				args := []string{"catalog", operation, "--provider", tc.format, "--input", "catalogs/saved.txt"}
				if operation == "import" {
					args = append(args, "--output", destination)
				}
				if asJSON {
					args = append(args, "--json")
				}
				code, out, stderr, saved := invokeCatalogFile(t, tc.data, args...)
				if code != 2 || out != "" || !strings.Contains(stderr, fontfind.ErrInvalidCatalog.Error()) || !strings.Contains(stderr, "duplicate JSON field") || saved.reads.Load() != 1 {
					t.Fatalf("%s %s accepted conflict: %d, %s, %s", tc.format, operation, code, out, stderr)
				}
				stored, err := os.ReadFile(destination)
				if err != nil || !bytes.Equal(stored, old) {
					t.Fatalf("validation replaced destination: %q, %v", stored, err)
				}
				files, err := os.ReadDir(filepath.Dir(destination))
				if err != nil || len(files) != 1 {
					t.Fatalf("validation left staged files: %v, %v", files, err)
				}
			}
		}
	}
}

func TestCatalogImportAndInspectionCLI(t *testing.T) {
	for _, tc := range []struct {
		format, data, problem string
		weight                float64
	}{
		{"fontconfig", "fontfind-fontconfig-v1\n/fonts/face.ttc\tExample\t200\t100\t1\tFalse\n", "unsupported", 700},
		{"macos", `{"SPFontsDataType":[{"path":"/fonts/face.ttf","enabled":"yes","valid":"yes","typefaces":[{"_name":"Example-Regular","family":"Example","enabled":"yes","valid":"yes"}]}]}`, "unverified", 0},
		{"windows", `{"Version":1,"Complete":true,"Fonts":[{"File":"C:\\Fonts\\face.ttf","Scope":"User","FamilyNames":[{"Name":"Example","Language":"en"}],"Weight":400,"Slant":"upright","Status":"supported","Format":"sfnt","FaceIndex":0,"FaceCount":1,"Variable":false}]}`, "", 400},
		{"google", `{"items":[{"family":"Example","version":"v1","variants":["regular"],"files":{"regular":"https://fonts.gstatic.com/s/example/v1/face.woff2"}}]}`, "unsupported", 400},
	} {
		t.Run(tc.format, func(t *testing.T) {
			t.Setenv("GOOGLE_FONTS_API_KEY", "unused-controlled-key")
			args := []string{"catalog", "inspect", "--provider", tc.format, "--input", "catalogs/saved.txt"}
			code, out, stderr, saved := invokeCatalogFile(t, tc.data, append(args, "--json")...)
			var report catalogInspectionReport
			if code != 0 || stderr != "" || json.Unmarshal([]byte(out), &report) != nil || report.Entries != 1 || len(report.Records) != 1 || saved.reads.Load() != 1 {
				t.Fatalf("inspect: %d, %s, %s", code, out, stderr)
			}
			r := report.Records[0]
			if report.Provider != catalogProvider(tc.format) || report.Path != "catalogs/saved.txt" || r.Actual.Family == nil || *r.Actual.Family != "Example" || strings.Contains(out, "local_path") {
				t.Fatalf("wrong identity/provenance: %s", out)
			}
			if tc.weight == 0 {
				if r.Actual.Weight != nil || r.Actual.Slant != nil || r.TypefaceName != "Example-Regular" {
					t.Fatalf("invented metadata: %s", out)
				}
			} else if r.Actual.Weight == nil || *r.Actual.Weight != tc.weight {
				t.Fatalf("wrong weight: %s", out)
			}
			if tc.problem == "" {
				if r.Problem != nil {
					t.Fatalf("unexpected problem: %s", out)
				}
			} else if r.Problem == nil || r.Problem.Kind != tc.problem || r.Problem.Message == "" {
				t.Fatalf("missing diagnostic: %s", out)
			}
			code, out, stderr, _ = invokeCatalogFile(t, tc.data, args...)
			if code != 0 || stderr != "" || !strings.Contains(out, "Example") || !strings.Contains(out, "(1 entries)") {
				t.Fatalf("text: %d, %s, %s", code, out, stderr)
			}
			if tc.weight == 0 && !strings.Contains(out, "weight=unknown slant=unknown") {
				t.Fatalf("unknown text: %s", out)
			}
			destination := filepath.Join(t.TempDir(), "new", "catalog 'quoted';$.json")
			for _, asJSON := range []bool{false, true} {
				args := []string{"catalog", "import", "--provider", tc.format, "--input", "catalogs/saved.txt", "--output", destination}
				if asJSON {
					args = append(args, "--json")
				}
				code, out, stderr, saved = invokeCatalogFile(t, tc.data, args...)
				data, err := os.ReadFile(destination)
				if code != 0 || stderr != "" || err != nil || string(data) != tc.data || saved.reads.Load() != 1 {
					t.Fatalf("import: %d, %s, %s, %v", code, out, stderr, err)
				}
				if asJSON {
					var got refreshReport
					if json.Unmarshal([]byte(out), &got) != nil || got.Provider != catalogProvider(tc.format) || got.Entries != 1 || !filepath.IsAbs(got.Path) {
						t.Fatalf("import JSON: %s", out)
					}
				} else if !strings.Contains(out, "Imported ") {
					t.Fatalf("import text: %s", out)
				}
			}
		})
	}
}

func TestCatalogFilesCLIHelpAndInvalidArguments(t *testing.T) {
	for _, name := range []string{"inspect", "import"} {
		code, out, stderr, saved := invokeCatalogFile(t, "invalid", "catalog", name, "--help")
		if code != 0 || out == "" || stderr != "" || saved.reads.Load() != 0 {
			t.Fatalf("help read catalog: %d, %s, %s", code, out, stderr)
		}
		base := []string{"catalog", name, "--provider", "fontconfig", "--input", "catalogs/saved.txt"}
		invalid := [][]string{
			{"catalog", name}, {"catalog", name, "--provider", "directory", "--input", "catalogs/saved.txt"},
			{"catalog", name, "--provider", "fontconfig", "--input", " "},
			append(append([]string{}, base...), "extra"),
			append(append([]string{}, base...), "--timeout", "0"),
			append(append([]string{}, base...), "--unknown"),
		}
		if name == "import" {
			for _, flags := range [][]string{{"--output", ""}, {"--app-key", ""}, {"--app-key", "../bad"}, {"--output", "file", "--app-key", "app"}} {
				invalid = append(invalid, append(append([]string{}, base...), flags...))
			}
		} else {
			invalid = append(invalid, append(append([]string{}, base...), "--output", "file"))
		}
		for _, args := range invalid {
			code, out, stderr, saved := invokeCatalogFile(t, "invalid", args...)
			if code != 2 || out != "" || stderr == "" || saved.reads.Load() != 0 {
				t.Fatalf("invalid args read catalog: %v: %d, %s, %s", args, code, out, stderr)
			}
		}
	}
}

func TestCatalogFilesCLIFailuresAndEmptyReports(t *testing.T) {
	for _, name := range []string{"inspect", "import"} {
		base := []string{"fontfind", "catalog", name, "--provider", "fontconfig", "--input", "catalogs/saved.txt", "--json"}
		destination := filepath.Join(t.TempDir(), "catalog")
		if name == "import" {
			base = append(base, "--output", destination)
		}
		for _, mode := range []string{"malformed", "canceled", "report", "empty"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				data := "fontfind-fontconfig-v1\n"
				if mode == "malformed" {
					data = "invalid"
				}
				h, saved, fonts := cliFixture(data)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				if mode == "canceled" {
					cancel()
				}
				var out, stderr bytes.Buffer
				if err := os.WriteFile(destination, []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
				code := 0
				if mode == "report" {
					code = run(ctx, base, failingWriter{}, &stderr, h)
				} else {
					code = run(ctx, base, &out, &stderr, h)
				}
				if mode == "empty" {
					if code != 0 || stderr.Len() != 0 || !strings.Contains(out.String(), `"entries": 0`) {
						t.Fatalf("empty: %d, %s, %s", code, out.String(), stderr.String())
					}
					if name == "inspect" && !strings.Contains(out.String(), `"records": []`) {
						t.Fatalf("empty records: %s", out.String())
					}
				} else if code != 2 || out.Len() != 0 || stderr.Len() == 0 {
					t.Fatalf("failure: %d, %s, %s", code, out.String(), stderr.String())
				}
				if mode == "canceled" && saved.reads.Load() != 0 {
					t.Fatal("canceled command read catalog")
				}
				if fonts.reads.Load() != 0 {
					t.Fatal("font IO")
				}
				stored, err := os.ReadFile(destination)
				want := "old"
				if name == "import" && (mode == "report" || mode == "empty") {
					want = data
				}
				if err != nil || string(stored) != want {
					t.Fatalf("destination: %q, %v", stored, err)
				}
				if name == "import" && mode == "report" && (!strings.Contains(stderr.String(), "catalog imported at") || !strings.Contains(stderr.String(), "report output failed")) {
					t.Fatalf("publication hidden: %s", stderr.String())
				}
			})
		}
	}
}

func TestCatalogImportCLIAppKey(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("APPDATA", root)
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"fontfind", "chosen"} {
		args := []string{"catalog", "import", "--provider", "google", "--input", "catalogs/saved.txt", "--json"}
		if app != "fontfind" {
			args = append(args, "--app-key", app)
		}
		code, out, stderr, _ := invokeCatalogFile(t, `{"items":[]}`, args...)
		data, err := os.ReadFile(filepath.Join(config, app, "google", "fonts.json"))
		if code != 0 || stderr != "" || err != nil || string(data) != `{"items":[]}` {
			t.Fatalf("app key: %d, %s, %s, %v", code, out, stderr, err)
		}
	}
	// An absent virtual catalog must not fall through to a real host source.
	input := filepath.Join(t.TempDir(), "source")
	if err := os.WriteFile(input, []byte(`{"items":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	h := &cliIO{dirs: map[string]fs.FS{filepath.Dir(input): fstest.MapFS{}}}
	code := run(context.Background(), []string{"fontfind", "catalog", "inspect", "--provider", "google", "--input", input}, &out, &stderr, h)
	if code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), fs.ErrNotExist.Error()) {
		t.Fatalf("host fallback: %d, %s", code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(config, "fonts.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("unexpected publication")
	}
}
