package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
	"golang.org/x/image/font/gofont/goregular"
)

func obtainCLIFixture(provider fontfind.Provider) (*cliIO, *cliFS) {
	fonts := &cliFS{FS: fstest.MapFS{"face.dat": &fstest.MapFile{Data: goregular.TTF}}}
	name, data := "fontconfig/fontlist.txt", "fontfind-fontconfig-v1\n/fonts/face.dat\tExample\t80\t0\t0\tFalse\n"
	switch provider {
	case fontfind.ProviderMacOS:
		name = "macos/fonts.json"
		data = `{"SPFontsDataType":[{"path":"/fonts/face.dat","enabled":"yes","valid":"yes","typefaces":[{"family":"Example","enabled":"yes","valid":"yes"}]}]}`
	case fontfind.ProviderWindows:
		name = "windows/fonts.json"
		data = `{"Version":1,"Complete":true,"Fonts":[{"File":"C:/fonts/face.dat","Scope":"User","FamilyNames":[{"Name":"Example","Language":"en"}],"Weight":400,"Slant":"upright","Status":"supported","Format":"sfnt","FaceIndex":0,"FaceCount":1,"Variable":false}]}`
	}
	return &cliIO{dirs: map[string]fs.FS{
		filepath.Join("config", "fontfind"): fstest.MapFS{name: &fstest.MapFile{Data: []byte(data)}},
		filepath.Clean("/fonts"):            fonts, filepath.Clean("C:/fonts/"): fonts,
	}}, fonts
}

func TestObtainAndExportCLIProviders(t *testing.T) {
	for _, provider := range []fontfind.Provider{fontfind.ProviderFontconfig, fontfind.ProviderMacOS, fontfind.ProviderWindows} {
		for _, operation := range []string{"obtain", "export"} {
			t.Run(string(provider)+"/"+operation, func(t *testing.T) {
				h, fonts := obtainCLIFixture(provider)
				dir := t.TempDir()
				args := []string{operation, "--family", "Example", "--weight", "400", "--slant", "upright", "--json"}
				if operation == "export" {
					args = append(args, "--output", filepath.Join(dir, "chosen.ttf"))
				}
				code, out, stderr := invoke(t, h, args...)
				if code != 0 || stderr != "" {
					t.Fatalf("command failed: %d, %q, %q", code, out, stderr)
				}
				got := jsonReport(t, out)
				if got.Confidence != matching.High || got.Obtained == nil || got.Obtained.ByteCount != len(goregular.TTF) || got.Resource.Provider != provider || got.Resource.Path != "face.dat" || got.Resource.LocalPath != "" || *got.Actual.Weight != 400 {
					t.Fatalf("obtained report: %s", out)
				}
				wantReads := int32(1)
				if provider == fontfind.ProviderMacOS {
					wantReads++ // scoped catalog metadata read, then the obtaining snapshot
				}
				if fonts.reads.Load() != wantReads {
					t.Fatalf("font reads = %d, want %d", fonts.reads.Load(), wantReads)
				}
				if operation == "export" {
					resolved, err := filepath.EvalSymlinks(dir)
					if err != nil || got.Obtained.ExportedPath != filepath.Join(resolved, "chosen.ttf") {
						t.Fatalf("output path: %s, %v", out, err)
					}
					data, err := os.ReadFile(got.Obtained.ExportedPath)
					if err != nil || !bytes.Equal(data, goregular.TTF) {
						t.Fatalf("exported bytes: %v", err)
					}
				} else {
					files, _ := os.ReadDir(dir)
					if got.Obtained.ExportedPath != "" || len(files) != 0 {
						t.Fatal("obtain unexpectedly exported a file")
					}
				}
			})
		}
	}
}

