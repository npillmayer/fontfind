package systemfont

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/googlefont"
	"github.com/npillmayer/fontfind/matching"
)

// CatalogSource explicitly selects a saved catalog. Path is interpreted by IO;
// font resource paths retain the meaning recorded by that catalog. Provider must
// be ProviderFontconfig, ProviderMacOS, ProviderWindows or ProviderGoogleFonts,
// regardless of host OS. Google catalogs are explicit only, never a default fallback.
type CatalogSource struct {
	Provider fontfind.Provider
	Path     string
}

// MatchOptions selects either ordered Catalogs or an AppKey for the existing
// fontconfig/macOS/Windows precedence (only absence tries the next provider).
// Generics assigns complete memberships to literal catalog family names/aliases.
// Missing keys mean unknown, empty slices mean none; nil values are invalid.
// Callers must not mutate options or request during the call.
type MatchOptions struct {
	Catalogs []CatalogSource
	AppKey   string
	Generics map[string][]string
}

// MatchCatalogs loads saved catalogs and calls matching.Match. It never scans
// directories, launches exporters or downloads fonts. Each call reloads catalogs;
// macOS metadata is cached by resource path only for that call.
//
// Fontconfig and Windows trust explicit static-support metadata. macOS reads
// only named-family matches or known generic members, through retained IO.
// A macOS request must specify families; unknown generic classifications cannot
// trigger inspection of every file. An unresolved classification/support problem
// is an error unless a fully known match outranks that uncertain possibility.
// Problems for named matches/known generic members block selection, including
// unsupported candidates alongside supported alternatives. Partial attributes
// may yield LOW only after static support is established. Strict APIs are separate.
// Cancellation is checked between synchronous reads. Nil host uses OS IO.
func MatchCatalogs(ctx context.Context, request matching.Request, options MatchOptions, host IO) (matching.Result, error) {
	return matchCatalogs(ctx, request, options, nil, host)
}

