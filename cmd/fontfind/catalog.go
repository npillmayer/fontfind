package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/systemfont"
	"github.com/urfave/cli/v3"
)

func catalogCommand(out io.Writer, host systemfont.IO, runner systemfont.CommandRunner, client *http.Client) *cli.Command {
	return &cli.Command{
		Name: "catalog", Usage: "Manage saved font catalogs",
		OnUsageError: func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err },
		Action: func(_ context.Context, c *cli.Command) error {
			if c.Args().Len() != 0 {
				return fmt.Errorf("unknown catalog command %q", c.Args().First())
			}
			return cli.ShowSubcommandHelp(c)
		},
		Commands: []*cli.Command{{
			Name: "refresh", Usage: "Explicitly generate and replace one saved catalog",
			Description:  "Runs the selected OS exporter, or fetches Google metadata using GOOGLE_FONTS_API_KEY. Validates before replacing the saved catalog. No font files are downloaded.",
			OnUsageError: func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err },
			Flags: []cli.Flag{
				&cli.StringFlag{Name: "provider", Usage: "Required provider: fontconfig, macos, windows or google", OnlyOnce: true},
				&cli.StringFlag{Name: "output", Usage: "Catalog FILE to create or replace; exclusive with --app-key", TakesFile: true, OnlyOnce: true},
				&cli.StringFlag{Name: "app-key", Value: "fontfind", Usage: "Config app key when --output is omitted", OnlyOnce: true},
				&cli.DurationFlag{Name: "timeout", Value: 2 * time.Minute, Usage: "Positive deadline for refresh", OnlyOnce: true},
				&cli.BoolFlag{Name: "json", Usage: "Print provider, saved path and entry count as JSON"},
			},
			Action: func(ctx context.Context, c *cli.Command) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				if c.Args().Len() != 0 {
					return fmt.Errorf("catalog refresh takes flags, not positional arguments")
				}
				options := systemfont.RefreshOptions{Provider: catalogProvider(c.String("provider"))}
				if options.Provider == "" {
					return fmt.Errorf("--provider must be fontconfig, macos, windows or google")
				}
				if options.Provider == fontfind.ProviderGoogleFonts {
					options.GoogleAPIKey, options.HTTPClient = os.Getenv("GOOGLE_FONTS_API_KEY"), client
				}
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
				if c.Duration("timeout") <= 0 {
					return fmt.Errorf("--timeout must be positive")
				}
				ctx, cancel := context.WithTimeout(ctx, c.Duration("timeout"))
				defer cancel()
				result, err := systemfont.RefreshCatalog(ctx, options, runner)
				if err != nil {
					return err
				}
				if err := printRefresh(out, result, c.Bool("json")); err != nil {
					return fmt.Errorf("catalog refreshed at %q; report output failed: %w", result.Path, err)
				}
				return nil
			},
		}, catalogFileCommand("import", out, host), catalogFileCommand("inspect", out, host)},
	}
}

type refreshReport struct {
	Provider fontfind.Provider `json:"provider"`
	Path     string            `json:"path"`
	Entries  int               `json:"entries"`
}

func printRefresh(out io.Writer, result systemfont.RefreshResult, asJSON bool) error {
	if asJSON {
		encoder := json.NewEncoder(out)
		encoder.SetIndent("", "  ")
		return encoder.Encode(refreshReport{result.Provider, result.Path, result.Entries})
	}
	_, err := fmt.Fprintf(out, "Refreshed %s catalog: %s (%d entries)\n", result.Provider, result.Path, result.Entries)
	return err
}
