package systemfont

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"golang.org/x/image/font"
)

var fontLookupEntryPoints = []struct {
	name string
	find func(string, IO, string) (fontfind.ScalableFont, error)
}{
	{"Find", func(appkey string, hostio IO, pattern string) (fontfind.ScalableFont, error) {
		return Find(appkey, hostio)(fontfind.Descriptor{Pattern: pattern})
	}},
	{"FindLocalFont", func(appkey string, hostio IO, pattern string) (fontfind.ScalableFont, error) {
		return FindLocalFont(appkey, hostio, pattern, font.StyleNormal, font.WeightNormal)
	}},
}

// fileIO routes the catalog and selected font to separate virtual filesystems.
// Unknown directories stay virtual too; there is no host filesystem fallback.
type fileIO struct {
	catalog      fs.FS
	fontDir      string
	fontFS       fs.FS
	fontDirCalls int
}

func (f *fileIO) UserConfigDir() (string, error)      { return "config", nil }
func (f *fileIO) ReadAll(r io.Reader) ([]byte, error) { return io.ReadAll(r) }
func (f *fileIO) DirFS(dir string) fs.FS {
	switch filepath.Clean(dir) {
	case filepath.Join("config", "app"):
		return f.catalog
	case f.fontDir:
		f.fontDirCalls++
		return f.fontFS
	default:
		return fstest.MapFS{}
	}
}

// readProbe distinguishes fs.ReadFileFS dispatch from the Open-based path.
// Injected errors avoid relying on OS permission bits or the test user's rights.
type readProbe struct {
	fsys      fs.FS
	err       error
	readFiles int
	opens     int
}

func (f *readProbe) Open(name string) (fs.File, error) {
	f.opens++
	if f.err != nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: f.err}
	}
	return f.fsys.Open(name)
}

func (f *readProbe) ReadFile(name string) ([]byte, error) {
	f.readFiles++
	if f.err != nil {
		return nil, &fs.PathError{Op: "readfile", Path: name, Err: f.err}
	}
	return fs.ReadFile(f.fsys, name)
}

