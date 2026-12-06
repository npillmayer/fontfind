package collection

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
)

type testIO struct {
	dirs    map[string]fs.FS
	reads   int
	readErr error
}

func (h *testIO) UserConfigDir() (string, error) { return "config", nil }
func (h *testIO) DirFS(name string) fs.FS {
	if f := h.dirs[filepath.Clean(name)]; f != nil {
		return f
	}
	return fstest.MapFS{}
}
func (h *testIO) ReadAll(r io.Reader) ([]byte, error) {
	h.reads++
	if h.readErr != nil {
		return nil, h.readErr
	}
	return io.ReadAll(r)
}

type openOnly struct{ fs.FS }
type closeErrorFS struct {
	fs.FS
	err error
}

func (f closeErrorFS) Open(name string) (fs.File, error) {
	file, err := f.FS.Open(name)
	if err != nil {
		return nil, err
	}
	return closeErrorFile{file, f.err}, nil
}

type closeErrorFile struct {
	fs.File
	err error
}

func (f closeErrorFile) Close() error { return errors.Join(f.File.Close(), f.err) }

const requirementsYAML = `default:
  find:
    name: [Example, {family: serif}]
    weight: [400.5, regular]
    slant: [upright]
fallbacks:
  - path: assets/fallback.dat
rules:
  - family: serif
    weight: 700
    slant: normal
    find:
      name: [Example]
      weight: [bold, semibold]
  - slant: italic
    path: assets/collection.dat
    face: 0
    axes: {wght: 700, wdth: 125}
`

func TestRequirementsModelAndIO(t *testing.T) {
	for _, open := range []bool{false, true} {
		var fsys fs.FS = fstest.MapFS{"requirements.yaml": &fstest.MapFile{Data: []byte(requirementsYAML)}}
		if open {
			fsys = openOnly{fsys}
		}
		h := &testIO{dirs: map[string]fs.FS{"inputs": fsys}}
		r, err := LoadRequirements(nil, "inputs/requirements.yaml", h)
		if err != nil {
			t.Fatal(err)
		}
		if r.BaseDir != "inputs/" || r.Filename != "inputs/requirements.yaml" || !r.Default.Find.Families[1].Literal || r.Default.Find.Weights[0].Value != 400.5 || len(r.Rules) != 2 || *r.Rules[1].Source.Face != 0 || r.Rules[1].Source.Axes["wdth"] != 125 {
			t.Fatalf("model: %+v", r)
		}
		if r.Rules[0].Source.Find.Slants != nil || r.Rules[0].Slant != "normal" || r.Rules[0].Source.Find.Weights[0].Label != "bold" {
			t.Fatal("selector leaked into preferences")
		}
		if (h.reads == 1) != open {
			t.Fatal("ReadAll not scoped to Open fallback", h.reads)
		}
	}
	sentinel := errors.New("controlled read/close")
	for _, closeFailure := range []bool{false, true} {
		fsys := fstest.MapFS{"r.yaml": &fstest.MapFile{Data: []byte("default: {path: font.ttf}")}}
		h := &testIO{dirs: map[string]fs.FS{".": openOnly{fsys}}, readErr: sentinel}
		if closeFailure {
			h.readErr = nil
			h.dirs["."] = closeErrorFS{fsys, sentinel}
		}
		if _, err := LoadRequirements(nil, "r.yaml", h); !errors.Is(err, sentinel) {
			t.Fatal("lost IO failure", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := LoadRequirements(ctx, "missing.yaml", &testIO{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestRequirementsRejectInvalidDocuments(t *testing.T) {
	cases := []string{
		"", "{}", "null", "[]", "default: font.ttf", "default: {path: ''}", "default: {}", "default: {path: a, find: {name: [A]}}",
		"default: {path: 10}", "default: {path: true}", "default: {path: null}", "default: {path: a, Path: b}",
		"default: {path: a, path: b}", "default: {path: a}\ndefault: {path: b}", "default: {path: a}\n---\ndefault: {path: b}",
		"default: {path: a}\n---\n", "default: {path: a}\nunknown: true", "default: {path: a, download: true}",
		"default: {find: null}", "default: {find: {}}", "default: {find: {name: A}}", "default: {find: {name: []}}",
		"default: {find: {name: [null]}}", "default: {find: {name: [true]}}", "default: {find: {name: [{family: A, family: B}]}}",
		"default: {find: {name: [{family: A, extra: B}]}}", "default: {find: {name: [A], name: [B]}}",
		"default: {find: {name: [A], weight: bold}}", "default: {find: {name: [A], weight: [true]}}",
		"default: {find: {name: [A], weight: [.nan]}}", "default: {find: {name: [A], slant: [normal]}}",
		"default: {find: {name: [A], weight: [1001]}}", "default: {find: {name: [A], unknown: []}}",
		"default: {path: a, face: -1}", "default: {path: a, face: 0.5}", "default: {path: a, face: '0'}",
		"default: {find: {name: [A]}, face: 0}", "default: {path: a, axes: []}", "default: {path: a, axes: {wght: .inf}}",
		"default: {path: a, axes: {bad: 10}}", "default: {path: a, axes: {wght: 400, wght: 700}}",
		"default: {path: a}\nfallbacks: [b]", "default: {path: a}\nfallbacks: null", "default: {path: a}\nrules: [b]",
		"default: {path: a}\nrules: [{path: b, weight: 700.5}]", "default: {path: a}\nrules: [{path: b, weight: -1}]",
		"default: {path: a}\nrules: [{path: b, weight: 1001}]", "default: {path: a}\nrules: [{path: b, slant: upright}]",
		"default: {path: a}\nrules: [{path: b, family: true}]", "default: &source {path: a}\nfallbacks: [*source]",
		"default: {<<: {path: a}}", "default: !custom {path: a}",
	}
	for _, input := range cases {
		t.Run(input, func(t *testing.T) {
			h := &testIO{dirs: map[string]fs.FS{".": fstest.MapFS{"r.yaml": &fstest.MapFile{Data: []byte(input)}}}}
			if _, err := LoadRequirements(nil, "r.yaml", h); !errors.Is(err, fontfind.ErrInvalidRequest) {
				t.Fatalf("accepted %q: %v", input, err)
			}
		})
	}
	for _, input := range []string{"default: {path: a}\nrules: [{path: b, weight: 0, family: '', slant: ''}]", "default: {find: {name: [serif], weight: [], slant: []}}"} {
		if _, err := decodeRequirements([]byte(input)); err != nil {
			t.Fatal("valid optional criteria", err)
		}
	}
	if _, err := yamlDocument([]byte("default: " + strings.Repeat("[", 70) + "a" + strings.Repeat("]", 70))); err == nil {
		t.Fatal("unbounded nesting")
	}
}
