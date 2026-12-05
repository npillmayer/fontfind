package systemfont

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
)

func TestBestEffortSkipsUnsupportedCandidates(t *testing.T) {
	regular := faceFixture{"/fonts/Regular.ttf", "Readable", 400, fontfind.SlantUpright}
	collection := faceFixture{"/fonts/Collection.ttc", regular.family, 400, fontfind.SlantUpright}
	for _, format := range []string{"legacy fontconfig", "fontconfig", "macOS catalog", "macOS bytes"} {
		for _, selection := range []string{"unique", "unsupported only", "ambiguous"} {
			for _, entry := range fontLookupEntryPoints {
				t.Run(format+"/"+selection+"/"+entry.name, func(t *testing.T) {
					unsupported := collection
					if format == "macOS bytes" {
						unsupported.file = "/fonts/Collection.ttf"
					}
					faces := []faceFixture{unsupported}
					if selection != "unsupported only" {
						faces = append(faces, regular)
					}
					if selection == "ambiguous" {
						other := regular
						other.file = "/fonts/Other.ttf"
						faces = append(faces, other)
					}
					provider := fontfind.ProviderFontconfig
					if format == "macOS catalog" || format == "macOS bytes" {
						provider = fontfind.ProviderMacOS
					}
					h := catalogFixture(provider, faces...)
					if format == "legacy fontconfig" {
						data := ""
						for _, face := range faces {
							data += face.file + ": " + face.family + ":style=Regular\n"
						}
						h.config.fsys.(fstest.MapFS)["fontconfig/fontlist.txt"].Data = []byte(data)
					}
					if format == "macOS bytes" {
						h.add(unsupported.file, []byte("ttcf"))
					}
					f, err := entry.find("app", h, regular.family)
					switch selection {
					case "unique":
						if err != nil || f.Path() != "Regular.ttf" {
							t.Fatalf("usable candidate lost: path=%q, err=%v", f.Path(), err)
						}
						if data, err := f.ReadFontData(); err != nil || string(data) != string(fixtureBytes(regular)) {
							t.Fatalf("selected bytes = %q, %v", data, err)
						}
						if format == "legacy fontconfig" && f.Match().Quality != fontfind.MatchUnverified {
							t.Fatalf("legacy metadata became verified: %+v", f.Match())
						}
					case "unsupported only":
						if !errors.Is(err, fontfind.ErrUnsupported) || f.Path() != "" {
							t.Fatalf("unsupported-only lookup = %q, %v", f.Path(), err)
						}
					case "ambiguous":
						if !errors.Is(err, fontfind.ErrAmbiguous) || !errors.Is(err, fontfind.ErrUnsupported) || f.Match().Quality != fontfind.MatchAmbiguous {
							t.Fatalf("ambiguity or unsupported cause lost: %+v, %v", f.Match(), err)
						}
					}
					// An otherwise exact standalone candidate must never repair a
					// strict lookup with an unsupported requested-family candidate.
					r := fontfind.Request{Family: regular.family, Weight: regular.weight, Slant: regular.slant}
					f, err = FindLocalFontStrict(context.Background(), "app", h, r)
					if !errors.Is(err, fontfind.ErrUnsupported) || f.Path() != "" || f.Match().IsExact(r) {
						t.Fatalf("strict rejection lost: %+v, %v", f.Match(), err)
					}
				})
			}
		}
	}
}

func TestLegacyFontconfigSkipsUnsupportedPatternMatch(t *testing.T) {
	regular := "/fonts/Regular.ttf: Readable:style=Regular\n"
	collection := "/fonts/Collection.ttc: Readable Collection:style=Regular\n"
	for _, data := range []string{regular + collection, collection + regular} {
		for _, entry := range fontLookupEntryPoints {
			h := newCatalogIO(fontfind.ProviderFontconfig, []byte(data))
			h.add("/fonts/Regular.ttf", []byte("readable"))
			f, err := entry.find("app", h, "Readable")
			if err != nil || f.Path() != "Regular.ttf" {
				t.Fatalf("%s: usable pattern match lost: path=%q, err=%v", entry.name, f.Path(), err)
			}
		}
	}
}

