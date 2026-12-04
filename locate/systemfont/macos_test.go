package systemfont

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"golang.org/x/image/font"
)

func TestFontMetadataVersionsAndBounds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		data   []byte
		weight float64
		slant  fontfind.Slant
		cause  error
	}{
		{"upright v0", metadataFont(0, 400, 0), 400, fontfind.SlantUpright, nil},
		{"legacy sloped v0", metadataFont(0, 600, 1), 600, fontfind.SlantUnknown, fontfind.ErrUnverified},
		{"legacy sloped v3", metadataFont(3, 700, 1), 700, fontfind.SlantUnknown, fontfind.ErrUnverified},
		{"ignore reserved bit v3", metadataFont(3, 400, 1<<9), 400, fontfind.SlantUpright, nil},
		{"italic v4", metadataFont(4, 700, 1), 700, fontfind.SlantItalic, nil},
		{"oblique alone", metadataFont(4, 600, 1<<9), 600, fontfind.SlantOblique, nil},
		{"oblique with italic", metadataFont(4, 600, 1<<9|1), 600, fontfind.SlantOblique, nil},
		{"v5", metadataFont(5, 450, 0), 450, fontfind.SlantUpright, nil},
		{"bold flag not weight", metadataFont(4, 400, 1<<5), 400, fontfind.SlantUpright, nil},
		{"regular italic conflict", metadataFont(4, 400, 1<<6|1), 400, fontfind.SlantUnknown, fontfind.ErrUnverified},
		{"unknown weight", metadataFont(4, 0, 0), 0, fontfind.SlantUpright, fontfind.ErrUnverified},
		{"out of range weight", metadataFont(4, 1001, 0), 0, fontfind.SlantUpright, fontfind.ErrUnverified},
		{"future version", metadataFont(6, 400, 0), 0, fontfind.SlantUnknown, fontfind.ErrUnsupported},
		{"collection magic", []byte("ttcf"), 0, fontfind.SlantUnknown, fontfind.ErrUnsupported},
		{"WOFF", []byte("wOFF"), 0, fontfind.SlantUnknown, fontfind.ErrUnsupported},
		{"short header", []byte{0, 1}, 0, fontfind.SlantUnknown, fontfind.ErrInvalidFont},
		{"short directory", metadataFont(4, 400, 0)[:20], 0, fontfind.SlantUnknown, fontfind.ErrInvalidFont},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := fontAttributes(tc.data)
			if !errors.Is(err, tc.cause) || a.Weight != tc.weight || a.Slant != tc.slant {
				t.Fatalf("metadata = %+v, %v; want %g/%s, %v", a, err, tc.weight, tc.slant, tc.cause)
			}
		})
	}
	for _, tc := range []struct {
		name   string
		mutate func([]byte) []byte
		cause  error
	}{
		{"absent OS2", func(b []byte) []byte { copy(b[12:], "name"); return b }, fontfind.ErrUnverified},
		{"variable", func(b []byte) []byte { copy(b[12:], "fvar"); return b }, fontfind.ErrUnsupported},
		{"overflow offset", func(b []byte) []byte { binary.BigEndian.PutUint32(b[20:], 0xffffffff); return b }, fontfind.ErrInvalidFont},
		{"overflow length", func(b []byte) []byte { binary.BigEndian.PutUint32(b[24:], 0xffffffff); return b }, fontfind.ErrInvalidFont},
		{"table overlaps directory", func(b []byte) []byte { binary.BigEndian.PutUint32(b[20:], 12); return b }, fontfind.ErrInvalidFont},
		{"short v4 table", func(b []byte) []byte { binary.BigEndian.PutUint32(b[24:], 68); return b }, fontfind.ErrInvalidFont},
		{"short v0 Apple table", func(b []byte) []byte {
			binary.BigEndian.PutUint16(b[28:], 0)
			binary.BigEndian.PutUint32(b[24:], 68)
			return b
		}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := fontAttributes(tc.mutate(metadataFont(4, 400, 0)))
			if !errors.Is(err, tc.cause) {
				t.Fatalf("error = %v, want %v", err, tc.cause)
			}
		})
	}
}

