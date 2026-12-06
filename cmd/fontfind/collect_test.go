package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/collection"
	"github.com/npillmayer/fontfind/matching"
	"golang.org/x/image/font/gofont/goregular"
)

func collectionReport(t *testing.T, data string) collection.Result {
	t.Helper()
	var result collection.Result
	if err := json.Unmarshal([]byte(data), &result); err != nil {
		t.Fatalf("invalid collection report %q: %v", data, err)
	}
	return result
}
func collectCLIFixture() (*cliIO, *cliFS) {
	h, fonts := obtainCLIFixture(fontfind.ProviderFontconfig)
	h.dirs["requests"] = fstest.MapFS{"requirements.yaml": &fstest.MapFile{Data: []byte("default: {find: {name: [Example], weight: [regular]}}\nfallbacks: [{path: /fonts/face.dat}]\nrules: [{family: serif, weight: 700, slant: normal, path: /fonts/face.dat}]\n")}}
	return h, fonts
}

func TestCollectCLIReportsPortableProjectAndRepeatRun(t *testing.T) {
	h, fonts := collectCLIFixture()
	output := t.TempDir()
	args := []string{"collect", "--requirements", "requests/requirements.yaml", "--output", output, "--json"}
	code, out, stderr := invoke(t, h, args...)
	if code != 0 || stderr != "" {
		t.Fatal(code, out, stderr)
	}
	first := collectionReport(t, out)
	if first.Publication != collection.Published || len(first.Created) != 1 || len(first.Entries) != 3 || first.Entries[0].Source.LocalPath != "" || first.Entries[1].Match != nil || fonts.reads.Load() != 3 {
		t.Fatal(first, fonts.reads.Load())
	}
	mapping, err := os.ReadFile(first.MappingPath)
	if err != nil || !strings.Contains(string(mapping), "family: serif") || strings.Contains(string(mapping), "find:") {
		t.Fatal(string(mapping), err)
	}
	font, err := os.ReadFile(filepath.Join(output, first.Entries[0].Path))
	if err != nil || !bytes.Equal(font, goregular.TTF) {
		t.Fatal(err)
	}
	code, out, stderr = invoke(t, h, args...)
	if code != 0 || stderr != "" || collectionReport(t, out).Publication != collection.Unchanged {
		t.Fatal(code, out, stderr)
	}
	args = args[:len(args)-1]
	code, out, stderr = invoke(t, h, args...)
	if code != 0 || stderr != "" || !strings.Contains(out, "Collection unchanged") || !strings.Contains(out, "3 requirements") || !strings.Contains(out, "HIGH") || !strings.Contains(out, "source:") {
		t.Fatal(code, out, stderr)
	}
}

func TestCollectCLISavedMacOSAndWindowsCatalogs(t *testing.T) {
	for _, provider := range []fontfind.Provider{fontfind.ProviderMacOS, fontfind.ProviderWindows} {
		t.Run(string(provider), func(t *testing.T) {
			h, _ := obtainCLIFixture(provider)
			h.dirs["requests"] = fstest.MapFS{"requirements.yaml": &fstest.MapFile{Data: []byte("default: {find: {name: [Example], weight: [regular], slant: [upright]}}")}}
			code, out, stderr := invoke(t, h, "collect", "--requirements", "requests/requirements.yaml", "--output", t.TempDir(), "--json")
			if code != 0 || stderr != "" {
				t.Fatal(code, out, stderr)
			}
			result := collectionReport(t, out)
			if result.Entries[0].Source.Provider != provider || result.Entries[0].Source.LocalPath != "" || result.Entries[0].Match.Confidence != "HIGH" {
				t.Fatal(result)
			}
		})
	}
}