func TestObtainCLIConfidenceDescriptorAndText(t *testing.T) {
	cff := fontfind.FallbackFont()
	data, err := cff.ReadFontData()
	if err != nil {
		t.Fatal(err)
	}
	for _, weight := range []string{"80", "?"} {
		h, _, fonts := cliFixture("fontfind-fontconfig-v1\n/fonts/neue.ttf\tHelvetica Neue\t" + weight + "\t0\t0\tFalse\n")
		fonts.FS = fstest.MapFS{"neue.ttf": &fstest.MapFile{Data: data}}
		file := writeFixture(t, "request.json", `{"name":["Helvetica","Arial"],"weight":[400,"semi"]}`)
		code, out, stderr := invoke(t, h, "obtain", "--descriptor", file, "--json")
		got := jsonReport(t, out)
		want := matching.Moderate
		if weight == "?" {
			want = matching.Low
		}
		if code != 0 || stderr != "" || got.Confidence != want || got.Obtained.ByteCount != len(data) || *got.Actual.Family != "Helvetica Neue" {
			t.Fatalf("confidence changed during obtaining: %d, %s, %q", code, out, stderr)
		}
		if weight == "?" && got.Actual.Weight != nil {
			t.Fatal("obtaining filled unknown catalog attributes")
		}
		code, out, stderr = invoke(t, h, "obtain", "--descriptor", file)
		if code != 0 || stderr != "" || !strings.Contains(out, "Obtained: ") || !strings.Contains(out, "Source: fontconfig / filesystem") || strings.Contains(out, "Exported:") {
			t.Fatalf("text obtain: %d, %q, %q", code, out, stderr)
		}
	}
}

func TestObtainCLIFailuresAreNotSuccessfulMatches(t *testing.T) {
	variable := bytes.Clone(goregular.TTF)
	copy(variable[12:], "fvar")
	invalid := bytes.Clone(goregular.TTF)
	binary.BigEndian.PutUint32(invalid[20:], 0xffffffff)
	for _, operation := range []string{"obtain", "export"} {
		for _, badData := range [][]byte{nil, []byte("ttcf"), []byte("wOFF"), variable, invalid} {
			h, _, fonts := cliFixture(fcCatalog)
			fonts.FS = fstest.MapFS{"arial.ttf": &fstest.MapFile{Data: goregular.TTF}}
			if badData != nil {
				fonts.FS.(fstest.MapFS)["neue.ttf"] = &fstest.MapFile{Data: badData}
			}
			dir := t.TempDir()
			args := []string{operation, "--family", "Helvetica", "--family", "Arial", "--weight", "400", "--weight", "semi", "--json"}
			if operation == "export" {
				args = append(args, "--output", filepath.Join(dir, "chosen.ttf"))
			}
			code, out, stderr := invoke(t, h, args...)
			if code != 2 || out != "" || stderr == "" || fonts.reads.Load() != 1 {
				t.Fatalf("failed obtaining concealed/retried: %d, %q, %q, reads=%d", code, out, stderr, fonts.reads.Load())
			}
			files, _ := os.ReadDir(dir)
			if len(files) != 0 {
				t.Fatalf("failed obtaining left files: %v", files)
			}
		}
	}
	// find remains catalog-only for the same resource that obtaining rejects.
	h, _, fonts := cliFixture(fcCatalog)
	code, out, stderr := invoke(t, h, "find", "--family", "Helvetica", "--json")
	if code != 0 || stderr != "" || fonts.reads.Load() != 0 || jsonReport(t, out).Obtained != nil {
		t.Fatalf("find semantics changed: %d, %s, %q", code, out, stderr)
	}
}

func TestObtainCLIHelpNoMatchAndBadFlags(t *testing.T) {
	for _, operation := range []string{"obtain", "export"} {
		h, saved, fonts := cliFixture(fcCatalog)
		code, out, stderr := invoke(t, h, operation, "--help")
		if code != 0 || stderr != "" || !strings.Contains(out, "fontfind "+operation) || saved.reads.Load() != 0 || fonts.reads.Load() != 0 {
			t.Fatalf("help performed IO: %d, %q, %q", code, out, stderr)
		}
		dir := t.TempDir()
		args := []string{operation, "--family", "Missing", "--json"}
		if operation == "export" {
			args = append(args, "--output", filepath.Join(dir, "absent.ttf"))
		}
		code, out, stderr = invoke(t, h, args...)
		got := jsonReport(t, out)
		files, _ := os.ReadDir(dir)
		if code != 1 || stderr != "" || got.Confidence != matching.None || got.Obtained != nil || len(files) != 0 || fonts.reads.Load() != 0 {
			t.Fatalf("NONE performed obtaining/export: %d, %s, %q", code, out, stderr)
		}
	}
	for _, args := range [][]string{
		{"export", "--family", "Example"}, {"export", "--family", "Example", "--output", " "},
		{"obtain", "--family", "Example", "--output", "file.ttf"},
		{"obtain", "positional"}, {"export", "--output", "file.ttf", "--weight", "NaN"},
	} {
		h, _, fonts := cliFixture(fcCatalog)
		code, out, stderr := invoke(t, h, args...)
		if code != 2 || out != "" || stderr == "" || fonts.reads.Load() != 0 {
			t.Fatalf("invalid flags: %d, %q, %q", code, out, stderr)
		}
	}
}