func FuzzFontAttributes(f *testing.F) {
	f.Add(metadataFont(4, 400, 0))
	f.Add(metadataFont(3, 700, 1))
	f.Add([]byte("ttcf"))
	f.Fuzz(func(t *testing.T, data []byte) {
		a, err := fontAttributes(data)
		if err == nil && (a.Weight < 1 || a.Weight > 1000 || a.Slant == fontfind.SlantUnknown) {
			t.Fatalf("accepted incomplete metadata: %+v", a)
		}
	})
}

func TestMacOSCandidateFailures(t *testing.T) {
	face := faceFixture{"/fonts/Requested.ttf", "Requested", 400, fontfind.SlantUpright}
	for _, tc := range []struct {
		name   string
		mutate func(*catalogIO)
		cause  error
	}{
		{"missing", func(h *catalogIO) { delete(h.dirs["/fonts"].fsys.(fstest.MapFS), "Requested.ttf") }, fs.ErrNotExist},
		{"unreadable", func(h *catalogIO) { h.dirs["/fonts"].errs["Requested.ttf"] = fs.ErrPermission }, fs.ErrPermission},
		{"canceled source", func(h *catalogIO) { h.dirs["/fonts"].errs["Requested.ttf"] = context.Canceled }, context.Canceled},
		{"absent table", func(h *catalogIO) { b := fixtureBytes(face); copy(b[12:], "name"); h.add(face.file, b) }, fontfind.ErrUnverified},
		{"old slant", func(h *catalogIO) { h.add(face.file, metadataFont(3, 400, 1)) }, fontfind.ErrUnverified},
		{"truncated", func(h *catalogIO) { h.add(face.file, []byte{0, 1}) }, fontfind.ErrInvalidFont},
		{"collection hidden by extension", func(h *catalogIO) { h.add(face.file, []byte("ttcf")) }, fontfind.ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := catalogFixture(fontfind.ProviderMacOS, face, faceFixture{"/other/Unreadable.ttf", "Other", 900, fontfind.SlantItalic})
			h.dirs["/other"].errs["Unreadable.ttf"] = fs.ErrPermission
			tc.mutate(h)
			lookup := FindStrict("app", h)
			for range 2 {
				f, err := lookup(nil, fontfind.Request{Family: face.family, Weight: 400, Slant: fontfind.SlantUpright})
				if !errors.Is(err, tc.cause) || f.Path() != "" || f.Match().Quality == fontfind.MatchExact {
					t.Fatalf("failure lost: %+v, %v", f.Match(), err)
				}
				var detail *fontfind.LookupError
				if !errors.As(err, &detail) || detail.Provider != fontfind.ProviderMacOS {
					t.Fatalf("provider failure missing: %v", err)
				}
			}
			if h.reads(face.file) != 1 || h.reads("/other/Unreadable.ttf") != 0 {
				t.Fatal("metadata cache or family restriction failed")
			}
		})
	}
}

