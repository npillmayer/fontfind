package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/systemfont"
	"github.com/npillmayer/fontfind/matching"
)

func invokeRefresh(t *testing.T, runner systemfont.CommandRunner, args ...string) (int, string, string) {
	t.Helper()
	var out, stderr bytes.Buffer
	code := runWithRefreshRunner(context.Background(), append([]string{"fontfind"}, args...), &out, &stderr, nil, runner)
	return code, out.String(), stderr.String()
}

func TestCatalogRefreshCLIProviders(t *testing.T) {
	for _, format := range []string{"fontconfig", "macos", "windows"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			destination := filepath.Join(dir, "new", "catalog 'quoted';$.json")
			calls, stage := 0, ""
			runner := func(ctx context.Context, program string, args ...string) ([]byte, error) {
				calls++
				if _, ok := ctx.Deadline(); !ok {
					t.Fatal("CLI did not bound refresh execution")
				}
				if _, err := os.Stat(destination); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("destination published before exporter completed: %v", err)
				}
				switch format {
				case "fontconfig":
					if program != "fc-list" || len(args) != 1 || !strings.Contains(args[0], "%{weight}") {
						t.Fatalf("fc command: %s %q", program, args)
					}
					return []byte("/fonts/face.ttf\tExample\t80\t0\t0\tFalse\n"), nil
				case "macos":
					if program != "system_profiler" || !reflect.DeepEqual(args, []string{"-json", "SPFontsDataType", "-detailLevel", "full"}) {
						t.Fatalf("macOS command: %s %q", program, args)
					}
					return []byte(`{"SPFontsDataType":[{"path":"/fonts/face.ttf","enabled":"yes","valid":"yes","typefaces":[{"family":"Example","enabled":"yes","valid":"yes"}]}]}`), nil
				case "windows":
					if program != "powershell.exe" || len(args) != 6 || args[4] != "-OutputPath" || args[5] == destination {
						t.Fatalf("Windows command/staging: %s %q", program, args)
					}
					stage = filepath.Dir(args[3])
					if _, err := os.Stat(filepath.Join(stage, "WindowsFontCatalog.psm1")); err != nil {
						t.Fatal("embedded module missing:", err)
					}
					data := []byte(`{"Version":1,"Complete":true,"Fonts":[{"File":"C:\\Fonts\\face.ttf","Scope":"User","FamilyNames":[{"Name":"Example","Language":"en"}],"Weight":400,"Slant":"upright","Status":"supported","Format":"sfnt","FaceIndex":0,"FaceCount":1,"Variable":false}]}`)
					return []byte("Windows status output"), os.WriteFile(args[5], data, 0600)
				}
				return nil, nil
			}
			code, out, stderr := invokeRefresh(t, runner, "catalog", "refresh", "--provider", format, "--output", destination, "--json")
			var got refreshReport
			if err := json.Unmarshal([]byte(out), &got); err != nil {
				t.Fatalf("invalid JSON: %q, %v; stderr=%q", out, err, stderr)
			}
			resolved, err := filepath.EvalSymlinks(destination)
			if err != nil || code != 0 || stderr != "" || calls != 1 || got.Provider != catalogProvider(format) || got.Path != resolved || got.Entries != 1 {
				t.Fatalf("refresh: %d, %+v, %q, %v", code, got, stderr, err)
			}
			files, _ := os.ReadDir(filepath.Dir(destination))
			if len(files) != 1 {
				t.Fatalf("staging artifacts left behind: %v", files)
			}
			if stage != "" {
				if _, err := os.Stat(stage); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("Windows stage leaked: %v", err)
				}
			}
			if format == "fontconfig" {
				code, out, stderr = invoke(t, nil, "find", "--catalog", format+":"+destination, "--family", "Example", "--weight", "400", "--json")
				if code != 0 || stderr != "" || jsonReport(t, out).Confidence != matching.High {
					t.Fatalf("find could not consume refresh: %d, %s, %q", code, out, stderr)
				}
			}
		})
	}
}

func TestCatalogRefreshCLIFailuresAndNoMatchExitSeparation(t *testing.T) {
	for _, mode := range []string{"command", "malformed", "timeout", "missing command"} {
		t.Run(mode, func(t *testing.T) {
			destination := writeFixture(t, "catalog", "previous catalog")
			runner := func(ctx context.Context, program string, args ...string) ([]byte, error) {
				switch mode {
				case "command":
					return []byte("partial rows"), fs.ErrPermission
				case "malformed":
					return []byte("invalid rows"), nil
				case "timeout":
					<-ctx.Done()
					return nil, ctx.Err()
				default:
					return nil, fs.ErrNotExist
				}
			}
			code, out, stderr := invokeRefresh(t, runner, "catalog", "refresh", "--provider", "fontconfig", "--output", destination, "--timeout", "5ms", "--json")
			data, err := os.ReadFile(destination)
			if code != 2 || out != "" || stderr == "" || err != nil || string(data) != "previous catalog" {
				t.Fatalf("failed refresh replaced old catalog or returned NONE: %d, %q, %q, %v", code, out, stderr, err)
			}
			files, _ := os.ReadDir(filepath.Dir(destination))
			if len(files) != 1 {
				t.Fatalf("failed refresh artifacts: %v", files)
			}
		})
	}
	// An explicitly empty refreshed catalog succeeds; it is not a find miss.
	destination := writeFixture(t, "empty", "old")
	code, out, stderr := invokeRefresh(t, func(context.Context, string, ...string) ([]byte, error) { return nil, nil }, "catalog", "refresh", "--provider", "fontconfig", "--output", destination)
	if code != 0 || stderr != "" || !strings.Contains(out, "Refreshed fontconfig catalog:") || !strings.Contains(out, "(0 entries)") {
		t.Fatalf("empty refresh: %d, %q, %q", code, out, stderr)
	}
}

