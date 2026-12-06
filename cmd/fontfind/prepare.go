package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
	"github.com/urfave/cli/v3"
)

func preparationCommand(name string, out io.Writer, runner fontfind.PreparationRunner) *cli.Command {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "input", Usage: "Explicit font FILE to inspect or prepare", TakesFile: true, OnlyOnce: true},
		&cli.DurationFlag{Name: "timeout", Value: 2 * time.Minute, Usage: "Positive operation deadline", OnlyOnce: true},
		&cli.BoolFlag{Name: "json", Usage: "Print structured metadata and output locations"},
	}
	usage := "Inspect faces and axes of one explicit font file without helpers"
	if name == "prepare" {
		usage = "Extract one face and optionally instance it into a concrete static font"
		flags = append(flags,
			&cli.IntFlag{Name: "face", Usage: "Zero-based face index (required for collections)", OnlyOnce: true},
			&cli.StringSliceFlag{Name: "axis", Usage: "User-space TAG=VALUE; repeat for axes; omitted axes use font defaults"},
			&cli.StringFlag{Name: "fonttools-python", Usage: "Explicit Python interpreter with FontTools >= 4.51.0; required for variable fonts", OnlyOnce: true},
			&cli.StringFlag{Name: "output", Usage: "New output FILE; parent must exist; never overwritten", TakesFile: true, OnlyOnce: true},
			&cli.BoolFlag{Name: "cache", Usage: "Cache the prepared result"},
			&cli.StringFlag{Name: "cache-dir", Usage: "Explicit host cache directory; implies --cache", OnlyOnce: true},
			&cli.StringFlag{Name: "cache-app-key", Value: "fontfind", Usage: "Cache app key; implies --cache; exclusive with --cache-dir", OnlyOnce: true})
	}
	return &cli.Command{Name: name, Usage: usage, Flags: flags, DisableSliceFlagSeparator: true,
		OnUsageError: func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err },
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() != 0 || strings.TrimSpace(c.String("input")) == "" {
				return fmt.Errorf("%s requires --input FILE and no positional arguments", name)
			}
			if c.Duration("timeout") <= 0 {
				return fmt.Errorf("--timeout must be positive")
			}
			ctx, cancel := context.WithTimeout(ctx, c.Duration("timeout"))
			defer cancel()
			options := fontfind.PrepareOptions{}
			if name == "prepare" {
				if c.IsSet("face") {
					index := c.Int("face")
					if index < 0 {
						return fmt.Errorf("--face must be nonnegative")
					}
					options.FaceIndex = &index
				}
				var err error
				options.Axes, err = axisFlags(c.StringSlice("axis"))
				if err != nil {
					return err
				}
				if c.IsSet("fonttools-python") {
					if strings.TrimSpace(c.String("fonttools-python")) == "" {
						return fmt.Errorf("--fonttools-python must name an interpreter")
					}
					options.FontTools = &fontfind.FontToolsBackend{Python: c.String("fonttools-python"), Runner: runner}
				}
				if c.IsSet("output") && strings.TrimSpace(c.String("output")) == "" {
					return fmt.Errorf("--output must name a new file")
				}
				if c.Bool("cache") || c.IsSet("cache-dir") || c.IsSet("cache-app-key") {
					cacheOptions := fontfind.CacheOptions{AppKey: c.String("cache-app-key")}
					if strings.TrimSpace(cacheOptions.AppKey) == "" {
						return fmt.Errorf("--cache-app-key must be nonempty")
					}
					if c.IsSet("cache-dir") {
						if c.IsSet("cache-app-key") || strings.TrimSpace(c.String("cache-dir")) == "" {
							return fmt.Errorf("--cache-dir requires a directory and is exclusive with --cache-app-key")
						}
						cacheOptions = fontfind.CacheOptions{Directory: c.String("cache-dir")}
					}
					var err error
					options.Cache, err = fontfind.NewCache(cacheOptions)
					if err != nil {
						return err
					}
				}
			}
			dir, file := filepath.Split(c.String("input"))
			if dir == "" {
				dir = "."
			}
			if file == "" || file == "." || file == ".." {
				return fmt.Errorf("--input must name a file")
			}
			source := fontfind.ScalableFont{Name: file}
			source.SetFSWithProvenance(fontfind.LocalDirFS(dir), file, fontfind.Provenance{Origin: c.String("input")})
			if name == "inspect" {
				info, err := fontfind.InspectFont(ctx, source)
				if err != nil {
					return err
				}
				return printInspection(out, source, info, c.Bool("json"))
			}
			prepared, err := fontfind.Prepare(ctx, source, options)
			if err != nil {
				return err
			}
			exported := ""
			if c.IsSet("output") {
				exported, err = prepared.Font.Export(ctx, c.String("output"))
				if err != nil {
					return err
				}
			}
			if err := printPrepared(out, prepared, exported, c.Bool("json")); err != nil {
				if exported != "" {
					return fmt.Errorf("font exported to %q; report output failed: %w", exported, err)
				}
				if prepared.CachePath != "" {
					return fmt.Errorf("font cached at %q; report output failed: %w", prepared.CachePath, err)
				}
				return err
			}
			return nil
		}}
}

