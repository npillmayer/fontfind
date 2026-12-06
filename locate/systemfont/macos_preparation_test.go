package systemfont

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

// Reuse the synthetic collection, making its second face part of the first
// family. Equal-length replacements keep table offsets valid; PostScript names
// FixtureFirst/FixtureSecond stay distinct. Extraction repairs table checksums.
func sameFamilyCollection(t *testing.T) []byte {
	t.Helper()
	data := preparedFixture(t, "collection.ttc")
	record := collectionTable(t, data, 1, "name")
	start, n := int(binary.BigEndian.Uint32(record[8:12])), int(binary.BigEndian.Uint32(record[12:16]))
	names := data[start : start+n]
	names = bytes.ReplaceAll(names, []byte("Fixture Second"), []byte("Fixture First "))
	names = bytes.ReplaceAll(names, []byte("\x00F\x00i\x00x\x00t\x00u\x00r\x00e\x00 \x00S\x00e\x00c\x00o\x00n\x00d"), []byte("\x00F\x00i\x00x\x00t\x00u\x00r\x00e\x00 \x00F\x00i\x00r\x00s\x00t\x00 "))
	copy(data[start:start+n], names)
	return data
}

func collectionTable(t *testing.T, data []byte, index int, tag string) []byte {
	t.Helper()
	off := int(binary.BigEndian.Uint32(data[12+4*index : 16+4*index]))
	count := int(binary.BigEndian.Uint16(data[off+4 : off+6]))
	for i := 0; i < count; i++ {
		record := data[off+12+i*16 : off+28+i*16]
		if string(record[:4]) == tag {
			return record
		}
	}
	t.Fatalf("fixture face %d missing %s", index, tag)
	return nil
}

func macPreparationFixture(t *testing.T, data []byte, faces ...macFace) *catalogIO {
	t.Helper()
	saved := struct {
		Files []macFile `json:"SPFontsDataType"`
	}{[]macFile{{Path: "/fonts/c.ttc", Enabled: "yes", Valid: "yes", Typefaces: faces}}}
	catalog, err := json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	h := newCatalogIO(fontfind.ProviderMacOS, catalog)
	h.add("/fonts/c.ttc", data)
	return h
}

func activeMacTypeface(name string) macFace {
	return macFace{Name: name, Family: "Fixture First", Enabled: "yes", Valid: "yes"}
}

