package systemfont

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

func refreshFixture(t *testing.T, provider fontfind.Provider) []byte {
	t.Helper()
	root := t.TempDir()
	faces := []faceFixture{{filepath.Join(root, "regular.ttf"), "Example", 400, fontfind.SlantUpright}, {filepath.Join(root, "collection.ttc"), "Example", 600, fontfind.SlantUpright}}
	if provider == fontfind.ProviderWindows {
		a := windowsFixtureFace(`C:\Fonts\regular.ttf`, "Example", 400, fontfind.SlantUpright)
		b := windowsFixtureFace(`C:\Fonts\collection.ttc`, "Example", 600, fontfind.SlantUpright)
		data, err := json.Marshal(windowsCatalog{Version: 1, Complete: winPtr(true), Fonts: []windowsFace{a, b}})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if provider == fontfind.ProviderMacOS {
		if err := os.WriteFile(faces[0].file, fixtureBytes(faces[0]), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return catalogBytes(provider, faces)
}

func fakeRefresh(t *testing.T, provider fontfind.Provider, data []byte, stage *string) CommandRunner {
	t.Helper()
	return func(ctx context.Context, program string, args ...string) ([]byte, error) {
		t.Helper()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch provider {
		case fontfind.ProviderFontconfig:
			want := []string{`--format=%{file|cescape}\t%{family[0]|cescape}\t%{weight}\t%{slant}\t%{index}\t%{variable}\n`}
			if program != "fc-list" || !reflect.DeepEqual(args, want) {
				t.Fatalf("fc-list command: %q %q", program, args)
			}
			return bytes.TrimPrefix(data, []byte(fontconfigHeader+"\n")), nil
		case fontfind.ProviderMacOS:
			if program != "system_profiler" || !reflect.DeepEqual(args, []string{"-json", "SPFontsDataType", "-detailLevel", "full"}) {
				t.Fatalf("system_profiler command: %q %q", program, args)
			}
			return data, nil
		case fontfind.ProviderWindows:
			if program != "powershell.exe" || len(args) != 6 || !reflect.DeepEqual(args[:3], []string{"-NoProfile", "-NonInteractive", "-File"}) || args[4] != "-OutputPath" {
				t.Fatalf("PowerShell command: %q %q", program, args)
			}
			if !filepath.IsAbs(args[3]) || filepath.Base(args[3]) != "export-windows-fonts.ps1" || filepath.Dir(args[3]) != filepath.Dir(args[5]) {
				t.Fatalf("exporter not staged with output: %q", args)
			}
			*stage = filepath.Dir(args[3])
			for _, name := range []string{"export-windows-fonts.ps1", "WindowsFontCatalog.psm1"} {
				packaged, err := os.ReadFile(filepath.Join(*stage, name))
				if err != nil || len(packaged) == 0 {
					t.Fatalf("missing embedded exporter asset: %s, %v", name, err)
				}
			}
			if err := os.WriteFile(args[5], data, 0600); err != nil {
				return nil, err
			}
			return []byte("diagnostic stdout must never become catalog data"), nil
		}
		t.Fatal("unexpected provider")
		return nil, nil
	}
}

func assertCatalogFile(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("catalog changed unexpectedly: %q, %v", got, err)
	}
	files, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(files) != 1 || files[0].Name() != filepath.Base(path) {
		t.Fatalf("refresh artifacts: %v, %v", files, err)
	}
}

func TestRefreshCatalogProvidersPreserveUnsupportedCandidates(t *testing.T) {
	for _, provider := range []fontfind.Provider{fontfind.ProviderFontconfig, fontfind.ProviderMacOS, fontfind.ProviderWindows} {
		t.Run(string(provider), func(t *testing.T) {
			root := t.TempDir()
			subdir, name := "fontconfig", "fontlist.txt"
			if provider == fontfind.ProviderMacOS {
				subdir, name = "macos", "fonts.json"
			} else if provider == fontfind.ProviderWindows {
				subdir, name = "windows", "fonts.json"
			}
			destination := filepath.Join(root, "app", subdir, name)
			data := refreshFixture(t, provider)
			stage := ""
			for range 2 { // initial creation and explicit replacement
				got, err := RefreshCatalog(nil, RefreshOptions{Provider: provider, OutputPath: destination}, fakeRefresh(t, provider, data, &stage))
				if err != nil || got.Provider != provider || got.Entries != 2 || !filepath.IsAbs(got.Path) {
					t.Fatalf("refresh: %+v, %v", got, err)
				}
				assertCatalogFile(t, destination, data)
				if stage != "" {
					if _, err := os.Stat(stage); !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("Windows staging leaked: %v", err)
					}
				}
			}
			f, err := FindStrict("app", &catalogOSIO{config: root})(nil, fontfind.Request{Family: "Example", Weight: 400, Slant: fontfind.SlantUpright})
			if !errors.Is(err, fontfind.ErrUnsupported) || f.Path() != "" {
				t.Fatalf("refresh removed unsupported candidates: %v", err)
			}
			got, err := MatchCatalogs(nil, matchRequest("Example"), MatchOptions{Catalogs: []CatalogSource{{provider, destination}}}, nil)
			if !errors.Is(err, fontfind.ErrUnsupported) || got.Confidence != matching.None {
				t.Fatalf("new matcher lost rejection: %+v, %v", got, err)
			}
		})
	}
}

func TestRefreshFailurePreservesPreviousCatalog(t *testing.T) {
	for _, provider := range []fontfind.Provider{fontfind.ProviderFontconfig, fontfind.ProviderMacOS, fontfind.ProviderWindows} {
		for _, mode := range []string{"command", "malformed", "cancel", "missing Windows output", "incomplete Windows"} {
			if strings.Contains(mode, "Windows") && provider != fontfind.ProviderWindows {
				continue
			}
			t.Run(string(provider)+"/"+mode, func(t *testing.T) {
				destination := filepath.Join(t.TempDir(), "catalog")
				old := []byte("previous catalog")
				if err := os.WriteFile(destination, old, 0600); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				data := refreshFixture(t, provider)
				want := fontfind.ErrInvalidCatalog
				if mode == "malformed" {
					data = []byte("partial or invalid export")
				} else if mode == "incomplete Windows" {
					data = []byte(`{"Version":1,"Complete":false,"Fonts":[]}`)
					want = fontfind.ErrUnverified
				}
				stage := ""
				base := fakeRefresh(t, provider, data, &stage)
				runner := func(ctx context.Context, name string, args ...string) ([]byte, error) {
					assertCatalogFile(t, destination, old)
					if mode == "missing Windows output" {
						stage = filepath.Dir(args[3])
						return data, nil // stdout is not the Windows catalog
					}
					out, err := base(ctx, name, args...)
					if mode == "command" {
						return out, fs.ErrPermission // may leave partial staged Windows output
					}
					if mode == "cancel" {
						cancel()
					}
					return out, err
				}
				switch mode {
				case "command":
					want = fs.ErrPermission
				case "cancel":
					want = context.Canceled
				case "missing Windows output":
					want = fs.ErrNotExist
				}
				got, err := RefreshCatalog(ctx, RefreshOptions{Provider: provider, OutputPath: destination}, runner)
				var detail *fontfind.LookupError
				if got != (RefreshResult{}) || !errors.Is(err, want) || !errors.As(err, &detail) || detail.Provider != provider {
					t.Fatalf("refresh error: %+v, %v; want %v", got, err, want)
				}
				assertCatalogFile(t, destination, old)
				if stage != "" {
					if _, err := os.Stat(stage); !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("failed Windows staging leaked: %v", err)
					}
				}
			})
		}
	}
}

