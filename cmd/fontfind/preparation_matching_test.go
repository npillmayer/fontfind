package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

func preparationCLICatalog(t *testing.T, input, family, index, variable string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "fonts.txt")
	// Fontconfig catalogs escape resource names using Go/JSON-style strings.
	quoted, _ := json.Marshal(input)
	path := string(quoted[1 : len(quoted)-1])
	if err := os.WriteFile(file, []byte(fmt.Sprintf("fontfind-fontconfig-v1\n%s\t%s\t80\t0\t%s\t%s\n", path, family, index, variable)), 0600); err != nil {
		t.Fatal(err)
	}
	return "fontconfig:" + file
}

func TestPreparationAwareFindObtainExport(t *testing.T) {
	input := prepCLIFile(t, "collection.ttc")
	catalog := preparationCLICatalog(t, input, "Fixture Variable", "2", "true")
	output, err := os.ReadFile(prepCLIFile(t, "instance-700-125.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	calls, versions := 0, 0
	runner := func(ctx context.Context, program string, args ...string) ([]byte, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("no operation deadline")
		}
		if program != "controlled-python" {
			t.Fatal(program)
		}
		if slices.Contains(args, "--version") {
			versions++
			return []byte("4.51.0"), nil
		}
		calls++
		if args[3] != "wdth=125" || args[4] != "wght=700" {
			t.Fatal(args)
		}
		return nil, os.WriteFile(args[6], output, 0600)
	}
	base := []string{"--prepare", "--catalog", catalog, "--family", "Fixture Variable", "--weight", "bold", "--axis", "wdth=125", "--json"}
	code, out, stderr := invokePreparation(t, runner, append([]string{"find"}, base...)...)
	var found report
	if code != 0 || stderr != "" || json.Unmarshal([]byte(out), &found) != nil || found.Preparation == nil || found.Preparation.FaceIndex != 2 || *found.Actual.Weight != 700 || found.Confidence != matching.High || calls != 0 || versions != 0 || found.Obtained != nil {
		t.Fatal(code, out, stderr)
	}
	if found.Resource.LocalPath != input || found.Resource.Source != fontfind.SourceLocalFile {
		t.Fatal(out)
	}
	code, out, stderr = invokePreparation(t, runner, append([]string{"obtain"}, base...)...)
	if code != 2 || out != "" || !strings.Contains(stderr, "explicit FontTools") || calls != 0 || versions != 0 {
		t.Fatal(code, out, stderr)
	}
	cache := filepath.Join(t.TempDir(), "cache")
	args := append(append([]string{}, base...), "--fonttools-python", "controlled-python", "--cache-dir", cache)
	for i, command := range []string{"export", "obtain"} {
		commandArgs := append([]string{command}, args...)
		if command == "export" {
			commandArgs = append(commandArgs, "--output", filepath.Join(t.TempDir(), "concrete.ttf"))
		}
		code, out, stderr = invokePreparation(t, runner, commandArgs...)
		var result report
		if code != 0 || stderr != "" || json.Unmarshal([]byte(out), &result) != nil || result.Obtained == nil || *result.Obtained.CacheHit != (i == 1) || result.Confidence != found.Confidence || *result.Actual.Weight != 700 {
			t.Fatal(code, out, stderr)
		}
		if result.Resource.LocalPath != input || result.Obtained.Resource.Source != fontfind.SourceManagedCache || result.Obtained.Resource.LocalPath == input || *result.Obtained.Actual.Weight != 700 || result.Obtained.Backend != "fonttools-4.51.0" || calls != 1 {
			t.Fatal(out, calls)
		}
	}
}

func TestPreparationAwareStaticExtractionAndCLIContracts(t *testing.T) {
	input := prepCLIFile(t, "collection.ttc")
	catalog := preparationCLICatalog(t, input, "Fixture First", "0", "false")
	runner := func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("unexpected helper")
		return nil, nil
	}
	base := []string{"--catalog", catalog, "--family", "Fixture First"}
	for _, command := range []string{"find", "obtain", "export"} {
		args := append([]string{command}, base...)
		if command == "export" {
			args = append(args, "--output", filepath.Join(t.TempDir(), "font.ttf"))
		}
		code, out, stderr := invokePreparation(t, runner, args...)
		if code != 2 || out != "" || !strings.Contains(stderr, "unsupported") {
			t.Fatal("default contract", code, out, stderr)
		}
		code, out, stderr = invokePreparation(t, runner, append(args, "--prepare")...)
		if code != 0 || stderr != "" || !strings.Contains(out, "Preparation: face 0") {
			t.Fatal(code, out, stderr)
		}
	}
	for _, flags := range [][]string{{"--axis", "wght=400"}, {"--fonttools-python", "python"}, {"--prepare", "--axis", "wght=NaN"}, {"--prepare", "--axis", "wght=400", "--axis", "wght=700"}, {"--prepare", "--fonttools-python", ""}} {
		args := append(append([]string{"obtain"}, base...), flags...)
		code, out, stderr := invokePreparation(t, runner, args...)
		if code != 2 || out != "" || stderr == "" {
			t.Fatal(code, out, stderr)
		}
	}
	// Hard axis constraints do not silently select a static face with no axes.
	args := append(append([]string{"find"}, base...), "--prepare", "--axis", "wdth=100", "--json")
	code, out, stderr := invokePreparation(t, runner, args...)
	var result report
	if code != 1 || stderr != "" || json.Unmarshal([]byte(out), &result) != nil || result.Confidence != matching.None {
		t.Fatal(code, out, stderr)
	}
}

func TestPreparationMatchingFontToolsIntegration(t *testing.T) {
	python := os.Getenv("FONTFIND_TEST_FONTTOOLS_PYTHON")
	if python == "" {
		t.Skip("explicit FontTools integration interpreter not configured")
	}
	input := prepCLIFile(t, "variable.ttf")
	catalog := preparationCLICatalog(t, input, "Fixture Variable", "2147483648", "true")
	output := filepath.Join(t.TempDir(), "result.ttf")
	code, out, stderr := invokePreparation(t, nil, "export", "--prepare", "--catalog", catalog, "--family", "Fixture Variable", "--weight", "700", "--axis", "wdth=125", "--fonttools-python", python, "--output", output, "--json")
	var result report
	if code != 0 || stderr != "" || json.Unmarshal([]byte(out), &result) != nil || result.Confidence != matching.High || result.Preparation == nil || *result.Obtained.Actual.Weight != 700 {
		t.Fatal(code, out, stderr)
	}
	var source fontfind.ScalableFont
	source.SetFS(fontfind.LocalDirFS(filepath.Dir(output)), filepath.Base(output))
	if _, err := fontfind.Obtain(nil, source); err != nil {
		t.Fatal(err)
	}
}
