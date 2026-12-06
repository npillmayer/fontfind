package systemfont

import (
	"fmt"
	"strings"
	"sync"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/internal/catalogjson"
)

// Saved system_profiler -json SPFontsDataType schema. Style, fullname, and
// version are deliberately not selection authorities.
type macFace struct {
	Name    string `json:"_name"`
	Family  string `json:"family"`
	Enabled string `json:"enabled"`
	Valid   string `json:"valid"`
}

type macFile struct {
	Path      string    `json:"path"`
	Enabled   string    `json:"enabled"`
	Valid     string    `json:"valid"`
	Typefaces []macFace `json:"typefaces"`
}

func parseMacOS(data []byte) ([]candidate, error) {
	var saved struct {
		Files []macFile `json:"SPFontsDataType"`
	}
	if err := catalogjson.Unmarshal(data, &saved); err != nil {
		return nil, fmt.Errorf("%w: %w", fontfind.ErrInvalidCatalog, err)
	}
	if saved.Files == nil {
		return nil, fmt.Errorf("%w: missing SPFontsDataType array", fontfind.ErrInvalidCatalog)
	}
	yes := func(value string) bool { return strings.EqualFold(value, "yes") }
	var entries []candidate
	for _, file := range saved.Files {
		if !yes(file.Enabled) || !yes(file.Valid) {
			continue
		}
		faces := make(map[macFace]bool)
		for _, face := range file.Typefaces {
			if yes(face.Enabled) && yes(face.Valid) && strings.TrimSpace(face.Family) != "" {
				faces[face] = true
			}
		}
		if len(faces) > 0 && file.Path == "" {
			return nil, fmt.Errorf("%w: enabled font has no file path", fontfind.ErrInvalidCatalog)
		}
		for face := range faces {
			c := candidate{path: file.Path, attributes: fontfind.Attributes{Family: face.Family}, macTypefaceName: face.Name}
			if collectionPath(file.Path) || len(faces) > 1 {
				c.problem = fmt.Errorf("%w: collection or multiple faces in one file", fontfind.ErrUnsupported)
			}
			entries = append(entries, c)
		}
	}
	return entries, nil
}

type fileMetadata struct {
	once       sync.Once
	resource   fontfind.ScalableFont
	attributes fontfind.Attributes
	err        error
}

// Called only after literal family filtering. Metadata and later byte loading
// use the same retained FS, never an inferred OS path.
func (s *systemService) inspectMacOS(host IO, c candidate) (fontfind.ScalableFont, fontfind.Attributes, error) {
	value, _ := s.metadata.LoadOrStore(c.path, &fileMetadata{})
	m := value.(*fileMetadata)
	m.once.Do(func() {
		m.resource = resource(host, c, fontfind.ProviderMacOS)
		data, err := m.resource.ReadFontData()
		if err == nil {
			m.attributes, err = fontAttributes(data)
		}
		if err != nil {
			m.err = failure(fontfind.ProviderMacOS, "font metadata", c.path, err)
		}
	})
	attributes := m.attributes
	attributes.Family = c.attributes.Family
	return m.resource, attributes, m.err
}