func TestSelectedFontIO(t *testing.T) {
	for _, entry := range fontLookupEntryPoints {
		for _, route := range []string{"catalog", "directory"} {
			for _, tc := range []struct {
				name     string
				hostFile bool
				missing  bool
				readErr  error
				openOnly bool
			}{
				{name: "virtual only"},
				{name: "virtual beats host", hostFile: true},
				{name: "missing virtual", hostFile: true, missing: true},
				{name: "unreadable virtual", hostFile: true, readErr: fs.ErrPermission},
				{name: "Open fallback", hostFile: true, openOnly: true},
				{name: "Open error", hostFile: true, openOnly: true, readErr: fs.ErrPermission},
			} {
				if route == "directory" && !tc.hostFile {
					continue // Host lookup needs a real candidate before IO supplies its bytes.
				}
				t.Run(entry.name+"/"+route+"/"+tc.name, func(t *testing.T) {
					// Relative catalog paths keep this fixture independent of drive letters
					// and the legacy catalog parser's colon-delimited format.
					t.Chdir(t.TempDir())
					fontDir := "fonts with spaces"
					const filename = "Selected Font.ttf"
					fontpath := filepath.Join(fontDir, filename)
					if tc.hostFile {
						if err := os.MkdirAll(fontDir, 0750); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(fontpath, []byte("host bytes"), 0600); err != nil {
							t.Fatal(err)
						}
					} else if _, err := os.Stat(fontpath); !errors.Is(err, fs.ErrNotExist) {
						t.Fatalf("virtual-only fixture has unexpected host state: %v", err)
					}

					virtual := fstest.MapFS{}
					if !tc.missing {
						virtual[filename] = &fstest.MapFile{Data: []byte("virtual bytes")}
					}
					probe := &readProbe{fsys: virtual, err: tc.readErr}
					host := &fileIO{catalog: fstest.MapFS{}, fontDir: fontDir, fontFS: probe}
					if tc.openOnly {
						host.fontFS = struct{ fs.FS }{probe} // Hide ReadFile to exercise fs.ReadFile's fallback.
					}
					pattern := fontpath
					if route == "catalog" {
						pattern = "Probe"
						host.catalog = fstest.MapFS{
							"fontconfig/fontlist.txt": &fstest.MapFile{
								Data: []byte(fmt.Sprintf("%s: Probe:style=Regular\n", fontpath)),
							},
						}
					}
					// In the directory route, go-findfont's existing-path shortcut
					// supplies a controlled result without scanning installed fonts.
					selected, err := entry.find("app", host, pattern)
					if err != nil {
						t.Fatal(err)
					}
					if selected.Path() != filename {
						t.Fatalf("Path() = %q, want %q", selected.Path(), filename)
					}
					if p, ok := selected.LocalPath(); ok || p != "" {
						t.Fatalf("injected filesystem inferred OS path %q", p)
					}
					provider := fontfind.ProviderFontconfig
					if route == "directory" {
						provider = fontfind.ProviderDirectory
					}
					if got := selected.Provenance(); got.Provider != provider || got.Source != fontfind.SourceFilesystem || got.Origin != fontpath {
						t.Fatalf("selected provenance = %+v", got)
					}
					// The resource must retain the selected FS rather than consulting IO again.
					host.fontFS = fstest.MapFS{filename: &fstest.MapFile{Data: []byte("replacement bytes")}}
					wantErr := tc.readErr
					if tc.missing {
						wantErr = fs.ErrNotExist
					}
					const reads = 3
					for range reads {
						data, err := selected.ReadFontData()
						if wantErr != nil {
							var pathErr *fs.PathError
							if !errors.Is(err, wantErr) || !errors.As(err, &pathErr) || pathErr.Path != filename {
								t.Fatalf("ReadFontData() = %q, %v; want path error wrapping %v", data, err, wantErr)
							}
						} else if err != nil || string(data) != "virtual bytes" {
							t.Fatalf("ReadFontData() = %q, %v; want virtual bytes", data, err)
						}
					}
					if host.fontDirCalls != 1 {
						t.Errorf("selected font DirFS calls = %d, want 1", host.fontDirCalls)
					}
					wantReadFiles, wantOpens := reads, 0
					if tc.openOnly {
						wantReadFiles, wantOpens = 0, reads
					}
					if probe.readFiles != wantReadFiles || probe.opens != wantOpens {
						t.Errorf("ReadFile/Open calls = %d/%d, want %d/%d", probe.readFiles, probe.opens, wantReadFiles, wantOpens)
					}
				})
			}
		}
	}
}

func TestSelectedFontSystemIO(t *testing.T) {
	fontpath := filepath.Join(t.TempDir(), "Host Font.ttf")
	if err := os.WriteFile(fontpath, []byte("host fixture bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, entry := range fontLookupEntryPoints {
		for _, tc := range []struct {
			name string
			io   IO
		}{
			{"nil", nil},
			{"system", &systemIO{}},
		} {
			t.Run(entry.name+"/"+tc.name, func(t *testing.T) {
				// An empty app key bypasses config lookup; the explicit existing path
				// avoids dependence on user configuration and installed font directories.
				selected, err := entry.find("", tc.io, fontpath)
				if err != nil {
					t.Fatal(err)
				}
				if selected.Path() != filepath.Base(fontpath) {
					t.Fatalf("Path() = %q, want basename", selected.Path())
				}
				if p, ok := selected.LocalPath(); !ok || p != fontpath {
					t.Fatalf("LocalPath() = %q, %v; want %q", p, ok, fontpath)
				}
				for range 3 {
					data, err := selected.ReadFontData()
					if err != nil || string(data) != "host fixture bytes" {
						t.Fatalf("ReadFontData() = %q, %v; want host fixture bytes", data, err)
					}
				}
			})
		}
	}
}
