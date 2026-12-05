package systemfont

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"regexp"
	"sort"
	"strings"

	"github.com/npillmayer/fontfind"
	"golang.org/x/image/font"
)

func failed(r fontfind.Request, err error) (fontfind.ScalableFont, error) {
	f := fontfind.NullFont
	quality := fontfind.MatchUnverified
	if errors.Is(err, fontfind.ErrAmbiguous) {
		quality = fontfind.MatchAmbiguous
	}
	f.SetMatch(fontfind.MatchInfo{Requested: r, Quality: quality})
	return f, err
}

func resource(host IO, c candidate, provider fontfind.Provider) fontfind.ScalableFont {
	var fsys fs.FS
	var name string
	if provider == fontfind.ProviderWindows {
		// Windows catalog paths keep their meaning on non-Windows fixture hosts.
		dir, base, _ := splitWindowsPath(c.path)
		fsys, name = host.DirFS(dir), base
	} else {
		fsys, name, _ = wrapDirFS(host, c.path)
	}
	f := fontfind.ScalableFont{Name: name, Style: fontfind.UnknownStyle, Weight: fontfind.UnknownWeight}
	f.SetFSWithProvenance(fsys, name, fontfind.Provenance{Provider: provider, Origin: c.path, Scope: c.scope})
	return f
}

func legacySlant(style font.Style) fontfind.Slant {
	switch style {
	case font.StyleNormal:
		return fontfind.SlantUpright
	case font.StyleItalic:
		return fontfind.SlantItalic
	case font.StyleOblique:
		return fontfind.SlantOblique
	}
	return fontfind.SlantUnknown
}

func setSelection(f *fontfind.ScalableFont, r fontfind.Request, a fontfind.Attributes, q fontfind.MatchQuality, evidence fontfind.MetadataEvidence) {
	f.SetMatch(fontfind.MatchInfo{Requested: r, Actual: a, Quality: q, Evidence: evidence})
	if a.Family != "" {
		f.Name = a.Family
	}
	f.Style, f.Weight = fontfind.UnknownStyle, fontfind.UnknownWeight
	switch a.Slant {
	case fontfind.SlantUpright:
		f.Style = font.StyleNormal
	case fontfind.SlantItalic:
		f.Style = font.StyleItalic
	case fontfind.SlantOblique:
		f.Style = font.StyleOblique
	}
	if a.Weight >= 100 && a.Weight <= 900 && math.Mod(a.Weight, 100) == 0 {
		f.Weight = font.Weight(int(a.Weight)/100 - 4)
	}
}

