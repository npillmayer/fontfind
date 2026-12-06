package googlefont

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/internal/catalogjson"
	"github.com/npillmayer/fontfind/internal/fontcache"
	"github.com/npillmayer/fontfind/matching"
)

// ErrDownloadRequired means the remote selection has no usable managed cache
// entry and network access was not enabled. It is an operational error, not NONE.
var ErrDownloadRequired = errors.New("Google font is not cached; explicitly allow download")

type catalogFamily struct {
	Family   string            `json:"family"`
	Version  string            `json:"version"`
	Variants []string          `json:"variants"`
	Files    map[string]string `json:"files"`
	Category string            `json:"category"`
	Axes     []json.RawMessage `json:"axes"`
}

type catalogEntry struct {
	entry   matching.Entry
	problem error
}

// ValidateCatalog checks a saved Google Developer API response without network
// or font IO. Unsupported variants/containers are retained for scoped rejection.
// Entries counts variants, not families. Only default static TTF API responses
// are supported; responses with variable axes are not silently treated as static.
func ValidateCatalog(data []byte) (int, error) {
	entries, err := parseCatalog(data)
	return len(entries), err
}

// InspectCatalog reports saved Google variants without downloads or scoped
// matching. Unsupported variants remain records with Problems; malformed
// catalogs return an error. Resource retains the original URL, not a cache path.
func InspectCatalog(data []byte) ([]fontfind.CatalogRecord, error) {
	entries, err := parseCatalog(data)
	if err != nil {
		return nil, err
	}
	records := make([]fontfind.CatalogRecord, 0, len(entries))
	for _, row := range entries {
		records = append(records, fontfind.CatalogRecord{Resource: row.entry.Font.Provenance().Origin, Attributes: row.entry.Actual, Problem: row.problem})
	}
	return records, nil
}

