package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/npillmayer/fontfind"
)

func prepCLIFile(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "preparation", name))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	return file
}
func invokePreparation(t *testing.T, runner fontfind.PreparationRunner, args ...string) (int, string, string) {
	t.Helper()
	var out, stderr bytes.Buffer
	code := runWithPreparation(context.Background(), append([]string{"fontfind"}, args...), &out, &stderr, nil, nil, nil, runner)
	return code, out.String(), stderr.String()
}
func TestInspectAndPrepareCLICollection(t *testing.T) {
	input := prepCLIFile(t, "collection.ttc")
	runner := func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("static operation executed helper")
		return nil, nil
	}
	code, out, stderr := invokePreparation(t, runner, "inspect", "--input", input, "--json")
	var info inspectionReport
	if code != 0 || stderr != "" || json.Unmarshal([]byte(out), &info) != nil || !info.Collection || len(info.Faces) != 4 || len(info.Faces[2].Axes) != 2 || *info.Faces[1].Actual.Family != "Fixture Second" {
		t.Fatal("inspection", code, out, stderr)
	}
	if info.Source.LocalPath == "" {
		t.Fatal("explicit local source lost path")
	}
	output := filepath.Join(t.TempDir(), "concrete.ttf")
	cache := filepath.Join(t.TempDir(), "cache")
	args := []string{"prepare", "--input", input, "--face", "1", "--cache-dir", cache, "--json"}
	code, out, stderr = invokePreparation(t, runner, append(args, "--output", output)...)
	var result preparedReport
	if code != 0 || stderr != "" || json.Unmarshal([]byte(out), &result) != nil || result.FaceIndex != 1 || *result.Actual.Family != "Fixture Second" || result.Backend != "go-sfnt-v1" {
		t.Fatal("prepare", code, out, stderr)
	}
	if result.Resource.Source != fontfind.SourceManagedCache || result.Resource.LocalPath == "" || result.Obtained.CachedPath != result.Resource.LocalPath || result.Obtained.ExportedPath == "" || result.Obtained.CacheHit == nil || *result.Obtained.CacheHit {
		t.Fatal("preparation report", out)
	}
	if result.Source.Path == result.Resource.Path || result.Source.Origin != input {
		t.Fatal("source and output confused", out)
	}
	code, out, stderr = invokePreparation(t, runner, args...)
	if code != 0 || stderr != "" || json.Unmarshal([]byte(out), &result) != nil || !*result.Obtained.CacheHit {
		t.Fatal("cache hit", code, out, stderr)
	}
	before, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	code, out, stderr = invokePreparation(t, runner, append(args, "--output", output)...)
	after, _ := os.ReadFile(output)
	if code != 2 || out != "" || stderr == "" || !bytes.Equal(before, after) {
		t.Fatal("output overwritten", code, out, stderr)
	}
	code, out, stderr = invokePreparation(t, runner, "prepare", "--input", input, "--face", "0")
	if code != 0 || stderr != "" || !strings.Contains(out, "Prepared face 0: Fixture First") {
		t.Fatal("text output", code, out, stderr)
	}
}