func TestExportCLICollisionsAndReportFailure(t *testing.T) {
	h, _ := obtainCLIFixture(fontfind.ProviderFontconfig)
	file := writeFixture(t, "existing.ttf", "existing output")
	code, out, stderr := invoke(t, h, "export", "--family", "Example", "--output", file, "--json")
	data, _ := os.ReadFile(file)
	if code != 2 || out != "" || stderr == "" || string(data) != "existing output" {
		t.Fatalf("existing file clobbered: %d, %q, %q", code, out, stderr)
	}
	dir := t.TempDir()
	code, out, stderr = invoke(t, h, "export", "--family", "Example", "--output", filepath.Join(dir, "absent", "font.ttf"))
	entries, _ := os.ReadDir(dir)
	if code != 2 || out != "" || stderr == "" || len(entries) != 0 {
		t.Fatalf("missing parent created: %d, %q, %q", code, out, stderr)
	}
	file = filepath.Join(dir, "published.ttf")
	var errorsOut bytes.Buffer
	code = run(context.Background(), []string{"fontfind", "export", "--family", "Example", "--output", file, "--json"}, failingWriter{}, &errorsOut, h)
	data, err := os.ReadFile(file)
	if code != 2 || err != nil || !bytes.Equal(data, goregular.TTF) || !strings.Contains(errorsOut.String(), "font exported to") || !strings.Contains(errorsOut.String(), "report output failed") {
		t.Fatalf("published file hidden/removed after report error: %d, %q, %v", code, errorsOut.String(), err)
	}
	// Text export reports a distinct destination, leaving original provenance alone.
	code, out, stderr = invoke(t, h, "export", "--family", "Example", "--output", filepath.Join(dir, "text.ttf"))
	if code != 0 || stderr != "" || !strings.Contains(out, "Obtained: ") || !strings.Contains(out, "Exported: ") || strings.Contains(out, "Local path:") {
		t.Fatalf("text export report: %d, %q, %q", code, out, stderr)
	}
}

type cancelFontRead struct {
	fs.FS
	cancel context.CancelFunc
}

func (s cancelFontRead) ReadFile(name string) ([]byte, error) {
	data, err := fs.ReadFile(s.FS, name)
	s.cancel()
	return data, err
}

func TestExportCLICanceledReadDoesNotPublish(t *testing.T) {
	h, _ := obtainCLIFixture(fontfind.ProviderFontconfig)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h.dirs["/fonts"] = cancelFontRead{FS: fstest.MapFS{"face.dat": &fstest.MapFile{Data: goregular.TTF}}, cancel: cancel}
	dir := t.TempDir()
	var out, stderr bytes.Buffer
	code := run(ctx, []string{"fontfind", "export", "--family", "Example", "--output", filepath.Join(dir, "font.ttf")}, &out, &stderr, h)
	files, _ := os.ReadDir(dir)
	if code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), context.Canceled.Error()) || len(files) != 0 {
		t.Fatalf("canceled read exported: %d, %q, %q", code, out.String(), stderr.String())
	}
}

func TestObtainCLILocalResourceProvenance(t *testing.T) {
	dir := t.TempDir()
	fontPath := filepath.Join(dir, "source.ttf")
	catalogPath := filepath.Join(dir, "saved.txt")
	if err := os.WriteFile(fontPath, goregular.TTF, 0600); err != nil {
		t.Fatal(err)
	}
	quoted, _ := json.Marshal(fontPath)
	if err := os.WriteFile(catalogPath, []byte("fontfind-fontconfig-v1\n"+string(quoted[1:len(quoted)-1])+"\tExample\t80\t0\t0\tFalse\n"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr := invoke(t, nil, "export", "--catalog", "fontconfig:"+catalogPath, "--family", "Example", "--output", filepath.Join(dir, "export.ttf"), "--json")
	got := jsonReport(t, out)
	if code != 0 || stderr != "" || got.Resource.Path != "source.ttf" || got.Resource.LocalPath != fontPath || got.Resource.Origin != fontPath || got.Resource.Source != fontfind.SourceLocalFile {
		t.Fatalf("source/export conflated: %d, %s, %q", code, out, stderr)
	}
	if got.Obtained.ExportedPath == got.Resource.LocalPath {
		t.Fatal("export destination replaced source path")
	}
	if data, err := os.ReadFile(fontPath); err != nil || !bytes.Equal(data, goregular.TTF) {
		t.Fatalf("source changed: %v", err)
	}
}