// CatalogEntries reads saved JSON and admits candidates in the request's family
// scope for matching.Match. It never downloads fonts. Category supplies generic
// membership; explicit family assignments can override it. Unknown classification
// stays unknown. Unsupported candidates in scope block selection, including an
// unsupported sibling of an otherwise matching static variant.
func CatalogEntries(ctx context.Context, data []byte, request matching.Request, generics map[string][]string) ([]matching.Entry, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := request.Validate(); err != nil {
		return nil, err
	}
	assignments, err := normalizeGenerics(generics)
	if err != nil {
		return nil, err
	}
	rows, err := parseCatalog(data)
	if err != nil {
		return nil, err
	}
	var result []matching.Entry
	for _, row := range rows {
		e := row.entry
		for name, groups := range assignments {
			if fontfind.SameFamily(name, e.Actual.Family) {
				e.Generics = groups
			}
		}
		if len(request.Families) > 0 {
			probe, err := matching.Match(ctx, matching.Request{Families: request.Families}, []matching.Entry{e})
			if err != nil {
				return nil, err
			}
			if probe.Confidence == matching.None {
				continue
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if row.problem != nil {
			return nil, &fontfind.LookupError{Provider: fontfind.ProviderGoogleFonts, Op: "candidate", Path: e.Font.Path(), Err: row.problem}
		}
		result = append(result, e)
	}
	return result, ctx.Err()
}

func normalizeGenerics(config map[string][]string) (map[string][]string, error) {
	assignments := make(map[string][]string, len(config))
	for name, groups := range config {
		if strings.TrimSpace(name) == "" || groups == nil {
			return nil, fmt.Errorf("%w: invalid generic assignment", fontfind.ErrInvalidRequest)
		}
		normalized := make([]string, 0, len(groups))
		for _, group := range groups {
			group = strings.ToLower(strings.Join(strings.Fields(group), " "))
			if group == "sans serif" {
				group = "sans-serif"
			}
			if group != "serif" && group != "sans-serif" && group != "monospace" {
				return nil, fmt.Errorf("%w: invalid generic assignment", fontfind.ErrInvalidRequest)
			}
			normalized = append(normalized, group)
		}
		slices.Sort(normalized)
		normalized = slices.Compact(normalized)
		for other, prior := range assignments {
			if fontfind.SameFamily(name, other) && !slices.Equal(normalized, prior) {
				return nil, fmt.Errorf("%w: conflicting generic assignments", fontfind.ErrInvalidRequest)
			}
		}
		assignments[name] = normalized
	}
	return assignments, nil
}

func parseCatalog(data []byte) ([]catalogEntry, error) {
	var catalog struct {
		Items []catalogFamily `json:"items"`
	}
	invalid := func(message string) ([]catalogEntry, error) {
		return nil, fmt.Errorf("%w: Google catalog: %s", fontfind.ErrInvalidCatalog, message)
	}
	if err := catalogjson.Unmarshal(data, &catalog); err != nil {
		return nil, fmt.Errorf("%w: Google catalog: %w", fontfind.ErrInvalidCatalog, err)
	}
	if catalog.Items == nil {
		return invalid("items array required")
	}
	var entries []catalogEntry
	seen := make(map[string]catalogFamily)
	for _, family := range catalog.Items {
		if strings.TrimSpace(family.Family) == "" || len(family.Variants) == 0 || len(family.Files) != len(family.Variants) {
			return invalid("family, variants and corresponding files required")
		}
		// Duplicate families are acceptable only if their full metadata agrees.
		duplicate := false
		for name, prior := range seen {
			if fontfind.SameFamily(name, family.Family) {
				a, _ := json.Marshal(prior)
				b, _ := json.Marshal(family)
				if string(a) != string(b) {
					return invalid("conflicting family records")
				}
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		seen[family.Family] = family
		variants := make(map[string]bool)
		for _, variant := range family.Variants {
			if variants[variant] || family.Files[variant] == "" {
				return invalid("duplicate variant or missing file")
			}
			variants[variant] = true
			origin := family.Files[variant]
			u, err := fontURL(origin)
			if err != nil {
				return invalid(err.Error())
			}
			weight, slant, err := variantAttributes(variant)
			problem := err
			if len(family.Axes) > 0 || (path.Ext(u.Path) != ".ttf" && path.Ext(u.Path) != ".otf") {
				problem = fmt.Errorf("%w: Google collection, variable or web-font container requires preparation", fontfind.ErrUnsupported)
			}
			var groups []string
			switch family.Category {
			case "serif", "sans-serif", "monospace":
				groups = []string{family.Category}
			}
			// Path is a filesystem-relative identity, not an OS path or a URL.
			name := fontcache.Digest([]byte(u.String()+"\x00"+family.Version)) + ".sfnt"
			font := fontfind.ScalableFont{Name: family.Family + " " + variant}
			font.SetFSWithProvenance(remoteFS{}, name, fontfind.Provenance{Provider: fontfind.ProviderGoogleFonts, Source: fontfind.SourceRemote, Origin: origin})
			entries = append(entries, catalogEntry{entry: matching.Entry{Font: font, Actual: fontfind.Attributes{Family: family.Family, Weight: weight, Slant: slant}, Generics: groups}, problem: problem})
		}
	}
	return entries, nil
}

func variantAttributes(variant string) (float64, fontfind.Slant, error) {
	slant := fontfind.SlantUpright
	if variant == "regular" {
		return 400, slant, nil
	}
	if variant == "italic" {
		return 400, fontfind.SlantItalic, nil
	}
	value := variant
	if strings.HasSuffix(value, "italic") {
		value = strings.TrimSuffix(value, "italic")
		slant = fontfind.SlantItalic
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 1 || n > 1000 || strconv.Itoa(n) != value {
		return 0, fontfind.SlantUnknown, fmt.Errorf("%w: unknown Google variant %q", fontfind.ErrUnsupported, variant)
	}
	return float64(n), slant, nil
}

// Legacy API responses contain http URLs. Upgrade only Google's exact font host;
// catalog metadata cannot make this integration fetch arbitrary URLs.
func fontURL(origin string) (*url.URL, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Host != "fonts.gstatic.com" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !strings.HasPrefix(u.Path, "/s/") {
		return nil, fmt.Errorf("invalid Google font URL")
	}
	u.Scheme = "https"
	return u, nil
}

type remoteFS struct{}

func (remoteFS) Open(name string) (fs.File, error) {
	return nil, &fs.PathError{Op: "open", Path: name, Err: ErrDownloadRequired}
}