func TestCollectCLIHelpValidationAndNoMatch(t *testing.T) {
	h, fonts := collectCLIFixture()
	code, out, stderr := invoke(t, h, "collect", "--help")
	if code != 0 || stderr != "" || !strings.Contains(out, "--requirements") || !strings.Contains(out, "--prune") || fonts.reads.Load() != 0 {
		t.Fatal(code, out, stderr)
	}
	for _, extra := range [][]string{
		{"--timeout", "0"}, {"--fonttools-python", "python"}, {"--prepare", "--fonttools-python", ""},
		{"--cache-dir", ""}, {"--cache-app-key", ""}, {"--cache-dir", "cache", "--cache-app-key", "app"},
		{"--catalog", "bad"}, {"--catalog", "google:catalog.json", "--app-key", "app"}, {"--family", "Example"},
		{"--face", "0"}, {"--axis", "wght=700"}, {"--descriptor", "descriptor.json"}, {"unexpected"},
	} {
		output := filepath.Join(t.TempDir(), "project")
		args := append([]string{"collect", "--requirements", "requests/requirements.yaml", "--output", output}, extra...)
		code, out, stderr := invoke(t, h, args...)
		if code != 2 || out != "" || stderr == "" {
			t.Fatal(extra, code, out, stderr)
		}
		if _, err := os.Stat(output); !os.IsNotExist(err) {
			t.Fatal("bad flags created project", extra, err)
		}
	}
	for _, args := range [][]string{{"collect"}, {"collect", "--requirements", "r.yaml"}, {"collect", "--output", "out"}} {
		code, out, stderr := invoke(t, h, args...)
		if code != 2 || out != "" || stderr == "" {
			t.Fatal(code, out, stderr)
		}
	}
	h.dirs["requests"].(fstest.MapFS)["requirements.yaml"].Data = []byte("default: {find: {name: [Missing]}}")
	code, out, stderr = invoke(t, h, "collect", "--requirements", "requests/requirements.yaml", "--output", t.TempDir(), "--json")
	if code != 1 || out != "" || !strings.Contains(stderr, "default") || fonts.reads.Load() != 0 {
		t.Fatal(code, out, stderr)
	}
}

func TestCollectCLIExplicitPathsPreparationAndPruning(t *testing.T) {
	input := prepCLIFile(t, "collection.ttc")
	requirements := writeFixture(t, "requirements.yaml", "default:\n  path: "+input+"\n  face: 1\n")
	output := t.TempDir()
	args := []string{"collect", "--requirements", requirements, "--output", output, "--json"}
	code, out, stderr := invoke(t, nil, args...)
	if code != 2 || out != "" || !strings.Contains(stderr, "Prepare") {
		t.Fatal(code, out, stderr)
	}
	code, out, stderr = invoke(t, nil, append(args, "--prepare")...)
	if code != 0 || stderr != "" {
		t.Fatal(code, out, stderr)
	}
	first := collectionReport(t, out)
	if first.Entries[0].Preparation.Face != 1 || first.Entries[0].Source.LocalPath == "" || first.Entries[0].Match != nil {
		t.Fatal(first)
	}
	if err := os.WriteFile(requirements, []byte("default:\n  path: "+input+"\n  face: 3\n"), 0600); err != nil {
		t.Fatal(err)
	}
	code, out, stderr = invoke(t, nil, append(args, "--prepare", "--prune")...)
	if code != 0 || stderr != "" {
		t.Fatal(code, out, stderr)
	}
	second := collectionReport(t, out)
	if len(second.Pruned) != 1 || !strings.HasSuffix(second.Entries[0].Path, ".otf") {
		t.Fatal(second)
	}
	if _, err := os.Stat(filepath.Join(output, first.Entries[0].Path)); !os.IsNotExist(err) {
		t.Fatal("obsolete font not pruned", err)
	}
}

func TestCollectCLIVariableFontUsesExplicitControlledBackend(t *testing.T) {
	input := prepCLIFile(t, "collection.ttc")
	requirements := writeFixture(t, "requirements.yaml", "default:\n  path: "+input+"\n  face: 2\n  axes: {wght: 700, wdth: 125}\n")
	output := t.TempDir()
	instance, err := os.ReadFile(prepCLIFile(t, "instance-700-125.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	runner := func(ctx context.Context, program string, args ...string) ([]byte, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("no collection deadline")
		}
		if program != "controlled-python" {
			t.Fatal(program)
		}
		if slices.Contains(args, "--version") {
			return []byte("4.51.0"), nil
		}
		calls++
		if args[3] != "wdth=125" || args[4] != "wght=700" {
			t.Fatal(args)
		}
		return nil, os.WriteFile(args[6], instance, 0600)
	}
	code, out, stderr := invokePreparation(t, runner, "collect", "--requirements", requirements, "--output", output, "--prepare", "--fonttools-python", "controlled-python", "--json")
	if code != 0 || stderr != "" || calls != 1 || *collectionReport(t, out).Entries[0].Preparation.Actual.Weight != 700 {
		t.Fatal(code, out, stderr, calls)
	}
}

