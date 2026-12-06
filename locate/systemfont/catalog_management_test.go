package systemfont

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

type catalogOnlyIO struct {
	fsys    fs.FS
	dirs    []string
	readAll int
	readErr error
}

func (h *catalogOnlyIO) UserConfigDir() (string, error) { panic("unexpected config discovery") }
func (h *catalogOnlyIO) DirFS(dir string) fs.FS {
	h.dirs = append(h.dirs, dir)
	if filepath.Clean(dir) == "catalogs" {
		return h.fsys
	}
	return fstest.MapFS{}
}
func (h *catalogOnlyIO) ReadAll(r io.Reader) ([]byte, error) {
	h.readAll++
	if h.readErr != nil {
		return nil, h.readErr
	}
	return io.ReadAll(r)
}

func managementSource(data []byte, openOnly bool) (*catalogOnlyIO, *readProbe) {
	p := &readProbe{fsys: fstest.MapFS{"saved": &fstest.MapFile{Data: data}}}
	h := &catalogOnlyIO{fsys: p}
	if openOnly {
		h.fsys = struct{ fs.FS }{p}
	}
	return h, p
}

func managementFixture(t *testing.T, provider fontfind.Provider) []byte {
	t.Helper()
	switch provider {
	case fontfind.ProviderFontconfig:
		return []byte(fontconfigHeader + "\n/virtual/regular.ttf\tExample\t80\t0\t0\tFalse\n/virtual/collection.ttc\tExample\t200\t100\t1\tFalse\n")
	case fontfind.ProviderMacOS:
		return []byte(`{"SPFontsDataType":[{"path":"/virtual/regular.ttf","enabled":"yes","valid":"yes","typefaces":[{"_name":"Example-Regular","family":"Example","enabled":"yes","valid":"yes"},{"family":"Disabled","enabled":"no","valid":"yes"}]},{"path":"/virtual/collection.ttc","enabled":"yes","valid":"yes","typefaces":[{"_name":"Example-Bold","family":"Example","enabled":"yes","valid":"yes"}]}]}`)
	case fontfind.ProviderWindows:
		a := windowsFixtureFace(`C:\Fonts\regular.ttf`, "Example", 400, fontfind.SlantUpright)
		b := windowsFixtureFace(`C:\Fonts\collection.ttc`, "Example", 700, fontfind.SlantItalic)
		b.Scope = "User"
		data, err := json.Marshal(windowsCatalog{Version: 1, Complete: winPtr(true), Fonts: []windowsFace{a, b}})
		if err != nil {
			t.Fatal(err)
		}
		return append([]byte{0xef, 0xbb, 0xbf}, data...)
	case fontfind.ProviderGoogleFonts:
		return []byte(`{"items":[{"family":"Example","version":"v1","variants":["regular","700italic"],"files":{"regular":"http://fonts.gstatic.com/s/example/v1/regular.ttf","700italic":"https://fonts.gstatic.com/s/example/v1/bold.woff2"}}]}`)
	}
	t.Fatal("unexpected provider")
	return nil
}

var managementProviders = []fontfind.Provider{fontfind.ProviderFontconfig, fontfind.ProviderMacOS, fontfind.ProviderWindows, fontfind.ProviderGoogleFonts}