func TestPrepareCLIVariableAndReportFailure(t *testing.T) {
	input := prepCLIFile(t, "variable.ttf")
	expected, err := os.ReadFile(prepCLIFile(t, "instance-700-125.ttf"))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	stage := ""
	runner := func(ctx context.Context, program string, args ...string) ([]byte, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("CLI did not bound backend execution")
		}
		if program != "controlled-python" {
			t.Fatal("wrong interpreter")
		}
		if slices.Contains(args, "--version") {
			return []byte("4.51.0"), nil
		}
		calls++
		stage = filepath.Dir(args[2])
		if args[3] != "wdth=125" || args[4] != "wght=700" {
			t.Fatal("axis flags", args)
		}
		return nil, os.WriteFile(args[6], expected, 0600)
	}
	args := []string{"prepare", "--input", input, "--axis", "wght=700", "--axis", "wdth=125", "--fonttools-python", "controlled-python", "--json"}
	code, out, stderr := invokePreparation(t, runner, args...)
	var result preparedReport
	if code != 0 || stderr != "" || json.Unmarshal([]byte(out), &result) != nil || result.Backend != "fonttools-4.51.0" || *result.Actual.Weight != 700 || result.Resource.LocalPath != "" || result.Resource.Source != fontfind.SourcePrepared || calls != 1 {
		t.Fatal("variable prepare", code, out, stderr)
	}
	if _, err := os.Stat(stage); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("private stage leaked", err)
	}
	output := filepath.Join(t.TempDir(), "output.ttf")
	var errorsOut bytes.Buffer
	code = runWithPreparation(context.Background(), append(append([]string{"fontfind"}, args...), "--output", output), failingWriter{}, &errorsOut, nil, nil, nil, runner)
	data, err := os.ReadFile(output)
	if code != 2 || err != nil || !bytes.Equal(data, expected) || !strings.Contains(errorsOut.String(), "font exported to") {
		t.Fatal("report failure hid completed output", code, errorsOut.String(), err)
	}
}

func TestPreparationCLIHelpInvalidOptionsAndFailures(t *testing.T) {
	calls := 0
	runner := func(context.Context, string, ...string) ([]byte, error) { calls++; return nil, fs.ErrPermission }
	for _, args := range [][]string{{"inspect", "--help"}, {"prepare", "--help"}} {
		code, out, stderr := invokePreparation(t, runner, args...)
		if code != 0 || out == "" || stderr != "" || calls != 0 {
			t.Fatal("help ran backend", code, out, stderr)
		}
	}
	for _, args := range [][]string{
		{"prepare"}, {"inspect"}, {"prepare", "extra"}, {"prepare", "--input", "missing", "--face", "-1"},
		{"prepare", "--input", "missing", "--axis", "wght=NaN"},
		{"prepare", "--input", "missing", "--axis", "wght=600", "--axis", "wght=700"},
		{"prepare", "--input", "missing", "--axis", "wght=400:700"},
		{"prepare", "--input", "missing", "--axis", "wdth=100,wght=600"},
		{"prepare", "--input", "missing", "--cache-dir", "dir", "--cache-app-key", "key"},
		{"prepare", "--input", "missing", "--fonttools-python", ""},
		{"prepare", "--input", "missing", "--output", ""}, {"inspect", "--input", "missing", "--timeout", "0"},
	} {
		code, out, stderr := invokePreparation(t, runner, args...)
		if code != 2 || out != "" || stderr == "" || calls != 0 {
			t.Fatal("invalid options", args, code, out, stderr)
		}
	}
	for _, name := range []string{"collection.ttc", "variable.ttf"} {
		code, out, stderr := invokePreparation(t, runner, "prepare", "--input", prepCLIFile(t, name), "--json")
		if code != 2 || out != "" || stderr == "" || calls != 0 {
			t.Fatal("implicit face/backend", code, out, stderr)
		}
	}
	code, out, stderr := invokePreparation(t, runner, "prepare", "--input", prepCLIFile(t, "variable.ttf"), "--fonttools-python", "controlled", "--json")
	if code != 2 || out != "" || stderr == "" || calls != 1 {
		t.Fatal("backend failure hidden", code, out, stderr)
	}
}

func TestOrdinaryCommandsNeverPrepare(t *testing.T) {
	runner := func(context.Context, string, ...string) ([]byte, error) {
		t.Fatal("ordinary command executed preparation")
		return nil, nil
	}
	for _, operation := range []string{"find", "obtain", "export"} {
		h, _ := obtainCLIFixture(fontfind.ProviderFontconfig)
		args := []string{"fontfind", operation, "--family", "Example", "--json"}
		if operation == "export" {
			args = append(args, "--output", filepath.Join(t.TempDir(), "font.ttf"))
		}
		var out, stderr bytes.Buffer
		code := runWithPreparation(context.Background(), args, &out, &stderr, h, nil, nil, runner)
		if code != 0 || stderr.Len() != 0 {
			t.Fatal(operation, code, stderr.String())
		}
	}
}
