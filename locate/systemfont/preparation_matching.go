package systemfont

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

// PreparationOptions adds explicit axis constraints to catalog preferences.
// Missing axes use descriptor-derived wght/ital/upright slnt or font defaults.
// No backend is executed during matching, even for a variable selection.
type PreparationOptions struct{ Axes map[string]float64 }

// MatchCatalogsForPreparation is the opt-in catalog workflow for static fonts,
// collection faces and ordinary TrueType variable designs. The existing
// MatchCatalogs and strict resolvers retain their static-only admission rules.
//
// Families are required. Only catalog-associated named matches or known generic
// members may trigger targeted reads, once per resource per call. Fontconfig and
// Windows standalone static claims remain catalog-only. Google remains static;
// this call never downloads, executes helpers, refreshes catalogs or scans folders.
//
// Result.Preparation, when nonnil, binds the chosen face/coordinates to inspected
// bytes. Execute it with plan.Prepare and an explicit backend/cache policy. Nil
// means ordinary Obtain (or googlefont.Obtain for a remote selection). Confidence
// describes the planned match, independently of later preparation success.
func MatchCatalogsForPreparation(ctx context.Context, request matching.Request, options MatchOptions, preparation PreparationOptions, host IO) (matching.Result, error) {
	return matchCatalogs(ctx, request, options, &preparation, host)
}

type inspectionKey struct {
	provider fontfind.Provider
	path     string
}

func preparationGroups(entries []candidate) [][]candidate {
	var result [][]candidate
	for _, byPath := range groupCandidates(entries) {
		byFace := map[int][]candidate{}
		var withoutIndex [][]candidate
		for _, c := range byPath {
			index := -1 // macOS has no trustworthy face index
			if c.preparationIndex != nil {
				index = *c.preparationIndex
			} else {
				// Distinct families in one macOS container are not aliases, and
				// may have different generic memberships. Scope each separately.
				found := false
				for i := range withoutIndex {
					first := withoutIndex[i][0]
					if first.path == c.path && first.preparationIndex == nil && fontfind.SameFamily(first.attributes.Family, c.attributes.Family) {
						withoutIndex[i] = append(withoutIndex[i], c)
						found = true
						break
					}
				}
				if !found {
					withoutIndex = append(withoutIndex, []candidate{c})
				}
				continue
			}
			byFace[index] = append(byFace[index], c)
		}
		var indexes []int
		for index := range byFace {
			indexes = append(indexes, index)
		}
		slices.Sort(indexes)
		for _, index := range indexes {
			result = append(result, byFace[index])
		}
		result = append(result, withoutIndex...)
	}
	return result
}

func preparationEntries(ctx context.Context, request matching.Request, options PreparationOptions, host IO, provider fontfind.Provider, group []candidate, order int, assignments []genericAssignment, inspections map[inspectionKey]fontfind.FontInspection, familyConfidence matching.Confidence) ([]matching.Entry, error) {
	first := group[0]
	fail := func(err error) ([]matching.Entry, error) {
		return nil, failure(provider, "preparation candidate", first.path, err)
	}
	names := []string{}
	inspect := provider == fontfind.ProviderMacOS
	for _, c := range group {
		if c.preparationProblem != nil {
			return fail(c.preparationProblem)
		}
		inspect = inspect || c.needsInspection
		if !slices.ContainsFunc(names, func(n string) bool { return fontfind.SameFamily(n, c.attributes.Family) }) {
			names = append(names, c.attributes.Family)
		}
	}
	f := resource(host, first, provider)
	if !inspect {
		if err := groupProblem(provider, group); err != nil {
			return fail(err)
		}
		if len(options.Axes) > 0 {
			return nil, nil
		} // explicit axes require an actual design axis
		generics, err := memberships(assignments, names)
		return []matching.Entry{{Font: f, Actual: first.attributes, Aliases: names[1:], Generics: generics, SourceOrder: order}}, err
	}
	if familyConfidence == matching.Low {
		return fail(fmt.Errorf("%w: known family membership required before preparation inspection", fontfind.ErrUnverified))
	}
	key := inspectionKey{provider, first.path}
	info, exists := inspections[key]
	if !exists {
		var err error
		info, err = fontfind.InspectFont(ctx, f)
		if err != nil {
			return fail(err)
		}
		inspections[key] = info
	}
	if first.preparationIndex != nil && (*first.preparationIndex < 0 || *first.preparationIndex >= len(info.Faces)) {
		return fail(fmt.Errorf("%w: catalog face index outside file", fontfind.ErrInvalidCatalog))
	}
	for _, c := range group {
		if c.preparationCount != nil && *c.preparationCount != len(info.Faces) {
			return fail(fmt.Errorf("%w: catalog face count conflicts with file", fontfind.ErrUnverified))
		}
	}
	var entries []matching.Entry
	var macFaces map[int][]string
	if provider == fontfind.ProviderMacOS {
		var err error
		macFaces, err = macOSPreparationFaces(ctx, group, info)
		if err != nil {
			return fail(err)
		}
	}
	for _, face := range info.Faces {
		if first.preparationIndex != nil && face.Index != *first.preparationIndex {
			continue
		}
		if first.preparationIndex != nil && face.PreparationError != nil {
			return fail(face.PreparationError)
		}
		faceNames := names
		if provider == fontfind.ProviderMacOS {
			faceNames = macFaces[face.Index]
			if len(faceNames) == 0 {
				continue
			}
		} else if !slices.ContainsFunc(names, func(n string) bool { return sameInspectedFace(ctx, n, face) }) {
			return fail(fmt.Errorf("%w: catalog family does not identify inspected face %d (%q)", fontfind.ErrUnverified, face.Index, face.Actual.Family))
		}
		generics, err := memberships(assignments, faceNames)
		if err != nil {
			return nil, err
		}
		probe := matching.Entry{Font: f, Actual: fontfind.Attributes{Family: faceNames[0]}, Aliases: faceNames[1:], Generics: generics}
		scope, err := matching.Match(ctx, matching.Request{Families: request.Families}, []matching.Entry{probe})
		if err != nil {
			return nil, err
		}
		if scope.Confidence == matching.None {
			continue
		}
		if face.PreparationError != nil {
			return fail(face.PreparationError)
		}
		// Named fc-list rows identify the underlying variable design. They never
		// supply implicit instance coordinates; fvar + this request do that.
		for _, c := range group {
			if c.variableDesign && len(face.Axes) == 0 {
				return fail(fmt.Errorf("%w: catalog variable design has no axes", fontfind.ErrUnverified))
			}
			if len(face.Axes) == 0 && (c.attributes.Weight != 0 && face.Actual.Weight != 0 && c.attributes.Weight != face.Actual.Weight || c.attributes.Slant != "" && face.Actual.Slant != "" && c.attributes.Slant != face.Actual.Slant) {
				return fail(fmt.Errorf("%w: catalog metadata conflicts with inspected face", fontfind.ErrUnverified))
			}
		}
		actual, coordinates, ok, err := matching.InstanceCoordinates(request, face, options.Axes)
		if err != nil {
			return fail(err)
		}
		if !ok {
			continue
		}
		actual.Family = faceNames[0]
		entry := matching.Entry{Font: f, Actual: actual, Aliases: faceNames[1:], Generics: generics, SourceOrder: order}
		if info.Collection || len(face.Axes) > 0 {
			entry.Preparation = &fontfind.PreparationPlan{FaceIndex: face.Index, Axes: coordinates, SourceDigest: info.SourceDigest}
		}
		entries = append(entries, entry)
	}
	return entries, ctx.Err()
}

