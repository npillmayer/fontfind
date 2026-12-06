package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/systemfont"
	"github.com/urfave/cli/v3"
)

func catalogFileCommand(name string, out io.Writer, host systemfont.IO) *cli.Command {
	flags := []cli.Flag{
		&cli.StringFlag{Name: "provider", Usage: "Required provider: fontconfig, macos, windows or google", OnlyOnce: true},
		&cli.StringFlag{Name: "input", Usage: "Saved catalog FILE (required)", TakesFile: true, OnlyOnce: true},
		&cli.DurationFlag{Name: "timeout", Value: 2 * time.Minute, Usage: "Positive deadline for catalog IO", OnlyOnce: true},
		&cli.BoolFlag{Name: "json", Usage: "Print a structured JSON report"},
	}
	usage := "Inspect saved catalog metadata without opening fonts"
	if name == "import" {
		usage = "Validate and copy a saved catalog to a configured destination"
		flags = append(flags,
			&cli.StringFlag{Name: "output", Usage: "Catalog FILE to create or replace; exclusive with --app-key", TakesFile: true, OnlyOnce: true},
			&cli.StringFlag{Name: "app-key", Value: "fontfind", Usage: "Config app key when --output is omitted", OnlyOnce: true})
	}
	return &cli.Command{
		Name: name, Usage: usage, Flags: flags,
		Description:  "Reads an existing catalog only. No font files, OS exporters or network requests. Import preserves the original bytes and resource paths, including unsupported entries.",
		OnUsageError: func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err },
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if c.Args().Len() != 0 {
				return fmt.Errorf("catalog %s takes flags, not positional arguments", name)
			}
			source := systemfont.CatalogSource{Provider: catalogProvider(c.String("provider")), Path: c.String("input")}
			if source.Provider == "" {
				return fmt.Errorf("--provider must be fontconfig, macos, windows or google")
			}
			if strings.TrimSpace(source.Path) == "" {
				return fmt.Errorf("catalog %s requires --input FILE", name)
			}
			if c.Duration("timeout") <= 0 {
				return fmt.Errorf("--timeout must be positive")
			}
			ctx, cancel := context.WithTimeout(ctx, c.Duration("timeout"))
			defer cancel()
			if name == "inspect" {
				result, err := systemfont.InspectCatalog(ctx, source, host)
				if err != nil {
					return err
				}
				return printCatalogInspection(out, result, c.Bool("json"))
			}
			options := systemfont.ImportOptions{Source: source}
			if c.IsSet("output") {
				if c.IsSet("app-key") || strings.TrimSpace(c.String("output")) == "" {
					return fmt.Errorf("--output requires a file and is exclusive with --app-key")
				}
				options.OutputPath = c.String("output")
			} else {
				options.AppKey = c.String("app-key")
				if strings.TrimSpace(options.AppKey) == "" {
					return fmt.Errorf("--app-key must be nonempty")
				}
			}
			result, err := systemfont.ImportCatalog(ctx, options, host)
			if err != nil {
				return err
			}
			if c.Bool("json") {
				encoder := json.NewEncoder(out)
				encoder.SetIndent("", "  ")
				err = encoder.Encode(refreshReport{result.Provider, result.Path, result.Entries})
			} else {
				_, err = fmt.Fprintf(out, "Imported %s catalog: %s (%d entries)\n", result.Provider, result.Path, result.Entries)
			}
			if err != nil {
				return fmt.Errorf("catalog imported at %q; report output failed: %w", result.Path, err)
			}
			return nil
		},
	}
}

type catalogInspectionReport struct {
	Provider fontfind.Provider     `json:"provider"`
	Path     string                `json:"path"`
	Entries  int                   `json:"entries"`
	Records  []catalogRecordReport `json:"records"`
}

type catalogRecordReport struct {
	Resource     string                     `json:"resource"`
	Actual       actualReport               `json:"actual"`
	Scope        fontfind.RegistrationScope `json:"scope,omitempty"`
	TypefaceName string                     `json:"typeface_name,omitempty"`
	Problem      *catalogProblemReport      `json:"problem,omitempty"`
}

type catalogProblemReport struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
}

func printCatalogInspection(out io.Writer, result systemfont.CatalogInspection, asJSON bool) error {
	report := catalogInspectionReport{Provider: result.Provider, Path: result.Path, Entries: len(result.Records), Records: make([]catalogRecordReport, 0, len(result.Records))}
	for _, record := range result.Records {
		r := catalogRecordReport{Resource: record.Resource, Actual: preparationActual(record.Attributes), Scope: record.Scope, TypefaceName: record.TypefaceName}
		if record.Problem != nil {
			kind := "error"
			switch {
			case errors.Is(record.Problem, fontfind.ErrUnsupported):
				kind = "unsupported"
			case errors.Is(record.Problem, fontfind.ErrUnverified):
				kind = "unverified"
			}
			r.Problem = &catalogProblemReport{Kind: kind, Message: record.Problem.Error()}
		}
		report.Records = append(report.Records, r)
	}
	if asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}
	if _, err := fmt.Fprintf(out, "%s catalog: %s (%d entries)\n", report.Provider, report.Path, report.Entries); err != nil {
		return err
	}
	for _, record := range report.Records {
		weight, slant := "unknown", "unknown"
		if record.Actual.Weight != nil {
			weight = fmt.Sprint(*record.Actual.Weight)
		}
		if record.Actual.Slant != nil {
			slant = string(*record.Actual.Slant)
		}
		family := ""
		if record.Actual.Family != nil {
			family = *record.Actual.Family
		}
		if _, err := fmt.Fprintf(out, "  %q weight=%s slant=%s resource=%q", family, weight, slant, record.Resource); err != nil {
			return err
		}
		if record.TypefaceName != "" {
			if _, err := fmt.Fprintf(out, " typeface=%q", record.TypefaceName); err != nil {
				return err
			}
		}
		if record.Scope != 0 {
			if _, err := fmt.Fprintf(out, " scope=%d", record.Scope); err != nil {
				return err
			}
		}
		if record.Problem != nil {
			if _, err := fmt.Fprintf(out, " [%s: %s]", record.Problem.Kind, record.Problem.Message); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintln(out); err != nil {
			return err
		}
	}
	return nil
}
