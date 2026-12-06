package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
)

type report struct {
	Confidence  matching.Confidence       `json:"confidence"`
	Explanation string                    `json:"explanation"`
	Actual      *actualReport             `json:"actual,omitempty"`
	Resource    *resourceReport           `json:"resource,omitempty"`
	Obtained    *obtainedReport           `json:"obtained,omitempty"`
	Preparation *fontfind.PreparationPlan `json:"preparation,omitempty"`
}

type obtainedReport struct {
	ByteCount    int             `json:"byte_count"`
	ExportedPath string          `json:"exported_path,omitempty"`
	CachedPath   string          `json:"cached_path,omitempty"`
	CacheHit     *bool           `json:"cache_hit,omitempty"`
	Resource     *resourceReport `json:"resource,omitempty"`
	Actual       *actualReport   `json:"actual,omitempty"`
	Backend      string          `json:"backend,omitempty"`
}

type actualReport struct {
	Family *string         `json:"family"`
	Weight *float64        `json:"weight"`
	Slant  *fontfind.Slant `json:"slant"`
}

type resourceReport struct {
	Path      string                     `json:"path"`
	LocalPath string                     `json:"local_path,omitempty"`
	Provider  fontfind.Provider          `json:"provider"`
	Source    fontfind.Source            `json:"source"`
	Origin    string                     `json:"origin"`
	Scope     fontfind.RegistrationScope `json:"scope,omitempty"`
}

func printResult(out io.Writer, result matching.Result, asJSON bool) error {
	return printOperationResult(out, result, asJSON, nil)
}

func printOperationResult(out io.Writer, result matching.Result, asJSON bool, obtained *obtainedReport) error {
	r := report{Confidence: result.Confidence, Explanation: result.Explanation, Obtained: obtained, Preparation: result.Preparation}
	if result.Confidence != matching.None {
		a := result.Actual
		r.Actual = &actualReport{}
		if a.Family != "" {
			r.Actual.Family = &a.Family
		}
		if a.Weight != 0 {
			r.Actual.Weight = &a.Weight
		}
		if a.Slant != fontfind.SlantUnknown {
			r.Actual.Slant = &a.Slant
		}
		p := result.Font.Provenance()
		local, _ := result.Font.LocalPath()
		r.Resource = &resourceReport{Path: result.Font.Path(), LocalPath: local, Provider: p.Provider, Source: p.Source, Origin: p.Origin, Scope: p.Scope}
	}
	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(r)
	}
	var text strings.Builder
	if r.Actual == nil {
		fmt.Fprintf(&text, "%s: %s\n", r.Confidence, r.Explanation)
	} else {
		family, weight, slant := "unknown", "unknown", "unknown"
		if r.Actual.Family != nil {
			family = *r.Actual.Family
		}
		if r.Actual.Weight != nil {
			weight = fmt.Sprint(*r.Actual.Weight)
		}
		if r.Actual.Slant != nil {
			slant = string(*r.Actual.Slant)
		}
		fmt.Fprintf(&text, "%s: %s, weight %s, %s\n%s\nPath: %s\n", r.Confidence, family, weight, slant, r.Explanation, r.Resource.Path)
		if r.Resource.LocalPath != "" {
			fmt.Fprintf(&text, "Local path: %s\n", r.Resource.LocalPath)
		}
		fmt.Fprintf(&text, "Source: %s / %s\nOrigin: %s\n", r.Resource.Provider, r.Resource.Source, r.Resource.Origin)
	}
	if obtained != nil {
		fmt.Fprintf(&text, "Obtained: %d bytes\n", obtained.ByteCount)
		if obtained.CachedPath != "" {
			fmt.Fprintf(&text, "Cached: %s (reused: %t)\n", obtained.CachedPath, *obtained.CacheHit)
		}
		if obtained.ExportedPath != "" {
			fmt.Fprintf(&text, "Exported: %s\n", obtained.ExportedPath)
		}
	}
	if r.Preparation != nil {
		fmt.Fprintf(&text, "Preparation: face %d\n", r.Preparation.FaceIndex)
		for _, a := range r.Preparation.Axes {
			fmt.Fprintf(&text, "  %s=%g\n", a.Tag, a.Value)
		}
		if len(r.Preparation.Axes) > 0 {
			fmt.Fprintln(&text, "Requires explicit FontTools interpreter when obtaining.")
		}
	}
	_, err := io.WriteString(out, text.String())
	return err
}