// Resolve every enabled catalog record before ranking any faces from this
// family. Family equality alone cannot identify enabled members of a collection.
// Unlisted/disabled faces never enter the returned map, even with the same family.
func macOSPreparationFaces(ctx context.Context, group []candidate, info fontfind.FontInspection) (map[int][]string, error) {
	selected := map[int][]string{}
	for _, c := range group {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		index := -1
		if c.macTypefaceName == "" {
			// A single-face resource cannot hide an inactive sibling. Preserve
			// family association for older standalone catalogs without _name.
			if info.Collection || len(info.Faces) != 1 {
				return nil, fmt.Errorf("%w: collection typeface in family %q lacks _name", fontfind.ErrUnverified, c.attributes.Family)
			}
			index = 0
		} else {
			for i, face := range info.Faces {
				if face.PostScriptName != c.macTypefaceName {
					continue
				}
				if index >= 0 {
					return nil, fmt.Errorf("%w: multiple faces have PostScript name %q", fontfind.ErrAmbiguous, c.macTypefaceName)
				}
				index = i
			}
		}
		if index < 0 {
			return nil, fmt.Errorf("%w: enabled typeface %q is absent or has unreadable identity", fontfind.ErrUnverified, c.macTypefaceName)
		}
		face := info.Faces[index]
		if face.PreparationError != nil {
			return nil, face.PreparationError
		}
		if !sameInspectedFace(ctx, c.attributes.Family, face) {
			return nil, fmt.Errorf("%w: catalog family %q does not identify typeface %q", fontfind.ErrUnverified, c.attributes.Family, c.macTypefaceName)
		}
		if !slices.Contains(selected[face.Index], c.attributes.Family) {
			selected[face.Index] = append(selected[face.Index], c.attributes.Family)
		}
	}
	return selected, nil
}

func sameInspectedFace(ctx context.Context, name string, face fontfind.FaceInfo) bool {
	if sameInspectedFamily(ctx, name, face.Actual.Family) {
		return true
	}
	return slices.ContainsFunc(face.Families, func(n string) bool { return sameInspectedFamily(ctx, name, n) })
}

func sameInspectedFamily(ctx context.Context, catalogName, inspectedName string) bool {
	if strings.TrimSpace(inspectedName) == "" {
		return false
	}
	probe := matching.Entry{Actual: fontfind.Attributes{Family: inspectedName}}
	probe.Font.SetFS(nil, "family-probe")
	result, err := matching.Match(ctx, matching.Request{Families: []matching.FamilyPreference{{Name: catalogName, Literal: true}}}, []matching.Entry{probe})
	return err == nil && result.Confidence == matching.High
}