func TestCollectCLIGoogleDownloadAndOfflineReuse(t *testing.T) {
	catalog := writeFixture(t, "catalog.json", cliGoogleCatalog)
	requirements := writeFixture(t, "requirements.yaml", "default: {find: {name: [Example]}}")
	cache, output := t.TempDir(), t.TempDir()
	calls := 0
	client := &http.Client{Transport: cliGoogleTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != "https://fonts.gstatic.com/s/example/regular.ttf" {
			t.Fatal(req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(goregular.TTF))}, nil
	})}
	args := []string{"collect", "--requirements", requirements, "--catalog", "google:" + catalog, "--cache-dir", cache, "--output", output, "--json"}
	code, out, stderr := invokeGoogle(t, client, args...)
	if code != 2 || out != "" || calls != 0 {
		t.Fatal(code, out, stderr)
	}
	code, out, stderr = invokeGoogle(t, client, append(args, "--download")...)
	if code != 0 || stderr != "" || calls != 1 {
		t.Fatal(code, out, stderr)
	}
	got := collectionReport(t, out)
	if got.Entries[0].Resource.Source != fontfind.SourceDownloadCache || got.Entries[0].Source.Source != fontfind.SourceRemote {
		t.Fatal(got)
	}
	client.Transport = cliGoogleTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("offline reuse contacted network")
		return nil, fs.ErrPermission
	})
	code, out, stderr = invokeGoogle(t, client, args...)
	if code != 0 || stderr != "" || collectionReport(t, out).Publication != collection.Unchanged || !*collectionReport(t, out).Entries[0].CacheHit {
		t.Fatal(code, out, stderr)
	}
}

func TestCollectCLIReportFailureAfterPublicationAndInputProtection(t *testing.T) {
	h, _ := collectCLIFixture()
	output := t.TempDir()
	var stderr bytes.Buffer
	code := run(context.Background(), []string{"fontfind", "collect", "--requirements", "requests/requirements.yaml", "--output", output, "--json"}, failingWriter{}, &stderr, h)
	if code != 2 || !strings.Contains(stderr.String(), "published") || !strings.Contains(stderr.String(), "report output failed") {
		t.Fatal(code, stderr.String())
	}
	if _, err := os.Stat(filepath.Join(output, "fonts.yaml")); err != nil {
		t.Fatal("published mapping lost", err)
	}
	// An existing input named fonts.yaml must not be mistaken for generated output.
	input := filepath.Join(t.TempDir(), "fonts.yaml")
	contents := []byte("default: {path: /fonts/face.dat}")
	if err := os.WriteFile(input, contents, 0600); err != nil {
		t.Fatal(err)
	}
	code, out, errors := invoke(t, nil, "collect", "--requirements", input, "--output", filepath.Dir(input))
	after, err := os.ReadFile(input)
	if code != 2 || out != "" || errors == "" || err != nil || !bytes.Equal(after, contents) {
		t.Fatal(code, out, errors, err)
	}
}

// Make the exclusive lock nonempty during catalog reading to inject a portable
// unlock failure, without depending on host permissions or installed fonts.
type collectLockFailureIO struct {
	*cliIO
	lock string
	t    *testing.T
}

func (h *collectLockFailureIO) DirFS(name string) fs.FS {
	if filepath.Clean(name) == filepath.Join("config", "fontfind") {
		if err := os.WriteFile(filepath.Join(h.lock, "controlled-failure"), []byte("fault"), 0600); err != nil {
			h.t.Fatal(err)
		}
	}
	return h.cliIO.DirFS(name)
}

func TestCollectCLINoMatchWithCleanupFailureExitsOperationalError(t *testing.T) {
	h, _ := collectCLIFixture()
	h.dirs["requests"].(fstest.MapFS)["requirements.yaml"].Data = []byte("default: {find: {name: [Missing]}}")
	output := t.TempDir()
	args := []string{"collect", "--requirements", "requests/requirements.yaml", "--output", output}
	code, out, stderr := invoke(t, h, args...)
	if code != 1 || out != "" || !strings.Contains(stderr, collection.ErrNoMatch.Error()) {
		t.Fatal("ordinary no-match exit changed", code, out, stderr)
	}
	lock := filepath.Join(output, ".fontfind-collect.lock")
	injected := &collectLockFailureIO{cliIO: h, lock: lock, t: t}
	code, out, stderr = invoke(t, injected, args...)
	if code != 2 || out != "" || !strings.Contains(stderr, collection.ErrNoMatch.Error()) || !strings.Contains(stderr, ".fontfind-collect.lock") {
		t.Fatal("cleanup failure lost its operational exit status", code, out, stderr)
	}
	if _, err := os.Stat(filepath.Join(lock, "controlled-failure")); err != nil {
		t.Fatal("controlled lock failure was not exercised", err)
	}
	if _, err := os.Stat(filepath.Join(output, "fonts.yaml")); !os.IsNotExist(err) {
		t.Fatal("unsuccessful collection published a mapping", err)
	}
	code, out, stderr = invoke(t, injected, args...)
	if code != 2 || out != "" || !strings.Contains(stderr, collection.ErrBusy.Error()) {
		t.Fatal("leftover lock was silently stolen", code, out, stderr)
	}
}

