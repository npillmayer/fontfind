package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/systemfont"
	"github.com/npillmayer/fontfind/matching"
)

type cliFS struct {
	fs.FS
	reads atomic.Int32
}

func (s *cliFS) Open(name string) (fs.File, error) {
	s.reads.Add(1)
	return s.FS.Open(name)
}

type cliIO struct {
	dirs map[string]fs.FS
}

func (h *cliIO) UserConfigDir() (string, error)      { return "config", nil }
func (h *cliIO) ReadAll(r io.Reader) ([]byte, error) { return io.ReadAll(r) }
func (h *cliIO) DirFS(name string) fs.FS {
	if s := h.dirs[filepath.Clean(name)]; s != nil {
		return s
	}
	return fstest.MapFS{}
}

const fcCatalog = "fontfind-fontconfig-v1\n/fonts/neue.ttf\tHelvetica Neue\t180\t0\t0\tFalse\n/fonts/arial.ttf\tArial\t80\t0\t0\tFalse\n"

func cliFixture(catalog string) (*cliIO, *cliFS, *cliFS) {
	saved := &cliFS{FS: fstest.MapFS{"saved.txt": &fstest.MapFile{Data: []byte(catalog)}}}
	fonts := &cliFS{FS: fstest.MapFS{}}
	h := &cliIO{dirs: map[string]fs.FS{
		"catalogs": saved, "/fonts": fonts,
		filepath.Join("config", "fontfind"): &cliFS{FS: fstest.MapFS{"fontconfig/fontlist.txt": &fstest.MapFile{Data: []byte(catalog)}}},
	}}
	return h, saved, fonts
}

func invoke(t *testing.T, host systemfont.IO, args ...string) (int, string, string) {
	t.Helper()
	var out, stderr bytes.Buffer
	code := run(context.Background(), append([]string{"fontfind"}, args...), &out, &stderr, host)
	return code, out.String(), stderr.String()
}

func jsonReport(t *testing.T, output string) report {
	t.Helper()
	var got report
	if err := json.Unmarshal([]byte(output), &got); err != nil {
		t.Fatalf("not a single JSON result: %q, %v", output, err)
	}
	return got
}

