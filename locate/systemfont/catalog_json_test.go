package systemfont

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/googlefont"
	"github.com/npillmayer/fontfind/matching"
)

const jsonWindowsFace = `{"File":"C:\\Fonts\\Regular.ttf","Scope":"System","FamilyNames":[{"Name":"Example","Language":"en"}],"Weight":400,"Slant":"upright","Status":"supported","Format":"sfnt","FaceIndex":0,"FaceCount":1,"Variable":false}`
const jsonMacFile = `{"path":"/fonts/regular.ttf","enabled":"yes","valid":"yes","typefaces":[{"_name":"Example-Regular","family":"Example","enabled":"yes","valid":"yes"}]}`
const jsonGoogleFamily = `{"family":"Example","version":"v1","variants":["regular"],"files":{"regular":"https://fonts.gstatic.com/s/example/regular.ttf"}}`

func savedJSON(provider fontfind.Provider, record string) string {
	switch provider {
	case fontfind.ProviderWindows:
		return `{"Version":1,"Complete":true,"Fonts":[` + record + `]}`
	case fontfind.ProviderMacOS:
		return `{"SPFontsDataType":[` + record + `]}`
	default:
		return `{"items":[` + record + `]}`
	}
}

func TestCatalogConflictingJSONFields(t *testing.T) {
	for _, tc := range []struct {
		name          string
		provider      fontfind.Provider
		before, after string
	}{
		{"Windows incomplete then complete", fontfind.ProviderWindows, `"Complete":true`, `"Complete":false,"Complete":true`},
		{"Windows complete then incomplete", fontfind.ProviderWindows, `"Complete":true`, `"Complete":true,"Complete":false`},
		{"Windows envelope case", fontfind.ProviderWindows, `"Complete":true`, `"Complete":false,"complete":true`},
		{"Windows identical assignment", fontfind.ProviderWindows, `"Complete":true`, `"Complete":true,"Complete":true`},
		{"Windows array shadow", fontfind.ProviderWindows, `"Fonts":[`, `"Fonts":[],"fonts":[`},
		{"Windows variable then static", fontfind.ProviderWindows, `"Variable":false`, `"Variable":true,"Variable":false`},
		{"Windows static then variable", fontfind.ProviderWindows, `"Variable":false`, `"Variable":false,"Variable":true`},
		{"Windows variable case", fontfind.ProviderWindows, `"Variable":false`, `"Variable":true,"variable":false`},
		{"Windows variable escaped", fontfind.ProviderWindows, `"Variable":false`, `"Variable":true,"Vari\u0061ble":false`},
		{"Windows variable null", fontfind.ProviderWindows, `"Variable":false`, `"Variable":null,"Variable":false`},
		{"Windows support Unicode fold", fontfind.ProviderWindows, `"Status":"supported"`, `"Status":"unsupported","ſtatus":"supported"`},
		{"Windows face count", fontfind.ProviderWindows, `"FaceCount":1`, `"FaceCount":2,"FaceCount":1`},
		{"Windows nested alias", fontfind.ProviderWindows, `"Name":"Example"`, `"Name":"Other","name":"Example"`},
		{"macOS array shadow", fontfind.ProviderMacOS, `"SPFontsDataType":[`, `"SPFontsDataType":[],"spfontsdatatype":[`},
		{"macOS file activation", fontfind.ProviderMacOS, `"enabled":"yes"`, `"enabled":"no","enabled":"yes"`},
		{"macOS file path", fontfind.ProviderMacOS, `"path":"/fonts/regular.ttf"`, `"path":"/fonts/collection.ttc","path":"/fonts/regular.ttf"`},
		{"macOS typeface family", fontfind.ProviderMacOS, `"family":"Example"`, `"family":"Other","FAMILY":"Example"`},
		{"macOS identity escaped", fontfind.ProviderMacOS, `"_name":"Example-Regular"`, `"_name":"Wrong","_na\u006de":"Example-Regular"`},
		{"Google array shadow", fontfind.ProviderGoogleFonts, `"items":[`, `"items":[],"ITEMS":[`},
		{"Google axes shadow", fontfind.ProviderGoogleFonts, `"version":"v1"`, `"axes":[{"tag":"wght"}],"AXES":[],"version":"v1"`},
		{"Google nested URL", fontfind.ProviderGoogleFonts, `"regular":"https://fonts.gstatic.com/s/example/regular.ttf"`, `"regular":"https://fonts.gstatic.com/s/example/variable.woff2","reg\u0075lar":"https://fonts.gstatic.com/s/example/regular.ttf"`},
		{"Google family case", fontfind.ProviderGoogleFonts, `"family":"Example"`, `"family":"Other","Family":"Example"`},
		{"Google ignored metadata", fontfind.ProviderGoogleFonts, `"version":"v1"`, `"version":"v1","extra":{"nested":[{"x":1,"x":2}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := map[fontfind.Provider]string{fontfind.ProviderWindows: jsonWindowsFace, fontfind.ProviderMacOS: jsonMacFile, fontfind.ProviderGoogleFonts: jsonGoogleFamily}[tc.provider]
			original := savedJSON(tc.provider, record)
			bad := strings.Replace(original, tc.before, tc.after, 1)
			if bad == original || !json.Valid([]byte(bad)) {
				t.Fatal("invalid regression fixture")
			}
			data := []byte(bad)
			if tc.provider == fontfind.ProviderWindows {
				data = append([]byte{0xef, 0xbb, 0xbf}, data...)
			}
			for _, openOnly := range []bool{false, true} {
				h, _ := managementSource(data, openOnly)
				source := CatalogSource{tc.provider, "catalogs/saved"}
				inspection, err := InspectCatalog(nil, source, h)
				if !errors.Is(err, fontfind.ErrInvalidCatalog) || !reflect.DeepEqual(inspection, CatalogInspection{}) || !strings.Contains(err.Error(), "duplicate JSON field") {
					t.Fatalf("inspection accepted conflicting fields: %+v, %v", inspection, err)
				}
				var detail *fontfind.LookupError
				if !errors.As(err, &detail) || detail.Provider != tc.provider || detail.Path != source.Path {
					t.Fatalf("lost source identity: %v", err)
				}
				destination := filepath.Join(t.TempDir(), "catalog")
				if err := os.WriteFile(destination, []byte(original), 0600); err != nil {
					t.Fatal(err)
				}
				got, err := ImportCatalog(nil, ImportOptions{Source: source, OutputPath: destination}, h)
				if !errors.Is(err, fontfind.ErrInvalidCatalog) || got != (ImportResult{}) {
					t.Fatalf("import accepted conflicting fields: %+v, %v", got, err)
				}
				assertCatalogFile(t, destination, []byte(original))
				options := MatchOptions{Catalogs: []CatalogSource{source}}
				ordinary, err := MatchCatalogs(nil, matchRequest("Example"), options, h)
				if !errors.Is(err, fontfind.ErrInvalidCatalog) || ordinary.Confidence != matching.None || ordinary.Font.Path() != "" {
					t.Fatalf("matching accepted conflict: %+v, %v", ordinary, err)
				}
				prepared, err := MatchCatalogsForPreparation(nil, matchRequest("Example"), options, PreparationOptions{}, h)
				if !errors.Is(err, fontfind.ErrInvalidCatalog) || prepared.Confidence != matching.None || prepared.Font.Path() != "" {
					t.Fatalf("preparation matching accepted conflict: %+v, %v", prepared, err)
				}
				for _, dir := range h.dirs {
					if filepath.Clean(dir) != "catalogs" {
						t.Fatalf("validation opened font directory: %s", dir)
					}
				}
				if tc.provider != fontfind.ProviderGoogleFonts {
					strictHost := newCatalogIO(tc.provider, data)
					strictHost.openOnly = openOnly
					request := fontfind.Request{Family: "Example", Weight: 400, Slant: fontfind.SlantUpright}
					font, err := FindStrict("app", strictHost)(nil, request)
					if !errors.Is(err, fontfind.ErrInvalidCatalog) || font.Path() != "" || font.Match().IsExact(request) {
						t.Fatalf("strict lookup accepted conflict: %+v, %v", font.Match(), err)
					}
					if len(strictHost.dirs) != 0 {
						t.Fatal("strict validation opened font directories")
					}
				} else {
					if count, err := googlefont.ValidateCatalog(data); !errors.Is(err, fontfind.ErrInvalidCatalog) || count != 0 {
						t.Fatalf("Google validation: %d, %v", count, err)
					}
					if records, err := googlefont.InspectCatalog(data); !errors.Is(err, fontfind.ErrInvalidCatalog) || records != nil {
						t.Fatalf("Google inspection: %v, %v", records, err)
					}
				}
			}
			// Explicit refresh must reject the same exporter/HTTP response before publication.
			destination := filepath.Join(t.TempDir(), "catalog")
			if err := os.WriteFile(destination, []byte(original), 0600); err != nil {
				t.Fatal(err)
			}
			options := RefreshOptions{Provider: tc.provider, OutputPath: destination}
			stage := ""
			var runner CommandRunner
			if tc.provider == fontfind.ProviderGoogleFonts {
				options.GoogleAPIKey = "controlled"
				options.HTTPClient = &http.Client{Transport: googleTransport(func(*http.Request) (*http.Response, error) {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(bad))}, nil
				})}
				runner = func(context.Context, string, ...string) ([]byte, error) {
					t.Fatal("Google refresh executed command")
					return nil, nil
				}
			} else {
				runner = fakeRefresh(t, tc.provider, data, &stage)
			}
			refreshed, err := RefreshCatalog(nil, options, runner)
			if !errors.Is(err, fontfind.ErrInvalidCatalog) || refreshed != (RefreshResult{}) {
				t.Fatalf("refresh accepted conflict: %+v, %v", refreshed, err)
			}
			assertCatalogFile(t, destination, []byte(original))
			if stage != "" {
				if _, err := os.Stat(stage); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("export staging leaked: %v", err)
				}
			}
		})
	}
}

func TestCatalogJSONDistinctMetadataAndRepeatedRecords(t *testing.T) {
	for _, provider := range []fontfind.Provider{fontfind.ProviderWindows, fontfind.ProviderMacOS, fontfind.ProviderGoogleFonts} {
		record := map[fontfind.Provider]string{fontfind.ProviderWindows: jsonWindowsFace, fontfind.ProviderMacOS: jsonMacFile, fontfind.ProviderGoogleFonts: jsonGoogleFamily}[provider]
		// Unknown keys retain their normal case-sensitive semantics; identical
		// records in arrays retain each reader's existing deduplication policy.
		original := `{"extra":{"Name":1,"name":2,"number":1e1000},` + savedJSON(provider, record+","+record)[1:]
		data := []byte(original)
		if provider == fontfind.ProviderWindows {
			data = append([]byte{0xef, 0xbb, 0xbf}, data...)
		}
		h, _ := managementSource(data, false)
		source := CatalogSource{provider, "catalogs/saved"}
		inspected, err := InspectCatalog(nil, source, h)
		if err != nil || len(inspected.Records) == 0 {
			t.Fatalf("valid catalog rejected for %s: %v", provider, err)
		}
		path := filepath.Join(t.TempDir(), "catalog")
		if got, err := ImportCatalog(nil, ImportOptions{Source: source, OutputPath: path}, h); err != nil || got.Entries != len(inspected.Records) {
			t.Fatalf("valid import: %+v, %v", got, err)
		}
		assertCatalogFile(t, path, data)
		if provider == fontfind.ProviderWindows {
			request := fontfind.Request{Family: "Example", Weight: 400, Slant: fontfind.SlantUpright}
			font, err := FindStrict("app", newCatalogIO(provider, data))(nil, request)
			if err != nil || !font.Match().IsExact(request) {
				t.Fatalf("changed valid strict match: %+v, %v", font.Match(), err)
			}
		}
	}
}