func TestInspectAndImportCatalogsPreserveReaderSemantics(t *testing.T) {
	for _, provider := range managementProviders {
		for _, openOnly := range []bool{false, true} {
			t.Run(string(provider)+map[bool]string{false: "/ReadFile", true: "/Open"}[openOnly], func(t *testing.T) {
				data := managementFixture(t, provider)
				h, probe := managementSource(data, openOnly)
				source := CatalogSource{provider, filepath.Join("catalogs", "saved")}
				got, err := InspectCatalog(nil, source, h)
				if err != nil || got.Provider != provider || got.Path != source.Path || len(got.Records) != 2 {
					t.Fatalf("inspection: %+v, %v", got, err)
				}
				unsupported := 0
				for _, row := range got.Records {
					if row.Attributes.Family != "Example" {
						t.Fatalf("invented family: %+v", row)
					}
					if errors.Is(row.Problem, fontfind.ErrUnsupported) {
						unsupported++
					}
					if provider == fontfind.ProviderMacOS {
						if row.Attributes.Weight != 0 || row.Attributes.Slant != "" || row.TypefaceName == "" || row.Problem == nil {
							t.Fatalf("invented Mac metadata: %+v", row)
						}
					} else if row.Attributes.Weight == 0 || row.Attributes.Slant == "" {
						t.Fatalf("lost numeric metadata: %+v", row)
					}
					if provider == fontfind.ProviderGoogleFonts && strings.HasSuffix(row.Resource, "regular.ttf") && !strings.HasPrefix(row.Resource, "http:") {
						t.Fatalf("changed original URL: %+v", row)
					}
					if provider == fontfind.ProviderWindows && row.Scope == 0 {
						t.Fatal("lost scope")
					}
				}
				if unsupported != 1 {
					t.Fatalf("lost unsupported entry: %+v", got)
				}
				// Fresh parsing, including macOS map iteration, must report stable order.
				for range 10 {
					again, err := InspectCatalog(nil, source, h)
					if err != nil || !reflect.DeepEqual(got, again) {
						t.Fatalf("unstable inspection: %+v, %v", again, err)
					}
				}
				root := t.TempDir()
				subdir, name := "fontconfig", "fontlist.txt"
				switch provider {
				case fontfind.ProviderMacOS:
					subdir, name = "macos", "fonts.json"
				case fontfind.ProviderWindows:
					subdir, name = "windows", "fonts.json"
				case fontfind.ProviderGoogleFonts:
					subdir, name = "google", "fonts.json"
				}
				destination := filepath.Join(root, "app", subdir, name)
				for range 2 {
					result, err := ImportCatalog(nil, ImportOptions{Source: source, OutputPath: destination}, h)
					if err != nil || result.Provider != provider || result.Entries != 2 || !filepath.IsAbs(result.Path) {
						t.Fatalf("import: %+v, %v", result, err)
					}
					assertCatalogFile(t, destination, data)
				}
				if len(h.dirs) != 13 || (openOnly && (probe.opens != 13 || h.readAll != 13 || probe.readFiles != 0)) || (!openOnly && (probe.readFiles != 13 || probe.opens != 0 || h.readAll != 0)) {
					t.Fatalf("wrong IO dispatch: %+v, %+v", h, probe)
				}
				for _, dir := range h.dirs {
					if filepath.Clean(dir) != "catalogs" {
						t.Fatalf("opened font directory %q", dir)
					}
				}
				if provider != fontfind.ProviderGoogleFonts {
					f, err := FindStrict("app", &catalogOSIO{config: root})(nil, fontfind.Request{Family: "Example", Weight: 400, Slant: fontfind.SlantUpright})
					if !errors.Is(err, fontfind.ErrUnsupported) || f.Path() != "" {
						t.Fatalf("import weakened strict rejection: %v", err)
					}
				}
				// Matching must still reject the unsupported sibling after import.
				result, err := MatchCatalogs(nil, matchRequest("Example"), MatchOptions{Catalogs: []CatalogSource{{provider, destination}}}, nil)
				if !errors.Is(err, fontfind.ErrUnsupported) || result.Confidence != matching.None {
					t.Fatalf("import weakened matching: %+v, %v", result, err)
				}
			})
		}
	}
}

func TestCatalogInspectionUnknownAndAliases(t *testing.T) {
	for _, data := range []string{"/virtual/regular.ttf: Example:style=Bold Italic\n", fontconfigHeader + "\n/virtual/regular.ttf\tExample\t?\t?\t0\tFalse\n"} {
		h, _ := managementSource([]byte(data), false)
		got, err := InspectCatalog(nil, CatalogSource{fontfind.ProviderFontconfig, "catalogs/saved"}, h)
		if err != nil || len(got.Records) != 1 || got.Records[0].Attributes != (fontfind.Attributes{Family: "Example"}) || !errors.Is(got.Records[0].Problem, fontfind.ErrUnverified) {
			t.Fatalf("unknown metadata upgraded: %+v, %v", got, err)
		}
	}
	a := windowsFixtureFace(`C:\Fonts\regular.ttf`, "Example", 400, fontfind.SlantUpright)
	a.FamilyNames = append(a.FamilyNames, windowsFamilyName{Language: "de", Name: "Beispiel"})
	b := a
	b.Scope = "User"
	data, _ := json.Marshal(windowsCatalog{Version: 1, Complete: winPtr(true), Fonts: []windowsFace{a, b}})
	h, _ := managementSource(data, false)
	got, err := InspectCatalog(nil, CatalogSource{fontfind.ProviderWindows, "catalogs/saved"}, h)
	if err != nil || len(got.Records) != 4 {
		t.Fatalf("aliases: %+v, %v", got, err)
	}
	for _, row := range got.Records {
		if row.Scope != fontfind.ScopeSystem|fontfind.ScopeUser || row.Problem != nil {
			t.Fatalf("scope/support changed: %+v", row)
		}
	}
}

