// Command fontfind matches saved font catalogs, obtains and exports static fonts,
// and collects project fonts with a TySE mapping. Catalog refresh/import,
// targeted inspection and explicit collection/variable preparation are separate
// subcommands. Run "fontfind --help" or "fontfind <command> --help" for usage.
//
// Matching does not refresh catalogs or download fonts. Google cache misses need
// --download, and variable preparation needs an explicit --fonttools-python.
// Exit codes are 0 for success, 1 for no match, and 2 for operational/usage errors.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/googlefont"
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
	return runWithRefreshRunner(ctx, args, out, errOut, host, nil)
}

func runWithRefreshRunner(ctx context.Context, args []string, out, errOut io.Writer, host systemfont.IO, runner systemfont.CommandRunner) int {
	return runWithServices(ctx, args, out, errOut, host, runner, nil)
}

func runWithServices(ctx context.Context, args []string, out, errOut io.Writer, host systemfont.IO, runner systemfont.CommandRunner, client *http.Client) int {
	return runWithPreparation(ctx, args, out, errOut, host, runner, client, nil)
}

func runWithPreparation(ctx context.Context, args []string, out, errOut io.Writer, host systemfont.IO, runner systemfont.CommandRunner, client *http.Client, preparation fontfind.PreparationRunner) int {
	err := command(out, errOut, host, runner, client, preparation).Run(ctx, args)
	if errors.Is(err, errNoMatch) {
		return 1
	}
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	return 0
}

func command(out, errOut io.Writer, host systemfont.IO, runner systemfont.CommandRunner, client *http.Client, preparation fontfind.PreparationRunner) *cli.Command {
	return &cli.Command{
		Name: "fontfind", Usage: "Find, obtain and export fonts; manage saved catalogs", Writer: out, ErrWriter: errOut,
		DisableSliceFlagSeparator: true,
		ExitErrHandler:            func(context.Context, *cli.Command, error) {},
		OnUsageError:              func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err },
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() != 0 {
				return fmt.Errorf("unknown command %q", c.Args().First())
			}
			return cli.ShowRootCommandHelp(c)
		},
		Commands: []*cli.Command{fontCommand("find", out, host, client, preparation), fontCommand("obtain", out, host, client, preparation), fontCommand("export", out, host, client, preparation), catalogCommand(out, host, runner, client), preparationCommand("inspect", out, preparation), preparationCommand("prepare", out, preparation), collectCommand(out, errOut, host, client, preparation)},
	}
}