func writeFixture(t *testing.T, name, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFindCLIFlagsAndDescriptor(t *testing.T) {
	descriptor := writeFixture(t, "request.json", `{"name":["Helvetica","Arial","sans-serif"],"weight":[400,"semi"],"slant":["upright","italic"]}`)
	for _, preferences := range [][]string{
		{"--family", "Helvetica", "--family", "Arial", "--family", "sans-serif", "--weight", "400", "--weight", "semi", "--slant", "upright", "--slant", "italic"},
		{"--descriptor", descriptor},
	} {
		h, saved, fonts := cliFixture(fcCatalog)
		args := append([]string{"find", "--catalog", "fontconfig:catalogs/saved.txt", "--json"}, preferences...)
		code, out, stderr := invoke(t, h, args...)
		got := jsonReport(t, out)
		if code != 0 || stderr != "" || got.Confidence != matching.Moderate || *got.Actual.Family != "Helvetica Neue" || *got.Actual.Weight != 600 || *got.Actual.Slant != fontfind.SlantUpright {
			t.Fatalf("find: %d, %+v, %q", code, got, stderr)
		}
		if got.Resource.Path != "neue.ttf" || got.Resource.Origin != "/fonts/neue.ttf" || got.Resource.Provider != fontfind.ProviderFontconfig || got.Resource.Source != fontfind.SourceFilesystem || got.Resource.LocalPath != "" || strings.Contains(out, "local_path") {
			t.Fatalf("provenance/path changed: %s", out)
		}
		if saved.reads.Load() != 1 || fonts.reads.Load() != 0 {
			t.Fatal("catalog not read once, or font bytes read")
		}
		if !strings.Contains(got.Explanation, "substring") || !strings.Contains(got.Explanation, "preference 2") {
			t.Fatalf("missing explanation: %s", out)
		}
	}
	// Repeat order is meaningful; commas in names are literal, not separators.
	h, _, _ := cliFixture("fontfind-fontconfig-v1\n/fonts/face.ttf\tFoundry, Inc.\t80\t0\t0\tFalse\n")
	code, out, stderr := invoke(t, h, "find", "--family", "Foundry, Inc.", "--weight", "400")
	if code != 0 || stderr != "" || !strings.Contains(out, "HIGH: Foundry, Inc., weight 400, upright") || !strings.Contains(out, "Source: fontconfig / filesystem") {
		t.Fatalf("literal/human output: %d, %q, %q", code, out, stderr)
	}
}

func TestFindCLIConfidenceAndExitCodes(t *testing.T) {
	for _, tc := range []struct {
		name, row, family string
		code              int
		confidence        matching.Confidence
	}{
		{"high", "/fonts/a.ttf\tExample\t80\t0\t0\tFalse\n", "Example", 0, matching.High},
		{"unknown weight", "/fonts/a.ttf\tExample\t?\t0\t0\tFalse\n", "Example", 0, matching.Low},
		{"unknown slant", "/fonts/a.ttf\tExample\t80\t?\t0\tFalse\n", "Example", 0, matching.Low},
		{"no match", "/fonts/a.ttf\tExample\t80\t0\t0\tFalse\n", "Missing", 1, matching.None},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, _ := cliFixture("fontfind-fontconfig-v1\n" + tc.row)
			code, out, stderr := invoke(t, h, "find", "--family", tc.family, "--weight", "400", "--slant", "upright", "--json")
			got := jsonReport(t, out)
			if code != tc.code || stderr != "" || got.Confidence != tc.confidence {
				t.Fatalf("exit/confidence: %d, %s, %q", code, out, stderr)
			}
			if tc.confidence == matching.None && (got.Actual != nil || got.Resource != nil) {
				t.Fatalf("NONE contains a font: %s", out)
			}
			if tc.name == "unknown weight" && (got.Actual.Weight != nil || !strings.Contains(out, `"weight": null`)) {
				t.Fatalf("unknown weight filled from request: %s", out)
			}
			if tc.name == "unknown slant" && got.Actual.Slant != nil {
				t.Fatalf("unknown slant filled from request: %s", out)
			}
		})
	}
	for _, catalog := range []string{
		"broken catalog", "fontfind-fontconfig-v1\n/fonts/bad.ttc\tExample\t80\t0\t0\tFalse\n/fonts/good.ttf\tExample\t80\t0\t0\tFalse\n",
		"fontfind-fontconfig-v1\n/fonts/face.ttf\tExample\t80\t0\t?\tFalse\n",
	} {
		h, _, _ := cliFixture(catalog)
		code, out, stderr := invoke(t, h, "find", "--family", "Example", "--json")
		if code != 2 || out != "" || stderr == "" {
			t.Fatalf("operational failure concealed: %d, %q, %q", code, out, stderr)
		}
	}
}

func TestFindCLIExplicitCatalogOrderAndMissingFiles(t *testing.T) {
	h, _, _ := cliFixture("fontfind-fontconfig-v1\n/fonts/z.ttf\tExample\t80\t0\t0\tFalse\n")
	h.dirs["second"] = fstest.MapFS{"saved.txt": &fstest.MapFile{Data: []byte("fontfind-fontconfig-v1\n/fonts/a.ttf\tExample\t80\t0\t0\tFalse\n")}}
	for _, catalogs := range [][]string{{"fontconfig:catalogs/saved.txt", "fontconfig:second/saved.txt"}, {"fontconfig:second/saved.txt", "fontconfig:catalogs/saved.txt"}} {
		code, out, stderr := invoke(t, h, "find", "--catalog", catalogs[0], "--catalog", catalogs[1], "--family", "Example", "--json")
		want := "z.ttf"
		if strings.Contains(catalogs[0], "second") {
			want = "a.ttf"
		}
		if code != 0 || stderr != "" || jsonReport(t, out).Resource.Path != want {
			t.Fatalf("catalog flag order: %d, %s, %q", code, out, stderr)
		}
	}
	for _, args := range [][]string{
		{"find", "--family", "Example", "--catalog", "fontconfig:missing/file"},
		{"find", "--descriptor", filepath.Join(t.TempDir(), "missing.json")},
		{"find", "--family", "Example", "--generics", filepath.Join(t.TempDir(), "missing.json")},
	} {
		code, out, stderr := invoke(t, h, args...)
		if code != 2 || out != "" || stderr == "" {
			t.Fatalf("missing file: %d, %q, %q", code, out, stderr)
		}
	}
}

