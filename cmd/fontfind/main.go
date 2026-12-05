// Command fontfind finds fonts in explicitly saved catalogs.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/systemfont"
	"github.com/npillmayer/fontfind/matching"
	"github.com/urfave/cli/v3"
)

var errNoMatch = errors.New("no matching font")

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := run(ctx, os.Args, os.Stdout, os.Stderr, nil)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, out, errOut io.Writer, host systemfont.IO) int {
	err := command(out, errOut, host).Run(ctx, args)
	if errors.Is(err, errNoMatch) {
		return 1
	}
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	return 0
}

func command(out, errOut io.Writer, host systemfont.IO) *cli.Command {
	return &cli.Command{
		Name: "fontfind", Usage: "Find a font in saved catalogs", Writer: out, ErrWriter: errOut,
		DisableSliceFlagSeparator: true,
		ExitErrHandler:            func(context.Context, *cli.Command, error) {},
		OnUsageError:              func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err },
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() != 0 {
				return fmt.Errorf("unknown command %q", c.Args().First())
			}
			return cli.ShowRootCommandHelp(c)
		},
		Commands: []*cli.Command{{
			Name: "find", Usage: "Match ordered preferences and report the selected resource",
			DisableSliceFlagSeparator: true,
			OnUsageError:              func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err },
			Description:               "Reads saved catalogs only. Does not refresh catalogs or download fonts. Repeat preference flags in priority order; values are not comma-separated.",
			Flags: []cli.Flag{
				&cli.StringSliceFlag{Name: "catalog", Usage: "Saved catalog as FORMAT:FILE (fontconfig, macos or windows); repeat in source order"},
				&cli.StringFlag{Name: "app-key", Value: "fontfind", Usage: "Config app key when --catalog is omitted", OnlyOnce: true},
				&cli.StringFlag{Name: "descriptor", Usage: "JSON descriptor FILE; exclusive with preference flags", TakesFile: true, OnlyOnce: true},
				&cli.StringSliceFlag{Name: "family", Usage: "Family name or generic bucket; repeat in preference order"},
				&cli.StringSliceFlag{Name: "weight", Usage: "Numeric weight or bucket label; repeat in preference order"},
				&cli.StringSliceFlag{Name: "slant", Usage: "upright, italic or oblique; repeat in preference order"},
				&cli.StringFlag{Name: "generics", Usage: "JSON family-to-generic-memberships FILE", TakesFile: true, OnlyOnce: true},
				&cli.BoolFlag{Name: "json", Usage: "Print a structured JSON result"},
			},
			Action: func(ctx context.Context, c *cli.Command) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				if c.Args().Len() > 0 {
					return fmt.Errorf("find takes flags, not positional arguments")
				}
				request, err := requestFromFlags(c)
				if err != nil {
					return err
				}
				options := systemfont.MatchOptions{}
				for _, value := range c.StringSlice("catalog") {
					format, file, ok := strings.Cut(value, ":")
					provider := map[string]fontfind.Provider{"fontconfig": fontfind.ProviderFontconfig, "macos": fontfind.ProviderMacOS, "windows": fontfind.ProviderWindows}[format]
					if !ok || provider == "" || strings.TrimSpace(file) == "" {
						return fmt.Errorf("--catalog requires fontconfig:FILE, macos:FILE or windows:FILE")
					}
					options.Catalogs = append(options.Catalogs, systemfont.CatalogSource{Provider: provider, Path: file})
				}
				if len(options.Catalogs) > 0 && c.IsSet("app-key") {
					return fmt.Errorf("--catalog and --app-key are mutually exclusive")
				}
				if len(options.Catalogs) == 0 {
					options.AppKey = c.String("app-key")
				}
				if c.IsSet("generics") {
					data, err := os.ReadFile(c.String("generics"))
					if err != nil {
						return err
					}
					options.Generics, err = decodeGenerics(data)
					if err != nil {
						return fmt.Errorf("generic assignments: %w", err)
					}
				}
				result, err := systemfont.MatchCatalogs(ctx, request, options, host)
				if err != nil {
					return err
				}
				if err := printResult(out, result, c.Bool("json")); err != nil {
					return err
				}
				if result.Confidence == matching.None {
					return errNoMatch
				}
				return nil
			},
		}},
	}
}