func fontCommand(name string, out io.Writer, host systemfont.IO, client *http.Client, preparation fontfind.PreparationRunner) *cli.Command {
	usage := map[string]string{
		"find":   "Match ordered preferences and report the selected resource",
		"obtain": "Load a selected static font into memory and report its byte count",
		"export": "Obtain a selected static font and save it to a new file",
	}
	flags := []cli.Flag{
		&cli.StringSliceFlag{Name: "catalog", Usage: "Saved catalog as FORMAT:FILE (fontconfig, macos, windows or google); repeat in source order"},
		&cli.StringFlag{Name: "app-key", Value: "fontfind", Usage: "Config app key when --catalog is omitted", OnlyOnce: true},
		&cli.StringFlag{Name: "descriptor", Usage: "JSON descriptor FILE; exclusive with preference flags", TakesFile: true, OnlyOnce: true},
		&cli.StringSliceFlag{Name: "family", Usage: "Family name or generic bucket; repeat in preference order"},
		&cli.StringSliceFlag{Name: "weight", Usage: "Numeric weight or bucket label; repeat in preference order"},
		&cli.StringSliceFlag{Name: "slant", Usage: "upright, italic or oblique; repeat in preference order"},
		&cli.StringFlag{Name: "generics", Usage: "JSON family-to-generic-memberships FILE", TakesFile: true, OnlyOnce: true},
		&cli.BoolFlag{Name: "json", Usage: "Print a structured JSON result"},
		&cli.BoolFlag{Name: "prepare", Usage: "Include preparable collection/variable faces; inspect relevant catalog files"},
		&cli.StringSliceFlag{Name: "axis", Usage: "Explicit TAG=VALUE constraint (requires --prepare); repeat for axes"},
	}
	if name != "find" {
		flags = append(flags,
			&cli.StringFlag{Name: "fonttools-python", Usage: "Explicit Python with FontTools for --prepare variable instancing", OnlyOnce: true},
			&cli.BoolFlag{Name: "cache", Usage: "Store obtained local fonts in the managed cache (Google fonts always use it)"},
			&cli.StringFlag{Name: "cache-dir", Usage: "Explicit host cache directory; implies --cache", OnlyOnce: true},
			&cli.StringFlag{Name: "cache-app-key", Value: "fontfind", Usage: "Cache app key; exclusive with --cache-dir; implies --cache when supplied", OnlyOnce: true},
			&cli.BoolFlag{Name: "download", Usage: "Allow downloading the selected Google font on a managed cache miss"},
			&cli.DurationFlag{Name: "timeout", Value: 2 * time.Minute, Usage: "Positive deadline for obtaining/export", OnlyOnce: true})
	}
	if name == "export" {
		flags = append(flags, &cli.StringFlag{Name: "output", Usage: "New destination FILE (required); parent directory must exist; never overwritten", TakesFile: true, OnlyOnce: true})
	}
	return &cli.Command{
		Name: name, Usage: usage[name], Flags: flags,
		DisableSliceFlagSeparator: true,
		OnUsageError:              func(_ context.Context, _ *cli.Command, err error, _ bool) error { return err },
		Description:               "Uses saved catalogs without refreshing them. Obtaining Google fonts requires a cache hit or explicit --download. Repeat preference flags in priority order; values are not comma-separated.",
		Action: func(ctx context.Context, c *cli.Command) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if c.Args().Len() > 0 {
				return fmt.Errorf("%s takes flags, not positional arguments", name)
			}
			if name == "export" && strings.TrimSpace(c.String("output")) == "" {
				return fmt.Errorf("export requires --output FILE")
			}
			if !c.Bool("prepare") && (c.IsSet("axis") || c.IsSet("fonttools-python")) {
				return fmt.Errorf("--axis and --fonttools-python require --prepare")
			}
			axes, err := axisFlags(c.StringSlice("axis"))
			if err != nil {
				return err
			}
			var backend *fontfind.FontToolsBackend
			if c.IsSet("fonttools-python") {
				if strings.TrimSpace(c.String("fonttools-python")) == "" {
					return fmt.Errorf("--fonttools-python requires an interpreter")
				}
				backend = &fontfind.FontToolsBackend{Python: c.String("fonttools-python"), Runner: preparation}
			}
			var cache *fontfind.Cache
			if name != "find" {
				if c.Duration("timeout") <= 0 {
					return fmt.Errorf("--timeout must be positive")
				}
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, c.Duration("timeout"))
				defer cancel()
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
				if c.Bool("cache") || c.IsSet("cache-dir") || c.IsSet("cache-app-key") {
					var err error
					cache, err = fontfind.NewCache(cacheOptions)
					if err != nil {
						return err
					}
				}
			}
			request, err := requestFromFlags(c)
			if err != nil {
				return err
			}
			options, err := catalogOptions(c)
			if err != nil {
				return err
			}
			var result matching.Result
			if c.Bool("prepare") {
				result, err = systemfont.MatchCatalogsForPreparation(ctx, request, options, systemfont.PreparationOptions{Axes: axes}, host)
			} else {
				result, err = systemfont.MatchCatalogs(ctx, request, options, host)
			}
			if err != nil {
				return err
			}
			if result.Confidence == matching.None {
				if err := printResult(out, result, c.Bool("json")); err != nil {
					return err
				}
				return errNoMatch
			}
			var obtained *obtainedReport
			if name != "find" {
				var font *fontfind.ObtainedFont
				var cached fontfind.CacheResult
				var prepared *fontfind.PreparedFont
				remote := result.Font.Provenance().Source == fontfind.SourceRemote
				managed := remote || c.Bool("cache") || c.IsSet("cache-dir") || c.IsSet("cache-app-key")
				if result.Preparation != nil {
					prepared, err = result.Preparation.Prepare(ctx, result.Font, backend, cache)
					if err == nil {
						font = prepared.Font
						cached = fontfind.CacheResult{Font: font, Path: prepared.CachePath, Hit: prepared.CacheHit}
					}
				} else if remote {
					if cache == nil {
						cache, err = fontfind.NewCache(fontfind.CacheOptions{})
						if err != nil {
							return err
						}
					}
					cached, err = googlefont.Obtain(ctx, result.Font, cache, googlefont.DownloadOptions{AllowDownload: c.Bool("download"), Client: client})
					font = cached.Font
				} else if managed {
					cached, err = cache.Obtain(ctx, result.Font)
					font = cached.Font
				} else {
					font, err = fontfind.Obtain(ctx, result.Font)
				}
				if err != nil {
					return err
				}
				obtained = &obtainedReport{ByteCount: font.Size()}
				if prepared != nil {
					resource, actual := preparationResource(font.Source()), preparationActual(prepared.Actual)
					obtained.Resource, obtained.Actual, obtained.Backend = &resource, &actual, prepared.Backend
				}
				if managed {
					obtained.CachedPath, obtained.CacheHit = cached.Path, &cached.Hit
				}
				// A downloaded Google resource now has real cache bytes and a local
				// path. Local/virtual source provenance remains separate from copies.
				if remote {
					result.Font = font.Source()
				}
				if name == "export" {
					obtained.ExportedPath, err = font.Export(ctx, c.String("output"))
					if err != nil {
						return err
					}
				}
			}
			if err := printOperationResult(out, result, c.Bool("json"), obtained); err != nil {
				if obtained != nil && obtained.ExportedPath != "" {
					return fmt.Errorf("font exported to %q; report output failed: %w", obtained.ExportedPath, err)
				}
				if obtained != nil && obtained.CachedPath != "" {
					return fmt.Errorf("font cached at %q; report output failed: %w", obtained.CachedPath, err)
				}
				return err
			}
			return nil
		},
	}
}