func TestCatalogManagementValidationAndReadFailures(t *testing.T) {
	for _, mode := range []string{"malformed", "incomplete", "provider", "empty path", "missing", "ReadFile", "Open", "ReadAll", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			source := CatalogSource{fontfind.ProviderWindows, "catalogs/saved"}
			data := []byte(`{"Version":1,"Complete":true,"Fonts":[]}`)
			want := fontfind.ErrInvalidCatalog
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "malformed":
				data = []byte("invalid")
			case "incomplete":
				data = []byte(`{"Version":1,"Complete":false,"Fonts":[]}`)
				want = fontfind.ErrUnverified
			case "provider":
				source.Provider = fontfind.ProviderDirectory
				want = fontfind.ErrInvalidRequest
			case "empty path":
				source.Path = " "
				want = fontfind.ErrInvalidRequest
			case "missing":
				source.Path = "catalogs/missing"
				want = fs.ErrNotExist
			case "ReadFile", "Open", "ReadAll":
				want = fs.ErrPermission
			case "cancel":
				cancel()
				want = context.Canceled
			}
			h, p := managementSource(data, mode == "Open" || mode == "ReadAll")
			if mode == "ReadFile" || mode == "Open" {
				p.err = fs.ErrPermission
			}
			if mode == "ReadAll" {
				h.readErr = fs.ErrPermission
			}
			destination := filepath.Join(t.TempDir(), "catalog")
			old := []byte("old catalog")
			if err := os.WriteFile(destination, old, 0600); err != nil {
				t.Fatal(err)
			}
			got, err := InspectCatalog(ctx, source, h)
			if !errors.Is(err, want) || !reflect.DeepEqual(got, CatalogInspection{}) {
				t.Fatalf("inspect: %+v, %v", got, err)
			}
			imported, err := ImportCatalog(ctx, ImportOptions{Source: source, OutputPath: destination}, h)
			if !errors.Is(err, want) || imported != (ImportResult{}) {
				t.Fatalf("import: %+v, %v", imported, err)
			}
			assertCatalogFile(t, destination, old)
			if mode == "provider" || mode == "empty path" || mode == "cancel" {
				if len(h.dirs) != 0 {
					t.Fatal("read before validation/cancellation")
				}
			}
			if mode == "malformed" || mode == "missing" {
				var detail *fontfind.LookupError
				if !errors.As(err, &detail) || detail.Provider != source.Provider || detail.Path != source.Path {
					t.Fatalf("lost source identity: %v", err)
				}
			}
		})
	}
}

func TestImportEmptyCatalogsDefaultDestinationsAndSameFile(t *testing.T) {
	config := setRefreshConfig(t)
	for _, tc := range []struct {
		provider           fontfind.Provider
		data, subdir, name string
	}{
		{fontfind.ProviderFontconfig, fontconfigHeader + "\n", "fontconfig", "fontlist.txt"},
		{fontfind.ProviderMacOS, `{"SPFontsDataType":[]}`, "macos", "fonts.json"},
		{fontfind.ProviderWindows, `{"Version":1,"Complete":true,"Fonts":[]}`, "windows", "fonts.json"},
		{fontfind.ProviderGoogleFonts, `{"items":[]}`, "google", "fonts.json"},
	} {
		for _, app := range []string{"", "chosen"} {
			h, _ := managementSource([]byte(tc.data), false)
			result, err := ImportCatalog(nil, ImportOptions{Source: CatalogSource{tc.provider, "catalogs/saved"}, AppKey: app}, h)
			key := app
			if key == "" {
				key = "fontfind"
			}
			want, resolveErr := filepath.EvalSymlinks(filepath.Join(config, key, tc.subdir, tc.name))
			if err != nil || resolveErr != nil || result.Path != want || result.Entries != 0 {
				t.Fatalf("default import: %+v, %v, %v", result, err, resolveErr)
			}
			source := CatalogSource{tc.provider, result.Path}
			if _, err := ImportCatalog(nil, ImportOptions{Source: source, OutputPath: result.Path}, nil); err != nil {
				t.Fatal(err)
			}
			got, err := InspectCatalog(nil, source, nil)
			if err != nil || got.Records == nil || len(got.Records) != 0 {
				t.Fatalf("empty inspection: %+v, %v", got, err)
			}
			assertCatalogFile(t, result.Path, []byte(tc.data))
		}
	}
}