func axisFlags(args []string) (map[string]float64, error) {
	axes := map[string]float64{}
	for _, arg := range args {
		tag, value, ok := strings.Cut(arg, "=")
		n, err := strconv.ParseFloat(value, 64)
		if !ok || len(tag) != 4 || err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, fmt.Errorf("--axis requires a four-character TAG and finite VALUE")
		}
		if _, exists := axes[tag]; exists {
			return nil, fmt.Errorf("duplicate axis %q", tag)
		}
		axes[tag] = n
	}
	return axes, matching.ValidateAxes(axes)
}

func preparationResource(font fontfind.ScalableFont) resourceReport {
	p := font.Provenance()
	local, _ := font.LocalPath()
	return resourceReport{Path: font.Path(), LocalPath: local, Provider: p.Provider, Source: p.Source, Origin: p.Origin, Scope: p.Scope}
}
func preparationActual(a fontfind.Attributes) actualReport {
	r := actualReport{}
	if a.Family != "" {
		r.Family = &a.Family
	}
	if a.Weight != 0 {
		r.Weight = &a.Weight
	}
	if a.Slant != "" {
		r.Slant = &a.Slant
	}
	return r
}

type inspectedFace struct {
	Index   int             `json:"index"`
	Actual  actualReport    `json:"actual"`
	Outline string          `json:"outline"`
	Axes    []fontfind.Axis `json:"axes,omitempty"`
}
type inspectionReport struct {
	Source     resourceReport  `json:"source"`
	Collection bool            `json:"collection"`
	Faces      []inspectedFace `json:"faces"`
}

func printInspection(out io.Writer, source fontfind.ScalableFont, info fontfind.FontInspection, asJSON bool) error {
	r := inspectionReport{Source: preparationResource(source), Collection: info.Collection}
	for _, face := range info.Faces {
		r.Faces = append(r.Faces, inspectedFace{face.Index, preparationActual(face.Actual), face.Outline, face.Axes})
	}
	if asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(r)
	}
	var text strings.Builder
	fmt.Fprintf(&text, "%s: %d face(s), collection: %t\n", source.Path(), len(info.Faces), info.Collection)
	for _, face := range info.Faces {
		fmt.Fprintf(&text, "Face %d: %s (%s)\n", face.Index, face.Actual.Family, face.Outline)
		for _, axis := range face.Axes {
			fmt.Fprintf(&text, "  %s: %g..%g, default %g\n", axis.Tag, axis.Min, axis.Max, axis.Default)
		}
	}
	_, err := io.WriteString(out, text.String())
	return err
}

type preparedReport struct {
	Source    resourceReport            `json:"source"`
	Resource  resourceReport            `json:"resource"`
	Actual    actualReport              `json:"actual"`
	FaceIndex int                       `json:"face_index"`
	Axes      []fontfind.AxisCoordinate `json:"axes"`
	Backend   string                    `json:"backend"`
	Obtained  obtainedReport            `json:"obtained"`
}

func printPrepared(out io.Writer, p *fontfind.PreparedFont, exported string, asJSON bool) error {
	r := preparedReport{Source: preparationResource(p.Source), Resource: preparationResource(p.Font.Source()), Actual: preparationActual(p.Actual), FaceIndex: p.FaceIndex, Axes: p.Axes, Backend: p.Backend, Obtained: obtainedReport{ByteCount: p.Font.Size(), ExportedPath: exported, CachedPath: p.CachePath}}
	if p.CachePath != "" {
		r.Obtained.CacheHit = &p.CacheHit
	}
	if asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(r)
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Prepared face %d: %s, %d bytes (%s)\n", p.FaceIndex, p.Actual.Family, p.Font.Size(), p.Backend)
	for _, axis := range p.Axes {
		fmt.Fprintf(&text, "  %s=%g\n", axis.Tag, axis.Value)
	}
	if p.CachePath != "" {
		fmt.Fprintf(&text, "Cached: %s (reused preparation: %t)\n", p.CachePath, p.CacheHit)
	}
	if exported != "" {
		fmt.Fprintf(&text, "Exported: %s\n", exported)
	}
	_, err := io.WriteString(out, text.String())
	return err
}
