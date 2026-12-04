package systemfont

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/fontregistry"
	"github.com/npillmayer/fontfind/locate"
)

// Only configuration discovery is redirected; all DirFS calls use systemIO.
type catalogOSIO struct {
	systemIO
	config string
}

func (f *catalogOSIO) UserConfigDir() (string, error) { return f.config, nil }

func TestSystemProvenanceAndRegistry(t *testing.T) {
	for _, entry := range fontLookupEntryPoints {
		for _, provider := range []fontfind.Provider{fontfind.ProviderFontconfig, fontfind.ProviderDirectory} {
			t.Run(entry.name+"/"+string(provider), func(t *testing.T) {
				t.Chdir(t.TempDir())
				cwd, err := os.Getwd()
				if err != nil {
					t.Fatal(err)
				}
				var catalog strings.Builder
				for _, family := range []string{"First", "Second"} {
					dir := family + " fonts"
					if err := os.Mkdir(dir, 0750); err != nil {
						t.Fatal(err)
					}
					path := filepath.Join(dir, "Shared Name.ttf")
					if err := os.WriteFile(path, []byte(family), 0600); err != nil {
						t.Fatal(err)
					}
					fmt.Fprintf(&catalog, "%s: %s Extended:style=Regular\n", path, family)
				}
				if err := os.MkdirAll("config/app/fontconfig", 0750); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile("config/app/fontconfig/fontlist.txt", []byte(catalog.String()), 0600); err != nil {
					t.Fatal(err)
				}
				reg := fontregistry.New()
				calls := 0
				pipeline := locate.NewResolverPipeline(reg, func(_ context.Context, d fontfind.Descriptor) (fontfind.ScalableFont, error) {
					calls++
					if provider == fontfind.ProviderFontconfig {
						return entry.find("app", &catalogOSIO{config: "config"}, d.Pattern)
					}
					// The host existing-path shortcut controls directory fallback
					// without enumerating workstation-installed fonts.
					return entry.find("", nil, d.Pattern)
				})
				for range 2 {
					for _, family := range []string{"First", "Second"} {
						origin := filepath.Join(family+" fonts", "Shared Name.ttf")
						pattern := origin
						if provider == fontfind.ProviderFontconfig {
							pattern = family // An approximate request, not the selected path or full family.
						}
						f, err := pipeline.Resolve(context.Background(), fontfind.Descriptor{Pattern: pattern}).Font()
						if err != nil {
							t.Fatal(err)
						}
						want := fontfind.Provenance{Provider: provider, Source: fontfind.SourceLocalFile, Origin: origin}
						if f.Provenance() != want || f.Path() != "Shared Name.ttf" {
							t.Fatalf("selected provenance = %+v, Path = %q", f.Provenance(), f.Path())
						}
						p, ok := f.LocalPath()
						if !ok || p != filepath.Join(cwd, origin) {
							t.Fatalf("selected local path = %q, %v", p, ok)
						}
						for _, read := range []func() ([]byte, error){f.ReadFontData, func() ([]byte, error) { return os.ReadFile(p) }} {
							if data, err := read(); err != nil || string(data) != family {
								t.Fatalf("selected bytes = %q, %v; want %q", data, err, family)
							}
						}
						// Mutating the returned copy must not reset the cached value.
						f.SetFS(fstest.MapFS{}, "replacement")
					}
				}
				if calls != 2 {
					t.Fatalf("registry failed to bypass resolver: %d calls", calls)
				}
			})
		}
	}
}

func TestVirtualCatalogProvenance(t *testing.T) {
	fontDir := t.TempDir()
	const filename = "Virtual Font.ttf"
	path := filepath.Join(fontDir, filename)
	if strings.Contains(path, ":") {
		t.Skip("legacy fontconfig parser does not support drive-letter paths")
	}
	if err := os.WriteFile(path, []byte("host collision"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, entry := range fontLookupEntryPoints {
		t.Run(entry.name, func(t *testing.T) {
			probe := &readProbe{fsys: fstest.MapFS{filename: &fstest.MapFile{Data: []byte("virtual")}}}
			host := &fileIO{
				fontDir: fontDir, fontFS: probe,
				catalog: fstest.MapFS{"fontconfig/fontlist.txt": &fstest.MapFile{
					Data: []byte(fmt.Sprintf("%s: Selected Family:style=Regular\n", path)),
				}},
			}
			f, err := entry.find("app", host, "Selected")
			if err != nil {
				t.Fatal(err)
			}
			for range 3 {
				want := fontfind.Provenance{Provider: fontfind.ProviderFontconfig, Source: fontfind.SourceFilesystem, Origin: path}
				if f.Provenance() != want {
					t.Fatalf("virtual provenance = %+v", f.Provenance())
				}
				if p, ok := f.LocalPath(); ok || p != "" {
					t.Fatalf("catalog label inferred host path %q", p)
				}
			}
			if probe.opens != 0 || probe.readFiles != 0 || host.fontDirCalls != 1 {
				t.Fatal("provenance access performed I/O")
			}
			if data, err := f.ReadFontData(); err != nil || string(data) != "virtual" {
				t.Fatalf("virtual bytes = %q, %v", data, err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "host collision" {
				t.Fatalf("host file changed: %q, %v", data, err)
			}
		})
	}
}
