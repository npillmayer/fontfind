// Package collection gathers concrete fonts during project preparation and
// publishes a portable TySE fonts.yaml mapping with a project fonts directory.
//
// LoadRequirements reads explicit path/find source objects from YAML. Collect
// resolves every source, obtains or prepares its bytes and publishes the mapping
// after its fonts are in place. Catalogs, downloads, caching and helper execution
// are caller capabilities supplied through Options, not requirements-file policy.
//
// Normal repeat runs verify and reuse identical files and retain obsolete ones.
// Prune removes only unchanged, previously owned fonts after publication; use it
// when no reader needs an older mapping. Inspect Result.Publication even on error:
// a usable mapping can accompany a later cleanup failure. Source reads may use
// injected IO, but project publication always writes to the host filesystem.
package collection

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/systemfont"
	"github.com/npillmayer/fontfind/matching"
	"gopkg.in/yaml.v3"
)

// Source specifies exactly one explicit Path or catalog Find request. Face is a
// zero-based collection index, allowed only with Path; zero is never assumed.
// Axes describe coordinates, not permission to execute a preparation backend.
type Source struct {
	Path string
	Find *matching.Request
	Face *int
	Axes map[string]float64
}

// Rule keeps document-style selectors independent of the source preferences.
// Empty Family/Slant and zero Weight are wildcards. Slant uses CSS "normal",
// "italic", "oblique", whereas Find uses fontfind's "upright" terminology.
type Rule struct {
	Family string
	Weight int
	Slant  string
	Source Source
}

// Requirements is the input model, validated by LoadRequirements and Collect.
// Programmatic callers supply BaseDir
// for relative paths. Filename is the optional input location interpreted by IO;
// it is also protected from replacement. LoadRequirements sets both fields.
// Callers must not mutate requirements, options or IO during collection.
type Requirements struct {
	Default   Source
	Fallbacks []Source
	Rules     []Rule
	BaseDir   string
	Filename  string
}

const maxMetadataBytes = 4 << 20

type diskIO struct{}

func (diskIO) UserConfigDir() (string, error)      { return os.UserConfigDir() }
func (diskIO) DirFS(dir string) fs.FS              { return fontfind.LocalDirFS(dir) }
func (diskIO) ReadAll(r io.Reader) ([]byte, error) { return io.ReadAll(r) }

func contextOrBackground(ctx context.Context) context.Context {
	if ctx == nil {
		return context.Background()
	}
	return ctx
}
func ioOrDisk(host systemfont.IO) systemfont.IO {
	if host == nil {
		return diskIO{}
	}
	return host
}

// appendPath preserves symlink/.. traversal, unlike filepath.Join.
func appendPath(dir, name string) string {
	if dir == "" {
		return name
	}
	return strings.TrimRight(dir, string(os.PathSeparator)) + string(os.PathSeparator) + name
}
func resource(filename string, host systemfont.IO) (fontfind.ScalableFont, error) {
	dir, name := filepath.Split(filename)
	if name == "" || name == "." || name == ".." {
		return fontfind.ScalableFont{}, fmt.Errorf("expected a file path: %q", filename)
	}
	if dir == "" {
		dir = "."
	}
	f := fontfind.ScalableFont{Name: name}
	f.SetFSWithProvenance(host.DirFS(dir), name, fontfind.Provenance{Origin: filename})
	return f, nil
}

// LoadRequirements reads one YAML document through host (nil uses OS IO). It
// rejects shorthand sources, unknown/duplicate fields, aliases, merge keys and
// invalid types. It performs no font discovery, font reads or external actions.
func LoadRequirements(ctx context.Context, filename string, host systemfont.IO) (Requirements, error) {
	ctx = contextOrBackground(ctx)
	if err := ctx.Err(); err != nil {
		return Requirements{}, err
	}
	if host == nil && !filepath.IsAbs(filename) {
		cwd, err := os.Getwd()
		if err != nil {
			return Requirements{}, err
		}
		filename = appendPath(cwd, filename)
	}
	host = ioOrDisk(host)
	dir, name := filepath.Split(filename)
	if strings.TrimSpace(name) == "" || name == "." || name == ".." {
		return Requirements{}, fmt.Errorf("%w: requirements filename required", fontfind.ErrInvalidRequest)
	}
	if dir == "" {
		dir = "."
	}
	fsys := host.DirFS(dir)
	var data []byte
	var err error
	if reader, ok := fsys.(fs.ReadFileFS); ok {
		data, err = reader.ReadFile(name)
	} else {
		var file fs.File
		file, err = fsys.Open(name)
		if err == nil {
			data, err = host.ReadAll(io.LimitReader(file, maxMetadataBytes+1))
			err = errors.Join(err, file.Close())
		}
	}
	if err = errors.Join(err, ctx.Err()); err != nil {
		return Requirements{}, err
	}
	if len(data) > maxMetadataBytes {
		return Requirements{}, fmt.Errorf("requirements exceed %d bytes", maxMetadataBytes)
	}
	r, err := decodeRequirements(bytes.Clone(data))
	if err != nil {
		return Requirements{}, fmt.Errorf("%w: requirements %q: %v", fontfind.ErrInvalidRequest, filename, err)
	}
	r.BaseDir, r.Filename = dir, filename
	return r, nil
}