func catalogOptions(c *cli.Command) (systemfont.MatchOptions, error) {
	options := systemfont.MatchOptions{}
	for _, value := range c.StringSlice("catalog") {
		format, file, ok := strings.Cut(value, ":")
		provider := catalogProvider(format)
		if !ok || provider == "" || strings.TrimSpace(file) == "" {
			return options, fmt.Errorf("--catalog requires fontconfig:FILE, macos:FILE, windows:FILE or google:FILE")
		}
		options.Catalogs = append(options.Catalogs, systemfont.CatalogSource{Provider: provider, Path: file})
	}
	if len(options.Catalogs) > 0 && c.IsSet("app-key") {
		return options, fmt.Errorf("--catalog and --app-key are mutually exclusive")
	}
	if len(options.Catalogs) == 0 {
		options.AppKey = c.String("app-key")
	}
	if c.IsSet("generics") {
		data, err := os.ReadFile(c.String("generics"))
		if err != nil {
			return options, err
		}
		options.Generics, err = decodeGenerics(data)
		if err != nil {
			return options, fmt.Errorf("generic assignments: %w", err)
		}
	}
	return options, nil
}

func catalogProvider(format string) fontfind.Provider {
	return map[string]fontfind.Provider{"fontconfig": fontfind.ProviderFontconfig, "macos": fontfind.ProviderMacOS, "windows": fontfind.ProviderWindows, "google": fontfind.ProviderGoogleFonts}[format]
}