func TestMacPreparationEnabledTypefaceIdentity(t *testing.T) {
	for _, status := range []string{"disabled", "invalid", "missing status", "unlisted", "enabled"} {
		for _, openOnly := range []bool{false, true} {
			t.Run(status+map[bool]string{true: "/Open", false: "/ReadFile"}[openOnly], func(t *testing.T) {
				faces := []macFace{activeMacTypeface("FixtureFirst"), activeMacTypeface("FixtureSecond")}
				switch status {
				case "disabled":
					faces[1].Enabled = "no"
				case "invalid":
					faces[1].Valid = "no"
				case "missing status":
					faces[1].Enabled = ""
				case "unlisted":
					faces = faces[:1]
				}
				// Duplicate records and order must not create ambiguity or admit an
				// inactive sibling. Both same-family faces exist in the file.
				faces = append(faces, faces[0])
				slices.Reverse(faces)
				h := macPreparationFixture(t, sameFamilyCollection(t), faces...)
				h.openOnly = openOnly
				for _, weight := range []float64{400, 700} {
					r := matchRequest("Fixture First")
					r.Weights = []matching.WeightPreference{{Value: weight}}
					before := h.reads("/fonts/c.ttc")
					got, err := MatchCatalogsForPreparation(nil, r, MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
					if err != nil || h.reads("/fonts/c.ttc") != before+1 {
						t.Fatal(got, err)
					}
					if weight == 700 && status != "enabled" {
						if got.Confidence != matching.None || got.Preparation != nil {
							t.Fatalf("inactive face returned: %+v", got)
						}
						continue
					}
					index := 0
					if weight == 700 {
						index = 1
					}
					if got.Confidence != matching.High || got.Preparation == nil || got.Preparation.FaceIndex != index || got.Actual.Weight != weight {
						t.Fatal(got)
					}
					if _, known := got.Font.LocalPath(); known {
						t.Fatal("virtual filesystem acquired OS path")
					}
					prepared, err := got.Preparation.Prepare(nil, got.Font, nil, nil)
					if err != nil || prepared.Actual.Weight != weight {
						t.Fatal(prepared, err)
					}
				}
				// Ordinary and strict entry points still reject the collection.
				_, err := MatchCatalogs(nil, matchRequest("Fixture First"), MatchOptions{AppKey: "app"}, h)
				if !errors.Is(err, fontfind.ErrUnsupported) {
					t.Fatal("ordinary admission changed", err)
				}
				_, err = FindLocalFontStrict(nil, "app", h, fontfind.Request{Family: "Fixture First", Weight: 400, Slant: fontfind.SlantUpright})
				if !errors.Is(err, fontfind.ErrUnsupported) {
					t.Fatal("strict admission changed", err)
				}
			})
		}
	}
}

func TestMacPreparationRejectsEnabledBrokenSibling(t *testing.T) {
	for _, broken := range []string{"maxp", "unsupported", "identity", "catalog identity", "missing identity", "wrong family", "duplicate identity"} {
		t.Run(broken, func(t *testing.T) {
			data := sameFamilyCollection(t)
			faces := []macFace{activeMacTypeface("FixtureFirst"), activeMacTypeface("FixtureSecond")}
			want := fontfind.ErrUnverified
			switch broken {
			case "maxp":
				binary.BigEndian.PutUint32(collectionTable(t, data, 1, "maxp")[12:16], 5)
				want = fontfind.ErrInvalidFont
			case "unsupported":
				copy(collectionTable(t, data, 1, "glyf")[:4], "CFF2")
				want = fontfind.ErrUnsupported
			case "identity":
				binary.BigEndian.PutUint32(collectionTable(t, data, 1, "name")[12:16], 5)
			case "catalog identity":
				faces[1].Name = "NonexistentTypeface"
			case "missing identity":
				faces[1].Name = ""
			case "wrong family":
				faces[1].Name = "FixtureVariable"
			case "duplicate identity":
				copy(collectionTable(t, data, 1, "name")[4:], collectionTable(t, data, 0, "name")[4:])
				faces = faces[:1]
				want = fontfind.ErrAmbiguous
			}
			for _, openOnly := range []bool{false, true} {
				h := macPreparationFixture(t, data, faces...)
				h.openOnly = openOnly
				got, err := MatchCatalogsForPreparation(nil, matchRequest("Fixture First"), MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
				if !errors.Is(err, want) || got.Confidence != matching.None || got.Font.Path() != "" {
					t.Fatalf("enabled broken sibling hidden: %+v, %v", got, err)
				}
				var detail *fontfind.LookupError
				if !errors.As(err, &detail) || detail.Provider != fontfind.ProviderMacOS || detail.Path != "/fonts/c.ttc" {
					t.Fatal("missing error provenance", err)
				}
			}
		})
	}
}

func TestMacPreparationIdentifiesMalformedInactiveFace(t *testing.T) {
	data := sameFamilyCollection(t)
	binary.BigEndian.PutUint32(collectionTable(t, data, 1, "maxp")[12:16], 5)
	faces := []macFace{activeMacTypeface("FixtureFirst"), activeMacTypeface("FixtureSecond")}
	faces[1].Enabled = "no"
	h := macPreparationFixture(t, data, faces...)
	got, err := MatchCatalogsForPreparation(nil, matchRequest("Fixture First"), MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
	if err != nil || got.Confidence != matching.High || got.Preparation.FaceIndex != 0 {
		t.Fatal(got, err)
	}
	var source fontfind.ScalableFont
	source.SetFS(h.DirFS("/fonts"), "c.ttc")
	info, err := fontfind.InspectFont(nil, source)
	if err != nil || info.Faces[1].PostScriptName != "FixtureSecond" || !errors.Is(info.Faces[1].PreparationError, fontfind.ErrInvalidFont) {
		t.Fatal(info, err)
	}
}

func TestMacPreparationStandaloneWithoutIdentity(t *testing.T) {
	h := macPreparationFixture(t, preparedFixture(t, "instance-default.ttf"), macFace{Family: "Fixture Variable", Enabled: "yes", Valid: "yes"})
	got, err := MatchCatalogsForPreparation(nil, matchRequest("Fixture Variable"), MatchOptions{AppKey: "app"}, PreparationOptions{}, h)
	if err != nil || got.Confidence != matching.High || got.Preparation != nil {
		t.Fatal(got, err)
	}
}