func TestCatalogRefreshCLIHelpValidationAndCancellation(t *testing.T) {
	calls := 0
	runner := func(context.Context, string, ...string) ([]byte, error) { calls++; return nil, nil }
	for _, args := range [][]string{{"catalog"}, {"catalog", "--help"}, {"catalog", "refresh", "--help"}, {"help", "catalog"}} {
		code, out, stderr := invokeRefresh(t, runner, args...)
		if code != 0 || stderr != "" || out == "" || calls != 0 {
			t.Fatalf("help executed exporter: %d, %q, %q", code, out, stderr)
		}
	}
	for _, args := range [][]string{
		{"catalog", "unknown"}, {"catalog", "refresh"}, {"catalog", "refresh", "--provider", "directory"},
		{"catalog", "refresh", "--provider", "fontconfig", "extra"},
		{"catalog", "refresh", "--provider", "fontconfig", "--output", ""},
		{"catalog", "refresh", "--provider", "fontconfig", "--app-key", ""},
		{"catalog", "refresh", "--provider", "fontconfig", "--app-key", "../outside"},
		{"catalog", "refresh", "--provider", "fontconfig", "--output", "file", "--app-key", "app"},
		{"catalog", "refresh", "--provider", "fontconfig", "--timeout", "0"},
		{"catalog", "refresh", "--provider", "fontconfig", "--timeout", "-1s"},
		{"catalog", "refresh", "--unknown"},
	} {
		code, out, stderr := invokeRefresh(t, runner, args...)
		if code != 2 || out != "" || stderr == "" || calls != 0 {
			t.Fatalf("invalid args ran exporter: %q: %d, %q, %q", args, code, out, stderr)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, stderr bytes.Buffer
	code := runWithRefreshRunner(ctx, []string{"fontfind", "catalog", "refresh", "--provider", "fontconfig", "--output", filepath.Join(t.TempDir(), "catalog")}, &out, &stderr, nil, runner)
	if code != 2 || out.Len() != 0 || !strings.Contains(stderr.String(), context.Canceled.Error()) || calls != 0 {
		t.Fatalf("canceled refresh ran exporter: %d, %q, %q", code, out.String(), stderr.String())
	}
}

func TestCatalogRefreshCLIAppKeyAndReportFailure(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("APPDATA", root)
	config, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	runner := func(context.Context, string, ...string) ([]byte, error) { return nil, nil }
	for _, app := range []string{"fontfind", "chosen-app"} {
		args := []string{"catalog", "refresh", "--provider", "fontconfig", "--json"}
		if app != "fontfind" {
			args = append(args, "--app-key", app)
		}
		code, out, stderr := invokeRefresh(t, runner, args...)
		var got refreshReport
		if code != 0 || stderr != "" || json.Unmarshal([]byte(out), &got) != nil {
			t.Fatalf("app-key output: %d, %s, %q", code, out, stderr)
		}
		want, err := filepath.EvalSymlinks(filepath.Join(config, app, "fontconfig", "fontlist.txt"))
		if err != nil || got.Path != want {
			t.Fatalf("wrong destination: %s, %v", got.Path, err)
		}
	}
	destination := filepath.Join(t.TempDir(), "catalog")
	var stderr bytes.Buffer
	code := runWithRefreshRunner(context.Background(), []string{"fontfind", "catalog", "refresh", "--provider", "fontconfig", "--output", destination, "--json"}, failingWriter{}, &stderr, nil, runner)
	data, err := os.ReadFile(destination)
	if code != 2 || err != nil || string(data) != "fontfind-fontconfig-v1\n" || !strings.Contains(stderr.String(), "catalog refreshed at") || !strings.Contains(stderr.String(), "report output failed") {
		t.Fatalf("completed refresh hidden/rolled back: %d, %q, %v", code, stderr.String(), err)
	}
}

func TestLookupCommandsNeverRefresh(t *testing.T) {
	for _, operation := range []string{"find", "obtain", "export"} {
		h, _ := obtainCLIFixture(fontfind.ProviderFontconfig)
		args := []string{"fontfind", operation, "--family", "Example", "--json"}
		if operation == "export" {
			args = append(args, "--output", filepath.Join(t.TempDir(), "font.ttf"))
		}
		var out, stderr bytes.Buffer
		called := false
		runner := func(context.Context, string, ...string) ([]byte, error) { called = true; return nil, fs.ErrPermission }
		code := runWithRefreshRunner(context.Background(), args, &out, &stderr, h, runner)
		if code != 0 || called || stderr.Len() != 0 {
			t.Fatalf("%s triggered refresh: %d, %q", operation, code, stderr.String())
		}
	}
}