func matchCatalogs(ctx context.Context, request matching.Request, options MatchOptions, preparation *PreparationOptions, host IO) (matching.Result, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	none := matching.Result{Confidence: matching.None}
	if err := ctx.Err(); err != nil {
		return none, err
	}
	if err := request.Validate(); err != nil {
		return none, err
	}
	if preparation != nil {
		if len(request.Families) == 0 {
			return none, fmt.Errorf("%w: preparation matching requires family preferences", fontfind.ErrInvalidRequest)
		}
		if err := matching.ValidateAxes(preparation.Axes); err != nil {
			return none, err
		}
	}
	if (len(options.Catalogs) == 0) == (options.AppKey == "") {
		return none, fmt.Errorf("%w: supply catalogs or an app key", fontfind.ErrInvalidRequest)
	}
	assignments, err := genericAssignments(options.Generics)
	if err != nil {
		return none, err
	}
	for _, source := range options.Catalogs {
		if (parser(source.Provider) == nil && source.Provider != fontfind.ProviderGoogleFonts) || strings.TrimSpace(source.Path) == "" {
			return none, fmt.Errorf("%w: catalog needs a supported provider and path", fontfind.ErrInvalidRequest)
		}
	}
	if host == nil {
		host = &systemIO{}
	}
	var catalogs []catalog
	var entries []matching.Entry
	if options.AppKey != "" {
		s := &systemService{}
		s.load(options.AppKey, host)
		if err := ctx.Err(); err != nil {
			return none, err
		}
		if s.loadErr != nil {
			return none, s.loadErr
		}
		catalogs = append(catalogs, s.catalog)
	} else {
		for order, source := range options.Catalogs {
			if err := ctx.Err(); err != nil {
				return none, err
			}
			dir, name := filepath.Split(source.Path)
			if dir == "" {
				dir = "."
			}
			data, err := readFile(host.DirFS(dir), name, host)
			if err := errors.Join(err, ctx.Err()); err != nil {
				return none, failure(source.Provider, "catalog", source.Path, err)
			}
			if source.Provider == fontfind.ProviderGoogleFonts {
				googleEntries, err := googlefont.CatalogEntries(ctx, data, request, options.Generics)
				if err != nil {
					return none, failure(source.Provider, "catalog", source.Path, err)
				}
				for i := range googleEntries {
					googleEntries[i].SourceOrder = order
				}
				if preparation == nil || len(preparation.Axes) == 0 {
					entries = append(entries, googleEntries...)
				}
				catalogs = append(catalogs, catalog{provider: source.Provider}) // preserve configured source indexes
				continue
			}
			candidates, err := parser(source.Provider)(data)
			if err != nil {
				return none, failure(source.Provider, "catalog", source.Path, err)
			}
			catalogs = append(catalogs, catalog{provider: source.Provider, entries: candidates})
		}
	}
	metadata := &systemService{}
	inspections := map[inspectionKey]fontfind.FontInspection{}
	var uncertainProblems []error
	for order, cat := range catalogs {
		if cat.provider == fontfind.ProviderMacOS && len(request.Families) == 0 && len(cat.entries) > 0 {
			return none, fmt.Errorf("%w: macOS metadata reads require family preferences", fontfind.ErrInvalidRequest)
		}
		groups := groupCandidates(cat.entries)
		if preparation != nil {
			groups = preparationGroups(cat.entries)
		}
		for _, group := range groups {
			if err := ctx.Err(); err != nil {
				return none, err
			}
			first := group[0]
			names := []string{}
			for _, c := range group {
				if !slices.ContainsFunc(names, func(n string) bool { return fontfind.SameFamily(n, c.attributes.Family) }) {
					names = append(names, c.attributes.Family)
				}
			}
			generics, err := memberships(assignments, names)
			if err != nil {
				return none, err
			}
			// Use the matcher itself for family scope, including Unicode, aliases,
			// substrings and generic keywords. This probe cannot open a resource.
			probe := matching.Entry{Actual: fontfind.Attributes{Family: names[0]}, Aliases: names[1:], Generics: generics}
			probe.Font.SetFS(nil, first.path)
			familyConfidence := matching.High
			if len(request.Families) > 0 {
				result, err := matching.Match(ctx, matching.Request{Families: request.Families}, []matching.Entry{probe})
				if err != nil {
					return none, err
				}
				if result.Confidence == matching.None {
					continue
				}
				familyConfidence = result.Confidence
			}
			if preparation != nil {
				preparedEntries, err := preparationEntries(ctx, request, *preparation, host, cat.provider, group, order, assignments, inspections, familyConfidence)
				if err != nil {
					if familyConfidence == matching.Low {
						uncertainProblems = append(uncertainProblems, err)
						continue
					}
					return none, err
				}
				entries = append(entries, preparedEntries...)
				continue
			}
			problem := groupProblem(cat.provider, group)
			if cat.provider == fontfind.ProviderMacOS && familyConfidence == matching.Low {
				problem = errors.Join(problem, fmt.Errorf("%w: generic classification needed before macOS inspection", fontfind.ErrUnverified))
			}
			if problem != nil {
				err := failure(cat.provider, "candidate", first.path, problem)
				if familyConfidence == matching.Low {
					uncertainProblems = append(uncertainProblems, err)
					continue
				}
				return none, err
			}
			actual := first.attributes
			var f fontfind.ScalableFont
			if cat.provider == fontfind.ProviderMacOS {
				f, actual, err = metadata.inspectMacOS(host, first)
				if canceled := ctx.Err(); canceled != nil {
					return none, errors.Join(err, canceled)
				}
				if err != nil && !errors.Is(err, fontfind.ErrUnverified) {
					return none, err
				}
			} else {
				f = resource(host, first, cat.provider)
			}
			if err := ctx.Err(); err != nil {
				return none, err
			}
			entries = append(entries, matching.Entry{Font: f, Actual: actual, Aliases: names[1:], Generics: generics, SourceOrder: order})
		}
	}
	result, err := matching.Match(ctx, request, entries)
	if err != nil {
		return none, err
	}
	if len(uncertainProblems) > 0 && (result.Confidence == matching.None || result.Confidence == matching.Low) {
		return none, errors.Join(uncertainProblems...)
	}
	return result, nil
}