func TestFindCLIGenericsAndLiteralOverride(t *testing.T) {
	groups := writeFixture(t, "groups.json", `{"Example":["sans-serif","monospace"]}`)
	h, _, _ := cliFixture("fontfind-fontconfig-v1\n/fonts/a.ttf\tExample\t80\t0\t0\tFalse\n")
	code, out, stderr := invoke(t, h, "find", "--family", "sans serif", "--weight", "regular", "--generics", groups, "--json")
	got := jsonReport(t, out)
	if code != 0 || stderr != "" || got.Confidence != matching.High || *got.Actual.Family != "Example" {
		t.Fatalf("generic membership: %d, %s, %q", code, out, stderr)
	}
	literal := writeFixture(t, "literal.json", `{"name":[{"family":"sans-serif"}],"weight":[400]}`)
	h, _, _ = cliFixture("fontfind-fontconfig-v1\n/fonts/a.ttf\tsans-serif\t80\t0\t0\tFalse\n")
	code, out, stderr = invoke(t, h, "find", "--descriptor", literal, "--json")
	if code != 0 || stderr != "" || jsonReport(t, out).Confidence != matching.High {
		t.Fatalf("keyword override: %d, %s, %q", code, out, stderr)
	}
}

func TestFindCLIInputErrorsBeforeCatalogIO(t *testing.T) {
	descriptor := writeFixture(t, "request.json", `{"name":["Helvetica"]}`)
	for _, args := range [][]string{
		{"find"}, {"unknown"}, {"find", "positional"}, {"find", "--unknown"},
		{"find", "--family", "Example", "--weight", "NaN"},
		{"find", "--family", "Example", "--slant", "normal"},
		{"find", "--family", "Example", "--weight", "1001"},
		{"find", "--descriptor", descriptor, "--family", "Example"},
		{"find", "--family", "Example", "--catalog", "wrong:file"},
		{"find", "--family", "Example", "--catalog", "fontconfig:file", "--app-key", "app"},
	} {
		h, saved, _ := cliFixture(fcCatalog)
		code, out, stderr := invoke(t, h, args...)
		if code != 2 || out != "" || stderr == "" || saved.reads.Load() != 0 {
			t.Fatalf("%q: %d, %q, %q", args, code, out, stderr)
		}
	}
	for _, data := range []string{
		`{}`, `null`, `[]`, `{"name":"Helvetica"}`, `{"name":null}`, `{"name":[null]}`,
		`{"name":["Example"],"stretch":["condensed"]}`, `{"name":["A"],"name":["B"]}`,
		`{"name":["Example"]} {}`, `{"name":[{"family":"A","family":"B"}]}`,
		`{"name":[{"family":"A","extra":true}]}`, `{"name":[{"family":null}]}`,
		`{"name":["Example"],"weight":["400"]}`, `{"weight":[true]}`, `{"slant":[400]}`,
	} {
		h, saved, _ := cliFixture(fcCatalog)
		file := writeFixture(t, "invalid.json", data)
		code, out, stderr := invoke(t, h, "find", "--descriptor", file, "--catalog", "fontconfig:catalogs/saved.txt")
		if code != 2 || out != "" || stderr == "" || saved.reads.Load() != 0 {
			t.Fatalf("descriptor %s: %d, %q, %q", data, code, out, stderr)
		}
	}
	for _, data := range []string{`null`, `{"Example":null}`, `{"Example":["serif"],"Example":[]}`, `{"Example":["cursive"]}`} {
		h, saved, _ := cliFixture(fcCatalog)
		file := writeFixture(t, "invalid-groups.json", data)
		code, out, stderr := invoke(t, h, "find", "--family", "Helvetica", "--generics", file, "--catalog", "fontconfig:catalogs/saved.txt")
		if code != 2 || out != "" || stderr == "" || saved.reads.Load() != 0 {
			t.Fatalf("generics %s: %d, %q, %q", data, code, out, stderr)
		}
	}
}