func TestBareFilenameRetainsSource(t *testing.T) {
	for _, entry := range fontLookupEntryPoints {
		for _, source := range []string{"host", "virtual", "missing virtual"} {
			t.Run(entry.name+"/"+source, func(t *testing.T) {
				t.Chdir(t.TempDir())
				const name = "Local Font.ttf"
				if err := os.WriteFile(name, []byte("host bytes"), 0600); err != nil {
					t.Fatal(err)
				}
				var host IO
				if source != "host" {
					files := fstest.MapFS{}
					if source == "virtual" {
						files[name] = &fstest.MapFile{Data: []byte("virtual bytes")}
					}
					host = &fileIO{fontDir: ".", fontFS: files}
				}
				// Only host discovery uses this existing file. Byte loading must
				// still use the injected filesystem, even if its file is missing.
				f, err := entry.find("", host, name)
				if err != nil || f.Path() != name || f.Match().Quality != fontfind.MatchUnverified {
					t.Fatalf("bare filename lookup = %q, %+v, %v", f.Path(), f.Match(), err)
				}
				local, ok := f.LocalPath()
				wantSource := fontfind.SourceFilesystem
				wantBytes := "virtual bytes"
				if source == "host" {
					wantSource, wantBytes = fontfind.SourceLocalFile, "host bytes"
					if !ok || !filepath.IsAbs(local) {
						t.Fatalf("missing absolute local path: %q, %v", local, ok)
					}
					if data, err := os.ReadFile(local); err != nil || string(data) != wantBytes {
						t.Fatalf("local path bytes = %q, %v", data, err)
					}
				} else if ok || local != "" {
					t.Fatalf("virtual resource inferred a local path: %q", local)
				}
				want := fontfind.Provenance{Provider: fontfind.ProviderDirectory, Source: wantSource, Origin: name}
				if f.Provenance() != want {
					t.Fatalf("provenance = %+v, want %+v", f.Provenance(), want)
				}
				// Loading later must retain the selected source and anchored root.
				t.Chdir(t.TempDir())
				data, err := f.ReadFontData()
				if source == "missing virtual" {
					if !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("missing virtual file used host bytes: %q, %v", data, err)
					}
				} else if err != nil || string(data) != wantBytes {
					t.Fatalf("retained bytes = %q, %v; want %q", data, err, wantBytes)
				}
			})
		}
	}
}

type cancelOnFontDirIO struct {
	*catalogIO
	cancel context.CancelFunc
}

func (h *cancelOnFontDirIO) DirFS(dir string) fs.FS {
	fsys := h.catalogIO.DirFS(dir)
	if filepath.Clean(dir) == filepath.Clean("/fonts") {
		h.cancel()
	}
	return fsys
}

func TestFontconfigCancellationDuringResourceBinding(t *testing.T) {
	face := faceFixture{"/fonts/Regular.ttf", "Selected", 400, fontfind.SlantUpright}
	r := fontfind.Request{Family: face.family, Weight: face.weight, Slant: face.slant}
	for _, oneShot := range []bool{false, true} {
		ctx, cancel := context.WithCancel(context.Background())
		h := &cancelOnFontDirIO{catalogFixture(fontfind.ProviderFontconfig, face), cancel}
		lookup := FindStrict("app", h)
		if oneShot {
			lookup = func(ctx context.Context, r fontfind.Request) (fontfind.ScalableFont, error) {
				return FindLocalFontStrict(ctx, "app", h, r)
			}
		}
		f, err := lookup(ctx, r)
		cancel()
		var detail *fontfind.LookupError
		if !errors.Is(err, context.Canceled) || !errors.As(err, &detail) || detail.Provider != fontfind.ProviderFontconfig || f.Match().IsExact(r) || f.Path() != "" {
			t.Fatalf("cancellation became success: %+v, %v", f.Match(), err)
		}
		// A canceled caller must not poison the reusable catalog.
		f, err = lookup(context.Background(), r)
		if err != nil || !f.Match().IsExact(r) || h.reads(face.file) != 0 {
			t.Fatalf("subsequent lookup = %+v, %v; fontconfig reads=%d", f.Match(), err, h.reads(face.file))
		}
	}
}