func parser(provider fontfind.Provider) func([]byte) ([]candidate, error) {
	switch provider {
	case fontfind.ProviderFontconfig:
		return parseFontconfig
	case fontfind.ProviderMacOS:
		return parseMacOS
	case fontfind.ProviderWindows:
		return parseWindowsCatalog
	}
	return nil
}

func groupCandidates(entries []candidate) [][]candidate {
	byPath := make(map[string][]candidate)
	for _, c := range entries {
		byPath[c.path] = append(byPath[c.path], c)
	}
	paths := make([]string, 0, len(byPath))
	for path := range byPath {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	groups := make([][]candidate, 0, len(paths))
	for _, path := range paths {
		group := byPath[path]
		slices.SortFunc(group, func(a, b candidate) int { return strings.Compare(a.attributes.Family, b.attributes.Family) })
		groups = append(groups, group)
	}
	return groups
}

func groupProblem(provider fontfind.Provider, group []candidate) error {
	first := group[0]
	var problems []error
	for _, c := range group {
		if c.problem != nil && !errors.Is(c.problem, fontfind.ErrUnverified) {
			problems = append(problems, c.problem)
		}
		if provider != fontfind.ProviderMacOS && !c.supportKnown {
			problems = append(problems, fmt.Errorf("%w: static support not established by catalog", fontfind.ErrUnverified))
		}
		if c.attributes.Weight != first.attributes.Weight || c.attributes.Slant != first.attributes.Slant ||
			(provider != fontfind.ProviderWindows && !fontfind.SameFamily(c.attributes.Family, first.attributes.Family)) {
			problems = append(problems, fmt.Errorf("%w: conflicting records for one resource", fontfind.ErrAmbiguous))
		}
	}
	return errors.Join(problems...)
}

type genericAssignment struct {
	family string
	groups []string
}

func genericAssignments(config map[string][]string) ([]genericAssignment, error) {
	keys := make([]string, 0, len(config))
	for name := range config {
		keys = append(keys, name)
	}
	slices.Sort(keys)
	var assignments []genericAssignment
	for _, name := range keys {
		if strings.TrimSpace(name) == "" || config[name] == nil {
			return nil, fmt.Errorf("%w: generic assignment needs a family and membership array", fontfind.ErrInvalidRequest)
		}
		groups := make([]string, 0, len(config[name]))
		for _, group := range config[name] {
			group = strings.ToLower(strings.Join(strings.Fields(group), " "))
			if group == "sans serif" {
				group = "sans-serif"
			}
			if group != "serif" && group != "sans-serif" && group != "monospace" {
				return nil, fmt.Errorf("%w: unknown generic bucket %q", fontfind.ErrInvalidRequest, group)
			}
			groups = append(groups, group)
		}
		slices.Sort(groups)
		groups = slices.Compact(groups)
		assignments = append(assignments, genericAssignment{name, groups})
	}
	// Check equivalent configuration keys even if their family is not requested.
	for _, a := range assignments {
		if _, err := memberships(assignments, []string{a.family}); err != nil {
			return nil, err
		}
	}
	return assignments, nil
}

func memberships(assignments []genericAssignment, names []string) ([]string, error) {
	var groups []string
	for _, a := range assignments {
		if slices.ContainsFunc(names, func(name string) bool { return fontfind.SameFamily(name, a.family) }) {
			if groups != nil && !slices.Equal(groups, a.groups) {
				return nil, fmt.Errorf("%w: conflicting generic assignments for %q", fontfind.ErrInvalidRequest, names[0])
			}
			groups = a.groups
		}
	}
	return groups, nil
}
