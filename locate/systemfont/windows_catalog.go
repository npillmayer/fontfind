package systemfont

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strings"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/internal/catalogjson"
)

// The exporter checks container/face support while reading WPF metadata. Pointer
// fields distinguish missing evidence from false/zero. No font files are opened
// by this reader; like fontconfig, it trusts a complete, explicitly saved catalog.
type windowsCatalog struct {
	Version  int
	Complete *bool
	Fonts    []windowsFace
}

type windowsFamilyName struct {
	Language string
	Name     string
}

type windowsFace struct {
	Name, RegistryValue, File, Scope string
	FamilyNames                      []windowsFamilyName
	Weight                           float64
	Slant                            fontfind.Slant
	Status, Reason                   string
	Format                           string
	FaceIndex, FaceCount             *int
	Variable                         *bool
}

func parseWindowsCatalog(data []byte) ([]candidate, error) {
	var saved windowsCatalog
	if err := catalogjson.Unmarshal(bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf}), &saved); err != nil {
		return nil, fmt.Errorf("%w: %w", fontfind.ErrInvalidCatalog, err)
	}
	if saved.Version != 1 || saved.Fonts == nil {
		return nil, fmt.Errorf("%w: Windows Version 1 and Fonts array required", fontfind.ErrInvalidCatalog)
	}
	if saved.Complete == nil || !*saved.Complete {
		return nil, fmt.Errorf("%w: incomplete Windows export", fontfind.ErrUnverified)
	}
	var entries []candidate
	scopes := make(map[string]fontfind.RegistrationScope)
	for _, face := range saved.Fonts {
		if _, _, ok := splitWindowsPath(face.File); !ok {
			return nil, fmt.Errorf("%w: expected absolute Windows file path %q", fontfind.ErrInvalidCatalog, face.File)
		}
		var scope fontfind.RegistrationScope
		switch face.Scope {
		case "System":
			scope = fontfind.ScopeSystem
		case "User":
			scope = fontfind.ScopeUser
		default:
			return nil, fmt.Errorf("%w: invalid registration scope %q", fontfind.ErrInvalidCatalog, face.Scope)
		}
		scopes[face.File] |= scope
		if len(face.FamilyNames) == 0 {
			return nil, fmt.Errorf("%w: %s has no trustworthy family association", fontfind.ErrUnverified, face.File)
		}
		// Every exported localized name is a literal alias. Selection reports the
		// matched catalog alias as Actual.Family, never a guessed registry label.
		sort.Slice(face.FamilyNames, func(i, j int) bool {
			a, b := face.FamilyNames[i], face.FamilyNames[j]
			if a.Language != b.Language {
				return a.Language < b.Language
			}
			return a.Name < b.Name
		})
		for _, name := range face.FamilyNames {
			if strings.TrimSpace(name.Name) == "" {
				return nil, fmt.Errorf("%w: empty family association for %s", fontfind.ErrUnverified, face.File)
			}
			a := fontfind.Attributes{Family: name.Name, Weight: face.Weight, Slant: face.Slant}
			problem := windowsSupport(face)
			if (fontfind.Request{Family: a.Family, Weight: a.Weight, Slant: a.Slant}).Validate() != nil {
				if a.Weight < 1 || a.Weight > 1000 {
					a.Weight = 0
				}
				if a.Slant != fontfind.SlantUpright && a.Slant != fontfind.SlantItalic && a.Slant != fontfind.SlantOblique {
					a.Slant = fontfind.SlantUnknown
				}
				if problem == nil {
					problem = fontfind.ErrUnverified
				}
			}
			entries = append(entries, candidate{path: face.File, attributes: a, problem: problem,
				supportKnown: windowsSupport(face) == nil, preparationIndex: face.FaceIndex, preparationCount: face.FaceCount,
				variableDesign:     face.Variable != nil && *face.Variable,
				preparationProblem: windowsPreparationProblem(face), needsInspection: windowsSupport(face) != nil})
		}
	}
	for i := range entries {
		entries[i].scope = scopes[entries[i].path]
	}
	return entries, nil
}

func windowsPreparationProblem(face windowsFace) error {
	if face.Status == "unreadable" {
		return windowsSupport(face)
	}
	if face.Status != "supported" && face.Status != "unsupported" || face.FaceIndex == nil || face.FaceCount == nil || face.Variable == nil {
		return fmt.Errorf("%w: incomplete Windows preparation metadata", fontfind.ErrUnverified)
	}
	if *face.FaceIndex < 0 || *face.FaceCount < 1 || *face.FaceIndex >= *face.FaceCount {
		return fmt.Errorf("%w: invalid Windows face index/count", fontfind.ErrInvalidCatalog)
	}
	if face.Format != "sfnt" && face.Format != "collection" {
		return fmt.Errorf("%w: Windows format %q", fontfind.ErrUnsupported, face.Format)
	}
	// Do not reinterpret a general unsupported status as preparable without a
	// concrete collection/variation reason which inspection can resolve.
	_, base, _ := splitWindowsPath(face.File)
	if face.Status == "unsupported" && !*face.Variable && *face.FaceCount == 1 && *face.FaceIndex == 0 && face.Format == "sfnt" && !collectionPath(base) {
		return windowsSupport(face)
	}
	return nil
}

func windowsSupport(face windowsFace) error {
	// Explicitly unsupported facts override an optimistic or omitted Status.
	_, base, _ := splitWindowsPath(face.File)
	if collectionPath(base) || face.Status == "unsupported" || face.Format == "collection" ||
		(face.FaceCount != nil && *face.FaceCount != 1) || (face.FaceIndex != nil && *face.FaceIndex != 0) ||
		(face.Variable != nil && *face.Variable) || (face.Format != "" && face.Format != "sfnt") {
		return fmt.Errorf("%w: %s", fontfind.ErrUnsupported, face.Reason)
	}
	if face.Status == "unreadable" {
		reason := face.Reason
		if reason == "" {
			reason = "source unavailable during export"
		}
		return &fs.PathError{Op: "export font", Path: face.File, Err: errors.New(reason)}
	}
	if face.Status != "supported" || face.Format != "sfnt" || face.FaceCount == nil || face.FaceIndex == nil || face.Variable == nil {
		return fmt.Errorf("%w: %s", fontfind.ErrUnverified, face.Reason)
	}
	return nil
}

// Split lexically, without consulting the host or treating drive-relative paths
// as absolute. IO receives the catalog's directory spelling, not an inferred OS
// location. Device namespaces and alternate data streams are outside this schema.
func splitWindowsPath(file string) (dir, name string, ok bool) {
	p := strings.ReplaceAll(file, `\`, "/")
	if strings.ContainsAny(p, "\x00\r\n") {
		return "", "", false
	}
	var rest string
	switch {
	case len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1:3] == ":/":
		rest = p[3:]
	case strings.HasPrefix(p, "//"):
		parts := strings.Split(p[2:], "/")
		if len(parts) < 3 || parts[0] == "" || parts[0] == "." || parts[0] == "?" || parts[1] == "" {
			return "", "", false
		}
		rest = strings.Join(parts, "/")
	default:
		return "", "", false
	}
	if !fs.ValidPath(rest) || strings.ContainsAny(rest, ":*?\"") {
		return "", "", false
	}
	i := strings.LastIndexAny(file, `\/`)
	return file[:i+1], file[i+1:], true
}