func setRefreshConfig(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	// Each platform's os.UserConfigDir receives a controlled destination.
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("APPDATA", root)
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestRefreshAppKeyEmptyCatalogAndCachedLocators(t *testing.T) {
	config := setRefreshConfig(t)
	data := catalogBytes(fontfind.ProviderFontconfig, []faceFixture{{"/fonts/old.ttf", "Old", 400, fontfind.SlantUpright}})
	stage := ""
	options := RefreshOptions{Provider: fontfind.ProviderFontconfig, AppKey: "app"}
	got, err := RefreshCatalog(nil, options, fakeRefresh(t, options.Provider, data, &stage))
	wantPath, pathErr := filepath.EvalSymlinks(filepath.Join(config, "app", "fontconfig", "fontlist.txt"))
	if err != nil || pathErr != nil || got.Path != wantPath {
		t.Fatalf("app-key destination: %+v, %v, %v", got, err, pathErr)
	}
	locator := FindStrict("app", nil)
	request := fontfind.Request{Family: "Old", Weight: 400, Slant: fontfind.SlantUpright}
	before, err := locator(nil, request)
	if err != nil || before.Path() != "old.ttf" {
		t.Fatalf("initial locator: %v", err)
	}
	_, err = RefreshCatalog(nil, options, fakeRefresh(t, options.Provider, []byte(fontconfigHeader+"\n"), &stage))
	if err != nil {
		t.Fatal(err)
	}
	stillCached, err := locator(nil, request)
	if err != nil || stillCached.Path() != "old.ttf" {
		t.Fatalf("refresh changed cached strict locator: %v", err)
	}
	_, err = FindStrict("app", nil)(nil, request)
	if !errors.Is(err, fontfind.ErrNotFound) {
		t.Fatalf("fresh strict locator did not reload empty catalog: %v", err)
	}
	result, err := MatchCatalogs(nil, matchRequest("Old"), MatchOptions{AppKey: "app"}, nil)
	if err != nil || result.Confidence != matching.None {
		t.Fatalf("matching adapter did not reload: %+v, %v", result, err)
	}
	for provider, empty := range map[fontfind.Provider][]byte{
		fontfind.ProviderFontconfig: []byte(fontconfigHeader + "\n"),
		fontfind.ProviderMacOS:      []byte(`{"SPFontsDataType":[]}`),
		fontfind.ProviderWindows:    []byte(`{"Version":1,"Complete":true,"Fonts":[]}`),
	} {
		got, err := RefreshCatalog(nil, RefreshOptions{Provider: provider}, fakeRefresh(t, provider, empty, &stage))
		if err != nil || got.Entries != 0 || !strings.Contains(got.Path, "fontfind") {
			t.Fatalf("default app key/empty catalog: %+v, %v", got, err)
		}
	}
}

func TestRefreshInvalidRequestsAndTargets(t *testing.T) {
	called := false
	runner := func(context.Context, string, ...string) ([]byte, error) { called = true; return nil, nil }
	for _, options := range []RefreshOptions{
		{}, {Provider: fontfind.ProviderGoogleFonts},
		{Provider: fontfind.ProviderFontconfig, AppKey: "app", OutputPath: "catalog"},
		{Provider: fontfind.ProviderFontconfig, AppKey: "../escape"},
		{Provider: fontfind.ProviderFontconfig, AppKey: `..\escape`},
		{Provider: fontfind.ProviderFontconfig, AppKey: "."},
		{Provider: fontfind.ProviderFontconfig, OutputPath: " "},
		{Provider: fontfind.ProviderFontconfig, OutputPath: "."},
		{Provider: fontfind.ProviderFontconfig, OutputPath: "bad\x00file"},
	} {
		got, err := RefreshCatalog(nil, options, runner)
		if !errors.Is(err, fontfind.ErrInvalidRequest) || got != (RefreshResult{}) || called {
			t.Fatalf("invalid refresh ran exporter: %+v, %v", got, err)
		}
	}
	dir := t.TempDir()
	paths := []string{dir}
	for _, target := range []string{filepath.Join(dir, "missing"), filepath.Join(dir, "regular")} {
		if filepath.Base(target) == "regular" {
			if err := os.WriteFile(target, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		link := target + ".link"
		if err := os.Symlink(target, link); err == nil {
			paths = append(paths, link)
		} else if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
	}
	for _, path := range paths {
		got, err := RefreshCatalog(nil, RefreshOptions{Provider: fontfind.ProviderFontconfig, OutputPath: path}, runner)
		if got != (RefreshResult{}) || !errors.Is(err, fs.ErrInvalid) || called {
			t.Fatalf("non-regular target accepted: %+v, %v", got, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := RefreshCatalog(ctx, RefreshOptions{Provider: fontfind.ProviderFontconfig, OutputPath: filepath.Join(dir, "new")}, runner); !errors.Is(err, context.Canceled) || called {
		t.Fatalf("pre-canceled refresh ran command: %v", err)
	}
	for _, provider := range []fontfind.Provider{fontfind.ProviderMacOS, fontfind.ProviderWindows} {
		if (provider == fontfind.ProviderMacOS && runtime.GOOS == "darwin") || (provider == fontfind.ProviderWindows && runtime.GOOS == "windows") {
			continue
		}
		if _, err := RefreshCatalog(nil, RefreshOptions{Provider: provider, OutputPath: filepath.Join(dir, "new")}, nil); !errors.Is(err, fontfind.ErrUnsupported) {
			t.Fatalf("wrong-platform default execution allowed: %v", err)
		}
	}
}

type faultyRefreshFile struct {
	*os.File
	write func([]byte) (int, error)
	sync  func() error
	close func() error
}

func (f *faultyRefreshFile) Write(p []byte) (int, error) {
	if f.write != nil {
		return f.write(p)
	}
	return f.File.Write(p)
}
func (f *faultyRefreshFile) Sync() error {
	if f.sync != nil {
		return f.sync()
	}
	return f.File.Sync()
}
func (f *faultyRefreshFile) Close() error {
	if f.close != nil {
		return f.close()
	}
	return f.File.Close()
}

func TestRefreshStagingAndPublicationFailures(t *testing.T) {
	for _, operation := range []string{"refresh", "import"} {
		for _, stage := range []string{"create", "write", "short", "sync", "close", "rename", "cancel write", "cancel sync", "cancel close", "cleanup"} {
			t.Run(operation+"/"+stage, func(t *testing.T) {
				destination := filepath.Join(t.TempDir(), "catalog")
				old := []byte("previous catalog")
				if err := os.WriteFile(destination, old, 0600); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				broken := errors.New("controlled refresh failure")
				ops := diskRefreshOps()
				ops.createTemp = func(dir, pattern string) (refreshFile, error) {
					if stage == "create" {
						return nil, broken
					}
					f, err := os.CreateTemp(dir, pattern)
					if err != nil {
						return nil, err
					}
					w := &faultyRefreshFile{File: f}
					switch stage {
					case "write":
						w.write = func(p []byte) (int, error) { n, _ := f.Write(p[:3]); return n, broken }
					case "short":
						w.write = func(p []byte) (int, error) { return f.Write(p[:3]) }
					case "sync":
						w.sync = func() error { return broken }
					case "close":
						w.close = func() error { return errors.Join(f.Close(), broken) }
					case "cancel write":
						w.write = func(p []byte) (int, error) { n, err := f.Write(p); cancel(); return n, err }
					case "cancel sync":
						w.sync = func() error { err := f.Sync(); cancel(); return err }
					case "cancel close":
						w.close = func() error { err := f.Close(); cancel(); return err }
					}
					return w, nil
				}
				ops.rename = func(string, string) error { return broken }
				if stage == "cleanup" {
					ops.remove = func(string) error { return fs.ErrPermission }
				}
				runner := func(context.Context, string, ...string) ([]byte, error) { return nil, nil }
				var got RefreshResult
				var err error
				if operation == "refresh" {
					got, err = refreshCatalog(ctx, RefreshOptions{Provider: fontfind.ProviderFontconfig, OutputPath: destination}, runner, ops)
				} else {
					host, _ := managementSource([]byte(fontconfigHeader+"\n"), false)
					var imported ImportResult
					imported, err = importCatalog(ctx, ImportOptions{Source: CatalogSource{fontfind.ProviderFontconfig, "catalogs/saved"}, OutputPath: destination}, host, ops)
					got = RefreshResult(imported)
				}
				want := broken
				if stage == "short" {
					want = io.ErrShortWrite
				} else if strings.HasPrefix(stage, "cancel") {
					want = context.Canceled
				}
				if got != (RefreshResult{}) || !errors.Is(err, want) {
					t.Fatalf("staging failure: %+v, %v", got, err)
				}
				if stage == "cleanup" {
					if !errors.Is(err, fs.ErrPermission) {
						t.Fatalf("cleanup error lost: %v", err)
					}
					data, _ := os.ReadFile(destination)
					if !bytes.Equal(data, old) {
						t.Fatal("old catalog changed")
					}
				} else {
					assertCatalogFile(t, destination, old)
				}
			})
		}
	}
}

func TestRefreshConcurrentPublicationAndLateCancellation(t *testing.T) {
	destination := filepath.Join(t.TempDir(), "catalog")
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			row := fmt.Sprintf("/fonts/%d.ttf\tExample\t80\t0\t0\tFalse\n", i)
			runner := func(context.Context, string, ...string) ([]byte, error) { return []byte(row), nil }
			if _, err := RefreshCatalog(nil, RefreshOptions{Provider: fontfind.ProviderFontconfig, OutputPath: destination}, runner); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := parseFontconfig(data)
	if err != nil || len(entries) != 1 {
		t.Fatalf("partial/interleaved catalog: %q, %v", data, err)
	}
	assertCatalogFile(t, destination, data)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ops := diskRefreshOps()
	ops.rename = func(from, to string) error {
		err := os.Rename(from, to)
		if err == nil {
			cancel()
		}
		return err
	}
	got, err := refreshCatalog(ctx, RefreshOptions{Provider: fontfind.ProviderFontconfig, OutputPath: destination}, func(context.Context, string, ...string) ([]byte, error) { return nil, nil }, ops)
	if err != nil || got.Path == "" || got.Entries != 0 {
		t.Fatalf("late cancellation hid publication: %+v, %v", got, err)
	}
	assertCatalogFile(t, destination, []byte(fontconfigHeader+"\n"))
}

func TestRefreshRelativeDestinationAndParentSymlinks(t *testing.T) {
	root := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rel, err := filepath.Rel(cwd, filepath.Join(root, "new", "catalog"))
	if err != nil {
		t.Fatal(err)
	}
	runner := func(context.Context, string, ...string) ([]byte, error) { return nil, nil }
	got, err := RefreshCatalog(nil, RefreshOptions{Provider: fontfind.ProviderFontconfig, OutputPath: rel}, runner)
	want, resolveErr := filepath.EvalSymlinks(filepath.Join(root, "new", "catalog"))
	if err != nil || resolveErr != nil || got.Path != want {
		t.Fatalf("relative destination: %+v, %v, %v", got, err, resolveErr)
	}
	child := filepath.Join(root, "actual", "child")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(child, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Skip("directory symlink unavailable")
		}
		t.Fatal(err)
	}
	// Do not clean away the symlink/.. traversal before the OS resolves it.
	destination := link + string(filepath.Separator) + ".." + string(filepath.Separator) + "catalog"
	got, err = RefreshCatalog(nil, RefreshOptions{Provider: fontfind.ProviderFontconfig, OutputPath: destination}, runner)
	want, resolveErr = filepath.EvalSymlinks(filepath.Join(root, "actual", "catalog"))
	if err != nil || resolveErr != nil || got.Path != want {
		t.Fatalf("symlink traversal changed: %+v, %v, %v", got, err, resolveErr)
	}
}

func TestCatalogCommandHelper(t *testing.T) {
	if os.Getenv("FONTFIND_TEST_COMMAND_HELPER") != "1" {
		return
	}
	i := slices.Index(os.Args, "--")
	if i < 0 || i+1 >= len(os.Args) {
		os.Exit(3)
	}
	switch os.Args[i+1] {
	case "args":
		_ = json.NewEncoder(os.Stdout).Encode(os.Args[i+2:])
		os.Exit(0)
	case "fail":
		fmt.Fprint(os.Stderr, "controlled failure: "+strings.Repeat("x", 10000)+"END_SENTINEL")
		os.Exit(7)
	case "wait":
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
	os.Exit(4)
}

func TestCatalogCommandExecution(t *testing.T) {
	t.Setenv("FONTFIND_TEST_COMMAND_HELPER", "1")
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-test.run=^TestCatalogCommandHelper$", "--", "args", "space and quotes ' \"", "$(not-a-command); echo nope", `C:\Fonts with spaces\face.ttf`}
	data, err := runCatalogCommand(context.Background(), program, args...)
	var got []string
	if err != nil || json.Unmarshal(data, &got) != nil || !reflect.DeepEqual(got, args[3:]) {
		t.Fatalf("argv was interpreted by a shell: %q, %v", data, err)
	}
	data, err = runCatalogCommand(context.Background(), program, "-test.run=^TestCatalogCommandHelper$", "--", "fail")
	var exit *exec.ExitError
	if data != nil || !errors.As(err, &exit) || exit.ExitCode() != 7 || !strings.Contains(err.Error(), "controlled failure") || strings.Contains(err.Error(), "END_SENTINEL") || len(err.Error()) > 9000 {
		t.Fatalf("command failure/limited stderr: %v", err)
	}
	_, err = runCatalogCommand(context.Background(), filepath.Join(t.TempDir(), "missing-command"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing command error lost: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err = runCatalogCommand(ctx, program, "-test.run=^TestCatalogCommandHelper$", "--", "wait")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("command cancellation lost: %v", err)
	}
}