func TestMacOSActiveEntriesAndCollections(t *testing.T) {
	for _, tc := range []struct {
		name, field, value string
		parent             bool
	}{
		{"disabled file", "enabled", "no", true}, {"invalid file", "valid", "no", true},
		{"missing file status", "valid", "", true}, {"disabled face", "enabled", "no", false},
		{"invalid face", "valid", "no", false}, {"missing face status", "enabled", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			face := faceFixture{"/fonts/Disabled.ttf", "Disabled", 400, fontfind.SlantUpright}
			var saved map[string][]map[string]any
			if err := json.Unmarshal(catalogBytes(fontfind.ProviderMacOS, []faceFixture{face}), &saved); err != nil {
				t.Fatal(err)
			}
			entry := saved["SPFontsDataType"][0]
			if tc.parent {
				entry[tc.field] = tc.value
			} else {
				entry["typefaces"].([]any)[0].(map[string]any)[tc.field] = tc.value
			}
			data, _ := json.Marshal(saved)
			h := newCatalogIO(fontfind.ProviderMacOS, data)
			h.add(face.file, fixtureBytes(face))
			_, err := FindStrict("app", h)(nil, fontfind.Request{Family: face.family, Weight: 400, Slant: face.slant})
			if !errors.Is(err, fontfind.ErrNotFound) || h.reads(face.file) != 0 {
				t.Fatalf("inactive file read/selected: %v", err)
			}
		})
	}
	for _, name := range []string{"Face.ttc", "Face.OTC", "Face.ttf"} {
		t.Run(name, func(t *testing.T) {
			faces := []faceFixture{{"/fonts/" + name, "Collection", 400, fontfind.SlantUpright}}
			if name == "Face.ttf" {
				faces = append(faces, faceFixture{faces[0].file, "Other face", 700, fontfind.SlantItalic})
			}
			h := catalogFixture(fontfind.ProviderMacOS, faces...)
			if name == "Face.ttf" {
				// system_profiler groups collection faces beneath one file record.
				// Separate records would only exercise two catalog labels pointing
				// to one file, not detection of multiple faces within that file.
				var saved map[string][]map[string]any
				if err := json.Unmarshal(catalogBytes(fontfind.ProviderMacOS, faces), &saved); err != nil {
					t.Fatal(err)
				}
				files := saved["SPFontsDataType"]
				files[0]["typefaces"] = append(files[0]["typefaces"].([]any), files[1]["typefaces"].([]any)...)
				saved["SPFontsDataType"] = files[:1]
				data, err := json.Marshal(saved)
				if err != nil {
					t.Fatal(err)
				}
				h.config.fsys.(fstest.MapFS)["macos/fonts.json"].Data = data
			}
			_, err := FindStrict("app", h)(nil, fontfind.Request{Family: "Collection", Weight: 400, Slant: fontfind.SlantUpright})
			if !errors.Is(err, fontfind.ErrUnsupported) || h.reads(faces[0].file) != 0 {
				t.Fatalf("collection selected or read: %v", err)
			}
		})
	}
}

func TestMacOSVirtualMetadataBeatsHost(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Same Name.ttf")
	if err := os.WriteFile(path, metadataFont(4, 700, 1), 0600); err != nil {
		t.Fatal(err)
	}
	face := faceFixture{path, "Collision", 400, fontfind.SlantUpright}
	for _, cause := range []error{nil, fs.ErrNotExist, fs.ErrPermission} {
		h := catalogFixture(fontfind.ProviderMacOS, face)
		if cause != nil {
			h.dirs[filepath.Dir(path)].errs[filepath.Base(path)] = cause
		}
		lookup := FindStrict("app", h)
		r := fontfind.Request{Family: face.family, Weight: 400, Slant: face.slant}
		f, err := lookup(nil, r)
		if !errors.Is(err, cause) {
			t.Fatalf("virtual error lost: %v, want %v", err, cause)
		}
		if cause != nil {
			continue
		}
		if !f.Match().IsExact(r) {
			t.Fatalf("selected host metadata: %+v", f.Match())
		}
		if p, ok := f.LocalPath(); ok || p != "" {
			t.Fatalf("inferred OS path %q", p)
		}
		// Re-routing IO after metadata lookup must not move this resource or the
		// locator's cached metadata to a different source.
		h.dirs[filepath.Dir(path)] = track(fstest.MapFS{filepath.Base(path): &fstest.MapFile{Data: metadataFont(4, 900, 1)}})
		for range 2 {
			if data, err := f.ReadFontData(); err != nil || string(data) != string(fixtureBytes(face)) {
				t.Fatalf("retained bytes changed: %v", err)
			}
			f, err = lookup(nil, r)
			if err != nil || !f.Match().IsExact(r) {
				t.Fatalf("cache lost metadata: %+v, %v", f.Match(), err)
			}
		}
		if _, err := lookup(nil, fontfind.Request{Family: face.family, Weight: 700, Slant: fontfind.SlantItalic}); !errors.Is(err, fontfind.ErrNotFound) {
			t.Fatalf("host match leaked in: %v", err)
		}
	}
}

