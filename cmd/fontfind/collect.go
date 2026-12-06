package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/collection"
	"github.com/npillmayer/fontfind/locate/googlefont"
	"github.com/npillmayer/fontfind/locate/systemfont"
	"github.com/urfave/cli/v3"
)

func collectCommand(out, errOut io.Writer, host systemfont.IO, client *http.Client, runner fontfind.PreparationRunner) *cli.Command {
	return &cli.Command{
		Name: "collect", Usage: "Collect project fonts and publish a portable fonts.yaml mapping",
		Description:               "Reads explicit YAML requirements. Saved catalogs are never refreshed. Downloads and external instancing require explicit options. Older fonts are retained unless --prune is supplied for a quiet project.",
		DisableSliceFlagSeparator: true,
		OnUsageError:              func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err },
		Flags: []cli.Flag{
			&cli.StringFlag{Name: "requirements", Usage: "Requirements YAML FILE (required)", TakesFile: true, OnlyOnce: true},
			&cli.StringFlag{Name: "output", Usage: "Project DIRECTORY (required)", OnlyOnce: true},
			&cli.StringSliceFlag{Name: "catalog", Usage: "Saved catalog as FORMAT:FILE; repeat in source order"},
			&cli.StringFlag{Name: "app-key", Value: "fontfind", Usage: "Config app key when --catalog is omitted", OnlyOnce: true},
			&cli.StringFlag{Name: "generics", Usage: "JSON family-to-generic-memberships FILE", TakesFile: true, OnlyOnce: true},
			&cli.BoolFlag{Name: "prepare", Usage: "Enable collection extraction and variable-font preparation"},
			&cli.StringFlag{Name: "fonttools-python", Usage: "Explicit Python with FontTools; requires --prepare", OnlyOnce: true},
			&cli.BoolFlag{Name: "cache", Usage: "Use a managed cache for obtained fonts (implicit with Google catalogs)"},
			&cli.StringFlag{Name: "cache-dir", Usage: "Managed cache directory; implies --cache", OnlyOnce: true},
			&cli.StringFlag{Name: "cache-app-key", Value: "fontfind", Usage: "Cache app key; exclusive with --cache-dir; implies --cache", OnlyOnce: true},
			&cli.BoolFlag{Name: "download", Usage: "Permit downloading selected Google fonts on cache misses"},
			&cli.BoolFlag{Name: "prune", Usage: "Remove obsolete owned fonts after success; requires a quiet project"},
			&cli.DurationFlag{Name: "timeout", Value: 2 * time.Minute, Usage: "Positive deadline for the entire collection", OnlyOnce: true},
			&cli.BoolFlag{Name: "json", Usage: "Print a structured collection report"},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() != 0 || strings.TrimSpace(c.String("requirements")) == "" || strings.TrimSpace(c.String("output")) == "" {
				return fmt.Errorf("collect requires --requirements FILE and --output DIRECTORY, without positional arguments")
			}
			if c.Duration("timeout") <= 0 {
				return fmt.Errorf("--timeout must be positive")
			}
			options := collection.Options{OutputDir: c.String("output"), Prepare: c.Bool("prepare"), Prune: c.Bool("prune"), Download: googlefont.DownloadOptions{AllowDownload: c.Bool("download"), Client: client}}
			if c.IsSet("fonttools-python") {
				if !options.Prepare || strings.TrimSpace(c.String("fonttools-python")) == "" {
					return fmt.Errorf("--fonttools-python requires --prepare and an interpreter")
				}
				options.FontTools = &fontfind.FontToolsBackend{Python: c.String("fonttools-python"), Runner: runner}
			}
			var err error
			options.Catalogs, err = catalogOptions(c)
			if err != nil {
				return err
			}
			useCache := c.Bool("cache") || c.IsSet("cache-dir") || c.IsSet("cache-app-key")
			for _, cat := range options.Catalogs.Catalogs {
				if cat.Provider == fontfind.ProviderGoogleFonts {
					useCache = true
				}
			}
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
			if useCache {
				options.Cache, err = fontfind.NewCache(cacheOptions)
				if err != nil {
					return err
				}
			}
			ctx, cancel := context.WithTimeout(ctx, c.Duration("timeout"))
			defer cancel()
			req, err := collection.LoadRequirements(ctx, c.String("requirements"), host)
			if err != nil {
				return err
			}
			result, collectErr := collection.Collect(ctx, req, options, host)
			if result.Publication == collection.NotPublished {
				if collectionNoMatchOnly(collectErr) {
					if _, err := fmt.Fprintln(errOut, collectErr); err != nil {
						return errors.Join(collectErr, fmt.Errorf("collection diagnostic output failed: %w", err))
					}
					return errNoMatch
				}
				return collectErr
			}
			if err := printCollection(out, result, c.Bool("json")); err != nil {
				err = fmt.Errorf("collection %s at %q; report output failed: %w", result.Publication, result.MappingPath, err)
				return errors.Join(collectErr, err)
			}
			return collectErr
		},
	}
}

// Collection joins cleanup failures to the original error. Exit 1 is reserved
// for an unmatched requirement without another failure anywhere in that tree.
func collectionNoMatchOnly(err error) bool {
	if err == collection.ErrNoMatch {
		return true
	}
	switch wrapped := err.(type) {
	case interface{ Unwrap() []error }:
		causes := wrapped.Unwrap()
		if len(causes) == 0 {
			return false
		}
		for _, cause := range causes {
			if !collectionNoMatchOnly(cause) {
				return false
			}
		}
		return true
	case interface{ Unwrap() error }:
		return collectionNoMatchOnly(wrapped.Unwrap())
	default:
		return false
	}
}

func printCollection(out io.Writer, result collection.Result, asJSON bool) error {
	if asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(result)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Collection %s: %s\n", result.Publication, result.MappingPath)
	fmt.Fprintf(&b, "%d requirements; %d fonts created, %d reused, %d pruned\n", len(result.Entries), len(result.Created), len(result.Reused), len(result.Pruned))
	for _, entry := range result.Entries {
		fmt.Fprintf(&b, "%s -> %s", entry.Requirement, entry.Path)
		if entry.Match != nil {
			fmt.Fprintf(&b, " (%s: %s)", entry.Match.Confidence, entry.Match.Explanation)
		}
		if entry.Preparation != nil {
			fmt.Fprintf(&b, " [face %d, %s]", entry.Preparation.Face, entry.Preparation.Backend)
		}
		if entry.Match != nil {
			fmt.Fprintf(&b, "\n  selected: %s", collectionActualText(entry.Match.Actual))
		}
		if entry.Preparation != nil {
			fmt.Fprintf(&b, "\n  prepared: %s", collectionActualText(entry.Preparation.Actual))
		}
		fmt.Fprintf(&b, "\n  source: %s (%s, %s); obtained: %s (%s)\n", entry.Source.Origin, entry.Source.Provider, entry.Source.Source, entry.Resource.Path, entry.Resource.Source)
	}
	_, err := io.WriteString(out, b.String())
	return err
}

func collectionActualText(actual collection.Actual) string {
	family, weight, slant := "unknown", "unknown", "unknown"
	if actual.Family != nil {
		family = fmt.Sprintf("%q", *actual.Family)
	}
	if actual.Weight != nil {
		weight = fmt.Sprintf("%g", *actual.Weight)
	}
	if actual.Slant != nil {
		slant = string(*actual.Slant)
	}
	return fmt.Sprintf("family %s, weight %s, slant %s", family, weight, slant)
}