func yamlDocument(data []byte) (*yaml.Node, error) {
	d := yaml.NewDecoder(bytes.NewReader(data))
	var doc yaml.Node
	if err := d.Decode(&doc); err != nil {
		return nil, err
	}
	var extra yaml.Node
	if err := d.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("expected one YAML document")
	}
	if len(doc.Content) != 1 {
		return nil, fmt.Errorf("expected a YAML document")
	}
	if err := checkNode(doc.Content[0], 0); err != nil {
		return nil, err
	}
	return doc.Content[0], nil
}
func checkNode(n *yaml.Node, depth int) error {
	if depth > 64 {
		return fmt.Errorf("YAML nesting is too deep")
	}
	if n.Kind == yaml.AliasNode {
		return fmt.Errorf("YAML aliases are not supported")
	}
	if n.Kind == yaml.MappingNode {
		seen := map[string]bool{}
		for i := 0; i < len(n.Content); i += 2 {
			key := n.Content[i]
			if key.Kind != yaml.ScalarNode || key.Tag != "!!str" {
				return fmt.Errorf("mapping keys must be strings; merge keys are not supported")
			}
			if seen[key.Value] {
				return fmt.Errorf("duplicate field %q", key.Value)
			}
			seen[key.Value] = true
		}
	}
	for _, child := range n.Content {
		if err := checkNode(child, depth+1); err != nil {
			return err
		}
	}
	return nil
}
func fields(n *yaml.Node, allowed ...string) (map[string]*yaml.Node, error) {
	if n.Kind != yaml.MappingNode || n.Tag != "!!map" {
		return nil, fmt.Errorf("expected an object")
	}
	m := map[string]*yaml.Node{}
	for i := 0; i < len(n.Content); i += 2 {
		key := n.Content[i].Value
		ok := false
		for _, a := range allowed {
			if key == a {
				ok = true
				break
			}
		}
		if !ok {
			return nil, fmt.Errorf("unknown field %q", key)
		}
		m[key] = n.Content[i+1]
	}
	return m, nil
}
func textNode(n *yaml.Node) (string, error) {
	if n == nil || n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return "", fmt.Errorf("expected a string")
	}
	return n.Value, nil
}
func numberNode(n *yaml.Node, target any, integer bool) error {
	if n.Kind != yaml.ScalarNode || (n.Tag != "!!int" && (integer || n.Tag != "!!float")) {
		return fmt.Errorf("expected a number")
	}
	return n.Decode(target)
}
func sequence(n *yaml.Node) ([]*yaml.Node, error) {
	if n.Kind != yaml.SequenceNode || n.Tag != "!!seq" {
		return nil, fmt.Errorf("expected a list")
	}
	return n.Content, nil
}