func TestFindCLIMacOSWindowsAndLocalPaths(t *testing.T) {
	// Metadata-only SFNT fixture: OS/2 v4, weight 600, upright.
	data := make([]byte, 128)
	binary.BigEndian.PutUint32(data, 0x00010000)
	binary.BigEndian.PutUint16(data[4:], 1)
	copy(data[12:], "OS/2")
	binary.BigEndian.PutUint32(data[20:], 28)
	binary.BigEndian.PutUint32(data[24:], 100)
	binary.BigEndian.PutUint16(data[28:], 4)
	binary.BigEndian.PutUint16(data[32:], 600)
	mac := `{"SPFontsDataType":[{"path":"/fonts/a.ttf","enabled":"yes","valid":"yes","typefaces":[{"family":"Example","enabled":"yes","valid":"yes"}]}]}`
	windows := `{"Version":1,"Complete":true,"Fonts":[{"File":"C:\\Fonts\\a.ttf","Scope":"User","FamilyNames":[{"Name":"Example","Language":"en"}],"Weight":600,"Slant":"upright","Status":"supported","Format":"sfnt","FaceIndex":0,"FaceCount":1,"Variable":false}]}`
	for format, catalog := range map[string]string{"macos": mac, "windows": windows} {
		h, _, fonts := cliFixture("")
		h.dirs["catalogs"] = fstest.MapFS{"saved.json": &fstest.MapFile{Data: []byte(catalog)}}
		fonts.FS = fstest.MapFS{"a.ttf": &fstest.MapFile{Data: data}}
		code, out, stderr := invoke(t, h, "find", "--catalog", format+":catalogs/saved.json", "--family", "Example", "--weight", "semi", "--json")
		got := jsonReport(t, out)
		if code != 0 || stderr != "" || got.Confidence != matching.High || *got.Actual.Weight != 600 || got.Resource.Path != "a.ttf" || got.Resource.LocalPath != "" {
			t.Fatalf("%s: %d, %s, %q", format, code, out, stderr)
		}
		if format == "macos" && fonts.reads.Load() != 1 {
			t.Fatal("macOS targeted read missing")
		}
		if format == "windows" && got.Resource.Scope != fontfind.ScopeUser {
			t.Fatal("Windows scope lost")
		}
	}
	// Real local backing is reported only through the explicit LocalDirFS capability.
	root := t.TempDir()
	fontPath := filepath.Join(root, "face.ttf")
	catalogPath := filepath.Join(root, "saved.txt")
	if err := os.WriteFile(fontPath, []byte("not read by find"), 0600); err != nil {
		t.Fatal(err)
	}
	// Escape platform separators using the catalog's quoted-string convention.
	quoted, _ := json.Marshal(fontPath)
	row := "fontfind-fontconfig-v1\n" + string(quoted[1:len(quoted)-1]) + "\tExample\t80\t0\t0\tFalse\n"
	if err := os.WriteFile(catalogPath, []byte(row), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := invoke(t, nil, "find", "--catalog", "fontconfig:"+catalogPath, "--family", "Example", "--json")
	got := jsonReport(t, out)
	if code != 0 || stderr != "" || got.Resource.LocalPath != fontPath || got.Resource.Source != fontfind.SourceLocalFile {
		t.Fatalf("local provenance: %d, %s, %q", code, out, stderr)
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, fs.ErrPermission }

func TestFindCLIHelpCancellationAndOutputErrors(t *testing.T) {
	h, saved, _ := cliFixture(fcCatalog)
	for _, args := range [][]string{{}, {"--help"}, {"find", "--help"}, {"help", "find"}} {
		code, out, stderr := invoke(t, h, args...)
		if code != 0 || stderr != "" || !strings.Contains(out, "fontfind") || saved.reads.Load() != 0 {
			t.Fatalf("help: %d, %q, %q", code, out, stderr)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, stderr bytes.Buffer
	code := run(ctx, []string{"fontfind", "find", "--family", "Helvetica", "--catalog", "fontconfig:catalogs/saved.txt"}, &out, &stderr, h)
	if code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), context.Canceled.Error()) || saved.reads.Load() != 0 {
		t.Fatalf("canceled command: %d, %q, %q", code, out.String(), stderr.String())
	}
	for _, asJSON := range []bool{false, true} {
		result := matching.Result{Confidence: matching.None, Explanation: "no match"}
		if err := printResult(failingWriter{}, result, asJSON); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("output error lost: %v", err)
		}
	}
	stderr.Reset()
	code = run(context.Background(), []string{"fontfind", "find", "--family", "Helvetica"}, failingWriter{}, &stderr, h)
	if code != 2 || !strings.Contains(stderr.String(), fs.ErrPermission.Error()) {
		t.Fatalf("output failure exit: %d, %q", code, stderr.String())
	}
}