func (s *systemService) selectCatalog(ctx context.Context, host IO, r fontfind.Request, strict bool) (fontfind.ScalableFont, error) {
	provider := s.catalog.provider
	evidence := fontfind.EvidenceFontconfig
	if provider == fontfind.ProviderMacOS {
		evidence = fontfind.EvidenceMacOS
	} else if provider == fontfind.ProviderWindows {
		evidence = fontfind.EvidenceWindows
	}
	matches := func(family string) bool { return fontfind.SameFamily(family, r.Family) }
	if !strict && provider == fontfind.ProviderFontconfig {
		re, err := regexp.Compile("(?i)" + r.Family)
		if err != nil {
			return failed(r, failure(provider, "family pattern", r.Family, errors.Join(fontfind.ErrInvalidRequest, err)))
		}
		matches = re.MatchString
	}
	var candidates []candidate
	for _, c := range s.catalog.entries {
		if matches(c.attributes.Family) {
			candidates = append(candidates, c)
		}
	}
	// Stable diagnostics and duplicate handling, independent of export order.
	sort.Slice(candidates, func(i, j int) bool {
		a, b := candidates[i], candidates[j]
		if a.path != b.path {
			return a.path < b.path
		}
		if a.attributes.Family != b.attributes.Family {
			return a.attributes.Family < b.attributes.Family
		}
		if a.attributes.Weight != b.attributes.Weight {
			return a.attributes.Weight < b.attributes.Weight
		}
		if a.attributes.Slant != b.attributes.Slant {
			return a.attributes.Slant < b.attributes.Slant
		}
		if a.legacyStyle != b.legacyStyle {
			return a.legacyStyle < b.legacyStyle
		}
		return fmt.Sprint(a.problem) < fmt.Sprint(b.problem)
	})
	type choice struct {
		font  fontfind.ScalableFont
		path  string
		score float64
	}
	var choices []choice
	var failures []error
	var unsupported []error
	rejectCandidate := func(path string, problem error) {
		err := failure(provider, "candidate", path, problem)
		if !strict && errors.Is(problem, fontfind.ErrUnsupported) {
			// Best effort may use another eligible candidate. Retain the
			// unsupported cause in case selection still fails.
			unsupported = append(unsupported, err)
		} else {
			failures = append(failures, err)
		}
	}
	seen := make(map[string]candidate)
	for _, c := range candidates {
		if err := ctx.Err(); err != nil {
			return failed(r, failure(provider, "lookup", r.Family, errors.Join(append(failures, err)...)))
		}
		if previous, exists := seen[c.path]; exists {
			if previous.attributes.Weight != c.attributes.Weight || previous.attributes.Slant != c.attributes.Slant ||
				!fontfind.SameFamily(previous.attributes.Family, c.attributes.Family) || previous.legacyStyle != c.legacyStyle ||
				fmt.Sprint(previous.problem) != fmt.Sprint(c.problem) {
				failures = append(failures, failure(provider, "conflicting catalog records", c.path, fontfind.ErrAmbiguous))
			}
			continue
		}
		seen[c.path] = c
		problem := c.problem
		if problem != nil && !errors.Is(problem, fontfind.ErrUnverified) {
			rejectCandidate(c.path, problem)
			continue
		}
		a := c.attributes
		var f fontfind.ScalableFont
		if provider == fontfind.ProviderMacOS {
			f, a, problem = s.inspectMacOS(host, c)
			if err := ctx.Err(); err != nil {
				return failed(r, failure(provider, "lookup", c.path, errors.Join(problem, err)))
			}
		}
		if problem != nil && (strict || !errors.Is(problem, fontfind.ErrUnverified)) {
			rejectCandidate(c.path, problem)
			continue
		}
		exact := fontfind.SameFamily(a.Family, r.Family) && a.Weight == r.Weight && a.Slant == r.Slant && problem == nil
		if strict && !exact {
			continue
		}
		if provider != fontfind.ProviderMacOS {
			f = resource(host, c, provider)
			if err := ctx.Err(); err != nil {
				return failed(r, failure(provider, "lookup", c.path, errors.Join(append(failures, err)...)))
			}
		}
		quality := fontfind.MatchApproximation
		if problem != nil {
			quality = fontfind.MatchUnverified
		} else if exact {
			quality = fontfind.MatchExact
		}
		setSelection(&f, r, a, quality, evidence)
		// Legacy names may rank a candidate but never populate actual attributes.
		rank := a
		if c.legacyStyle != "" {
			style, weight := fontfind.GuessStyleAndWeight("font-" + strings.ToLower(c.legacyStyle))
			rank.Weight, rank.Slant = float64((int(weight)+4)*100), legacySlant(style)
		}
		score := math.Abs(rank.Weight - r.Weight)
		if rank.Slant != r.Slant {
			score += 1000
		}
		if !fontfind.SameFamily(a.Family, r.Family) {
			score += 10000
		}
		choices = append(choices, choice{font: f, path: c.path, score: score})
	}
	if len(choices) > 0 {
		sort.Slice(choices, func(i, j int) bool { return choices[i].score < choices[j].score })
		var tied []string
		for _, c := range choices {
			if c.score == choices[0].score {
				tied = append(tied, c.path)
			}
		}
		if len(tied) > 1 {
			sort.Strings(tied)
			failures = append(failures, failure(provider, "duplicate candidates", strings.Join(tied, ", "), fontfind.ErrAmbiguous))
		}
		if len(failures) == 0 {
			return choices[0].font, nil
		}
	}
	failures = append(failures, unsupported...)
	if len(failures) == 0 {
		failures = append(failures, fontfind.ErrNotFound)
	}
	return failed(r, failure(provider, "select", r.Family, errors.Join(failures...)))
}