func decodeRequirements(data []byte) (Requirements, error) {
	var r Requirements
	n, err := yamlDocument(data)
	if err != nil {
		return r, err
	}
	m, err := fields(n, "default", "fallbacks", "rules")
	if err != nil {
		return r, err
	}
	if m["default"] == nil {
		return r, fmt.Errorf("default is required")
	}
	r.Default, err = decodeSource(m["default"], false)
	if err != nil {
		return r, fmt.Errorf("default: %w", err)
	}
	if list := m["fallbacks"]; list != nil {
		nodes, err := sequence(list)
		if err != nil {
			return r, err
		}
		for i, n := range nodes {
			s, err := decodeSource(n, false)
			if err != nil {
				return r, fmt.Errorf("fallbacks[%d]: %w", i, err)
			}
			r.Fallbacks = append(r.Fallbacks, s)
		}
	}
	if list := m["rules"]; list != nil {
		nodes, err := sequence(list)
		if err != nil {
			return r, err
		}
		for i, n := range nodes {
			s, err := decodeSource(n, true)
			if err != nil {
				return r, fmt.Errorf("rules[%d]: %w", i, err)
			}
			m, _ := fields(n, "family", "weight", "slant", "path", "find", "face", "axes")
			rule := Rule{Source: s}
			if n := m["family"]; n != nil {
				rule.Family, err = textNode(n)
				if err != nil {
					return r, err
				}
			}
			if n := m["slant"]; n != nil {
				rule.Slant, err = textNode(n)
				if err != nil {
					return r, err
				}
			}
			if n := m["weight"]; n != nil {
				if err = numberNode(n, &rule.Weight, true); err != nil {
					return r, err
				}
			}
			r.Rules = append(r.Rules, rule)
		}
	}
	return r, r.validate()
}
func decodeSource(n *yaml.Node, rule bool) (Source, error) {
	var s Source
	allowed := []string{"path", "find", "face", "axes"}
	if rule {
		allowed = append(allowed, "family", "weight", "slant")
	}
	m, err := fields(n, allowed...)
	if err != nil {
		return s, err
	}
	if (m["path"] == nil) == (m["find"] == nil) {
		return s, fmt.Errorf("specify exactly one of path or find")
	}
	if n := m["path"]; n != nil {
		s.Path, err = textNode(n)
		if err != nil {
			return s, err
		}
	}
	if n := m["find"]; n != nil {
		s.Find, err = decodeFind(n)
		if err != nil {
			return s, err
		}
	}
	if n := m["face"]; n != nil {
		s.Face = new(int)
		if err = numberNode(n, s.Face, true); err != nil {
			return s, err
		}
	}
	if n := m["axes"]; n != nil {
		if n.Kind != yaml.MappingNode || n.Tag != "!!map" {
			return s, fmt.Errorf("axes must be an object")
		}
		s.Axes = map[string]float64{}
		for i := 0; i < len(n.Content); i += 2 {
			var value float64
			if err = numberNode(n.Content[i+1], &value, false); err != nil {
				return s, err
			}
			s.Axes[n.Content[i].Value] = value
		}
	}
	return s, s.validate()
}
func decodeFind(n *yaml.Node) (*matching.Request, error) {
	m, err := fields(n, "name", "weight", "slant")
	if err != nil {
		return nil, err
	}
	r := &matching.Request{}
	for _, key := range []string{"name", "weight", "slant"} {
		if m[key] == nil {
			continue
		}
		nodes, err := sequence(m[key])
		if err != nil {
			return nil, fmt.Errorf("find.%s: %w", key, err)
		}
		for _, n := range nodes {
			switch key {
			case "name":
				f := matching.FamilyPreference{}
				if n.Kind == yaml.MappingNode {
					m, e := fields(n, "family")
					if e != nil {
						return nil, e
					}
					f.Name, err = textNode(m["family"])
					f.Literal = true
				} else {
					f.Name, err = textNode(n)
				}
				r.Families = append(r.Families, f)
			case "weight":
				w := matching.WeightPreference{}
				if n.Tag == "!!str" {
					w.Label, err = textNode(n)
				} else {
					err = numberNode(n, &w.Value, false)
				}
				r.Weights = append(r.Weights, w)
			case "slant":
				var value string
				value, err = textNode(n)
				r.Slants = append(r.Slants, fontfind.Slant(value))
			}
			if err != nil {
				return nil, err
			}
		}
	}
	if len(r.Families) == 0 {
		return nil, fmt.Errorf("find.name requires at least one family preference")
	}
	return r, r.Validate()
}
func (s Source) validate() error {
	if (strings.TrimSpace(s.Path) == "") == (s.Find == nil) {
		return fmt.Errorf("specify exactly one nonempty path or find request")
	}
	if s.Find != nil {
		if s.Path != "" || s.Face != nil {
			return fmt.Errorf("find cannot specify path or face")
		}
		if len(s.Find.Families) == 0 {
			return fmt.Errorf("find requires family preferences")
		}
		if err := s.Find.Validate(); err != nil {
			return err
		}
	}
	if s.Face != nil && *s.Face < 0 {
		return fmt.Errorf("face must be nonnegative")
	}
	return matching.ValidateAxes(s.Axes)
}
func (r Requirements) validate() error {
	for _, entry := range r.entries() {
		if err := entry.source.validate(); err != nil {
			return fmt.Errorf("%s: %w", entry.id, err)
		}
	}
	for i, rule := range r.Rules {
		if rule.Weight < 0 || rule.Weight > 1000 {
			return fmt.Errorf("rules[%d]: selector weight must be 0..1000", i)
		}
		if rule.Slant != "" && rule.Slant != "normal" && rule.Slant != "italic" && rule.Slant != "oblique" {
			return fmt.Errorf("rules[%d]: invalid selector slant", i)
		}
	}
	return nil
}

type requirement struct {
	id     string
	source Source
}

func (r Requirements) entries() []requirement {
	entries := []requirement{{"default", r.Default}}
	for i, s := range r.Fallbacks {
		entries = append(entries, requirement{fmt.Sprintf("fallbacks[%d]", i), s})
	}
	for i, rule := range r.Rules {
		entries = append(entries, requirement{fmt.Sprintf("rules[%d]", i), rule.Source})
	}
	return entries
}