func TestImportInvalidDestinationsDoNotRead(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	if err := os.WriteFile(file, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	for _, opts := range []ImportOptions{
		{OutputPath: file, AppKey: "app"}, {AppKey: "../bad"}, {OutputPath: " "}, {OutputPath: root}, {OutputPath: link},
	} {
		opts.Source = CatalogSource{fontfind.ProviderFontconfig, "catalogs/saved"}
		h, _ := managementSource([]byte(fontconfigHeader+"\n"), false)
		got, err := ImportCatalog(nil, opts, h)
		if err == nil || got != (ImportResult{}) || len(h.dirs) != 0 {
			t.Fatalf("bad destination read/published: %+v, %v", got, err)
		}
	}
	data, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(data, []byte("old")) {
		t.Fatalf("symlink target changed: %q, %v", data, err)
	}
}

type catalogReadFunc struct {
	fs.FS
	read func(string) ([]byte, error)
}

func (f catalogReadFunc) ReadFile(name string) ([]byte, error) { return f.read(name) }

type catalogCloseFS struct {
	fs.FS
	closed *int
	err    error
}

func (f catalogCloseFS) Open(name string) (fs.File, error) {
	file, err := f.FS.Open(name)
	if err != nil {
		return nil, err
	}
	return catalogCloseFile{file, f.closed, f.err}, nil
}

type catalogCloseFile struct {
	fs.File
	closed *int
	err    error
}

func (f catalogCloseFile) Close() error {
	*f.closed++
	return errors.Join(f.File.Close(), f.err)
}

func TestCatalogManagementReadOwnershipClosureAndCancellation(t *testing.T) {
	for _, operation := range []string{"inspect", "import"} {
		for _, readFails := range []bool{false, true} {
			t.Run(operation+map[bool]string{false: "/close", true: "/read and close"}[readFails], func(t *testing.T) {
				closed := 0
				closeErr := errors.New("controlled close failure")
				h := &catalogOnlyIO{fsys: catalogCloseFS{fstest.MapFS{"saved": &fstest.MapFile{Data: []byte(fontconfigHeader + "\n")}}, &closed, closeErr}}
				if readFails {
					h.readErr = io.ErrUnexpectedEOF
				}
				source := CatalogSource{fontfind.ProviderFontconfig, "catalogs/saved"}
				destination := filepath.Join(t.TempDir(), "catalog")
				if err := os.WriteFile(destination, []byte("old"), 0600); err != nil {
					t.Fatal(err)
				}
				var err error
				if operation == "inspect" {
					_, err = InspectCatalog(nil, source, h)
				} else {
					_, err = ImportCatalog(nil, ImportOptions{Source: source, OutputPath: destination}, h)
				}
				if !errors.Is(err, closeErr) || (readFails && !errors.Is(err, io.ErrUnexpectedEOF)) || closed != 1 {
					t.Fatalf("lost error or close: %v, closes=%d", err, closed)
				}
				assertCatalogFile(t, destination, []byte("old"))
			})
		}
		ctx, cancel := context.WithCancel(context.Background())
		h := &catalogOnlyIO{fsys: catalogReadFunc{FS: fstest.MapFS{}, read: func(string) ([]byte, error) { cancel(); return []byte(fontconfigHeader + "\n"), nil }}}
		source := CatalogSource{fontfind.ProviderFontconfig, "catalogs/saved"}
		destination := filepath.Join(t.TempDir(), "catalog")
		var err error
		if operation == "inspect" {
			_, err = InspectCatalog(ctx, source, h)
		} else {
			_, err = ImportCatalog(ctx, ImportOptions{Source: source, OutputPath: destination}, h)
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ignored read cancellation: %v", err)
		}
		if _, err := os.Stat(destination); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("published canceled read: %v", err)
		}
	}
	data := []byte(fontconfigHeader + "\n/virtual/font.ttf\tExample\t80\t0\t0\tFalse\n")
	want := bytes.Clone(data)
	h := &catalogOnlyIO{fsys: catalogReadFunc{FS: fstest.MapFS{}, read: func(string) ([]byte, error) { return data, nil }}}
	ops := diskRefreshOps()
	ops.createTemp = func(dir, pattern string) (refreshFile, error) {
		// Mutating caller-owned bytes after validation must not change publication.
		clear(data)
		return os.CreateTemp(dir, pattern)
	}
	destination := filepath.Join(t.TempDir(), "catalog")
	result, err := importCatalog(nil, ImportOptions{Source: CatalogSource{fontfind.ProviderFontconfig, "catalogs/saved"}, OutputPath: destination}, h, ops)
	if err != nil || result.Entries != 1 {
		t.Fatalf("owned import: %+v, %v", result, err)
	}
	assertCatalogFile(t, destination, want)
}