func TestMacOSMetadataConcurrencyAndCancellation(t *testing.T) {
	face := faceFixture{"/fonts/Shared.ttf", "Shared", 400, fontfind.SlantUpright}
	h := catalogFixture(fontfind.ProviderMacOS, face)
	lookup := FindStrict("app", h)
	r := fontfind.Request{Family: face.family, Weight: 400, Slant: face.slant}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			f, err := lookup(nil, r)
			if err != nil || !f.Match().IsExact(r) {
				t.Errorf("concurrent lookup: %+v, %v", f.Match(), err)
			}
		})
	}
	wg.Wait()
	if h.reads(face.file) != 1 || h.config.count("macos/fonts.json") != 1 {
		t.Fatal("initialization not shared per locator")
	}
	for _, stage := range []string{"before lookup", "after catalog", "after metadata"} {
		t.Run(stage, func(t *testing.T) {
			h := catalogFixture(fontfind.ProviderMacOS, face)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch stage {
			case "before lookup":
				cancel()
			case "after catalog":
				h.config.afterRead = func(string) { cancel() }
			case "after metadata":
				h.dirs["/fonts"].afterRead = func(string) { cancel() }
			}
			lookup := FindStrict("app", h)
			f, err := lookup(ctx, r)
			if !errors.Is(err, context.Canceled) || f.Match().Quality == fontfind.MatchExact {
				t.Fatalf("cancellation lost: %+v, %v", f.Match(), err)
			}
			// Cancellation of one call does not poison a reusable locator.
			f, err = lookup(nil, r)
			if err != nil || !f.Match().IsExact(r) {
				t.Fatalf("canceled caller poisoned locator: %v", err)
			}
		})
	}
}

func TestMacOSSystemIOProvenance(t *testing.T) {
	root := t.TempDir()
	fontPath := filepath.Join(root, "fonts with spaces", "Chosen Font.ttf")
	if err := os.MkdirAll(filepath.Dir(fontPath), 0750); err != nil {
		t.Fatal(err)
	}
	face := faceFixture{fontPath, "Local", 400, fontfind.SlantUpright}
	if err := os.WriteFile(fontPath, fixtureBytes(face), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "linked fonts")
	if err := os.Symlink(filepath.Dir(fontPath), link); err != nil {
		t.Skipf("symlink creation unavailable: %v", err)
	}
	face.file = filepath.Join(link, filepath.Base(fontPath))
	config := filepath.Join(root, "config")
	if err := os.MkdirAll(filepath.Join(config, "app", "macos"), 0750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "app", "macos", "fonts.json"), catalogBytes(fontfind.ProviderMacOS, []faceFixture{face}), 0600); err != nil {
		t.Fatal(err)
	}
	// An exporter trap makes any accidental implicit process invocation observable.
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0750); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "exporter-ran")
	if err := os.WriteFile(filepath.Join(bin, "system_profiler"), []byte("#!/bin/sh\n: > '"+marker+"'\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	lookup := FindStrict("app", &catalogOSIO{config: config})
	for range 2 {
		f, err := lookup(nil, fontfind.Request{Family: face.family, Weight: 400, Slant: face.slant})
		if err != nil {
			t.Fatal(err)
		}
		p, ok := f.LocalPath()
		if !ok || p != face.file || f.Path() != filepath.Base(fontPath) {
			t.Fatalf("local provenance %q, %v; Path=%s", p, ok, f.Path())
		}
		if got, err := f.ReadFontData(); err != nil || string(got) != string(fixtureBytes(face)) {
			t.Fatalf("retained local bytes: %v", err)
		}
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		target, err := os.Stat(fontPath)
		if err != nil || !os.SameFile(info, target) {
			t.Fatalf("local path changed resource: %v", err)
		}
	}
	if _, err := os.Stat(marker); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("lookup invoked system_profiler")
	}
}

func TestMacOSBroaderLookupKeepsUnknownSlant(t *testing.T) {
	face := faceFixture{"/fonts/Old.ttf", "Old", 600, fontfind.SlantItalic}
	h := catalogFixture(fontfind.ProviderMacOS, face)
	h.add(face.file, metadataFont(3, 600, 1))
	f, err := FindLocalFont("app", h, face.family, font.StyleItalic, font.WeightSemiBold)
	if err != nil || f.Match().Quality != fontfind.MatchUnverified || f.Match().Actual.Weight != 600 || f.Match().Actual.Slant != fontfind.SlantUnknown || f.Style != fontfind.UnknownStyle {
		t.Fatalf("legacy slant guessed: %+v, %v", f.Match(), err)
	}
}