func TestCollectCLITextIdentifiesSelectedAndPreparedFonts(t *testing.T) {
	t.Run("substring selection", func(t *testing.T) {
		h, _ := collectCLIFixture()
		h.dirs["requests"].(fstest.MapFS)["requirements.yaml"].Data = []byte("default: {find: {name: [Exam]}}")
		code, out, stderr := invoke(t, h, "collect", "--requirements", "requests/requirements.yaml", "--output", t.TempDir())
		if code != 0 || stderr != "" || !strings.Contains(out, "MODERATE") || !strings.Contains(out, `selected: family "Example", weight 400, slant upright`) {
			t.Fatal("selected actual metadata missing", code, out, stderr)
		}
	})
	t.Run("explicit prepared face", func(t *testing.T) {
		input := prepCLIFile(t, "collection.ttc")
		req := writeFixture(t, "requirements.yaml", "default:\n  path: "+input+"\n  face: 1\n")
		code, out, stderr := invoke(t, nil, "collect", "--requirements", req, "--output", t.TempDir(), "--prepare")
		if code != 0 || stderr != "" || !strings.Contains(out, `prepared: family "Fixture Second", weight 700, slant upright`) || strings.Contains(out, "selected:") || strings.Contains(out, "HIGH") {
			t.Fatal("prepared metadata missing or fabricated match", code, out, stderr)
		}
	})
}

func TestCollectionNoMatchClassificationPreservesOtherCauses(t *testing.T) {
	noMatch := fmt.Errorf("rules[2]: %w", collection.ErrNoMatch)
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"wrapped", noMatch, true},
		{"joined nil cleanup", errors.Join(noMatch, nil), true},
		{"nested matches only", fmt.Errorf("collect: %w", errors.Join(noMatch, errors.Join(collection.ErrNoMatch))), true},
		{"cleanup after", errors.Join(noMatch, fs.ErrPermission), false},
		{"cleanup before", errors.Join(fs.ErrPermission, noMatch), false},
		{"nested cleanup", fmt.Errorf("collect: %w", errors.Join(noMatch, fmt.Errorf("unlock: %w", fs.ErrPermission))), false},
		{"cancellation", errors.Join(noMatch, context.Canceled), false},
		{"unsupported", errors.Join(noMatch, fontfind.ErrUnsupported), false},
		{"operational only", fs.ErrPermission, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := collectionNoMatchOnly(tc.err); got != tc.want {
				t.Fatal("wrong no-match classification", got, tc.err)
			}
		})
	}
}

func TestCollectCLINoMatchDiagnosticFailureExitsOperationalError(t *testing.T) {
	h, _ := collectCLIFixture()
	h.dirs["requests"].(fstest.MapFS)["requirements.yaml"].Data = []byte("default: {find: {name: [Missing]}}")
	var out bytes.Buffer
	code := run(context.Background(), []string{"fontfind", "collect", "--requirements", "requests/requirements.yaml", "--output", t.TempDir()}, &out, failingWriter{}, h)
	if code != 2 || out.Len() != 0 {
		t.Fatal("diagnostic write failure classified as ordinary no-match", code, out.String())
	}
}

func TestCollectionTextKeepsSelectedPreparedAndUnknownMetadataSeparate(t *testing.T) {
	family, preparedFamily := "Catalog Family", "Prepared Family"
	weight, slant := 400.5, fontfind.SlantItalic
	result := collection.Result{Publication: collection.Published, MappingPath: "project/fonts.yaml", Entries: []collection.Entry{
		{Requirement: "default", Path: "fonts/a.ttf", Match: &collection.Selection{Confidence: matching.Low, Actual: collection.Actual{Family: &family}}, Preparation: &collection.Preparation{Actual: collection.Actual{Family: &preparedFamily, Weight: &weight, Slant: &slant}}},
		{Requirement: "rules[0]", Path: "fonts/b.ttf", Match: &collection.Selection{Confidence: matching.Low}},
		{Requirement: "fallbacks[0]", Path: "fonts/c.ttf", Source: collection.Resource{Origin: "NotKnown-Bold.ttf"}},
	}}
	var out bytes.Buffer
	if err := printCollection(&out, result, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`selected: family "Catalog Family", weight unknown, slant unknown`,
		`prepared: family "Prepared Family", weight 400.5, slant italic`,
		`selected: family unknown, weight unknown, slant unknown`,
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("missing %q in %s", want, out.String())
		}
	}
	if strings.Count(out.String(), "selected:") != 2 || strings.Count(out.String(), "prepared:") != 1 || strings.Contains(out.String(), "HIGH") {
		t.Fatal("fabricated or conflated metadata", out.String())
	}
}
