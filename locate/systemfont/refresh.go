package systemfont

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/locate/googlefont"
)

// CommandRunner executes one exporter with separate arguments and returns its
// stdout. It must honor ctx, wait for the command to finish (including file
// writes), and return an error on unsuccessful execution. A custom runner is an
// explicit execution capability; it can be used on any host for controlled
// tests. Windows writes its JSON to the -OutputPath argument, not stdout.
type CommandRunner func(ctx context.Context, program string, args ...string) ([]byte, error)

// RefreshOptions selects one provider and destination. Provider is required;
// there is no platform inference or fallback to another exporter. OutputPath
// and AppKey are exclusive. With neither, AppKey defaults to "fontfind".
// AppKey is a single directory name beneath os.UserConfigDir. OutputPath is an
// explicit host file path; refresh does not write through the lookup IO interface.
type RefreshOptions struct {
	Provider   fontfind.Provider
	AppKey     string
	OutputPath string
	// GoogleAPIKey and HTTPClient apply only to explicit Google catalog refresh.
	// The key is not read from the environment by this library API.
	GoogleAPIKey string
	HTTPClient   *http.Client
}

// RefreshResult describes the published catalog. Entries counts reader records,
// including unsupported/unverified candidates and Windows family aliases, not
// distinct font files. An empty successful catalog has zero entries.
type RefreshResult struct {
	Provider fontfind.Provider
	Path     string
	Entries  int
}

// RefreshCatalog explicitly runs an exporter (or fetches Google metadata), validates its output with the
// existing reader, and publishes a complete saved catalog. No lookup invokes it.
// A nil runner uses exec.CommandContext with no shell or execution-policy bypass:
// fc-list, system_profiler on macOS, or the embedded PowerShell/WPF exporter on
// Windows. Google uses GoogleAPIKey/HTTPClient without running a command; its
// default destination is <appkey>/google/fonts.json. No font files are downloaded.
// Exporter availability and permission failures are returned as errors.
//
// Refresh preserves raw catalog facts, including unsupported candidates; it does
// not open font files in Go, filter to supported faces, or change strict policy.
// Windows/WPF opens registered files as part of its explicitly requested export.
// Generation, validation and staging failures leave an existing catalog intact.
// Parents are created with mode 0700, files staged with 0600. Existing regular
// catalog files are replaced; destination symlinks/non-regular files are rejected.
// Parent symlinks are resolved for the returned absolute path.
//
// Publication uses same-directory os.Rename, with its platform guarantees (not
// guaranteed atomic on non-Unix systems). There is no delete-then-rename fallback
// or crash-durability guarantee. Temporary cleanup errors are preserved; created
// parent directories may remain. Do not concurrently rename destination parents
// or substitute symlinks. Concurrent refreshes publish independently; the last
// successful rename wins.
//
// Cancellation prevents publication when observed before rename. Once rename
// succeeds, late cancellation does not undo it. Existing cached locators and
// registries are not invalidated: recreate them; MatchCatalogs reloads per call.
// Nil ctx is allowed. All errors return a zero result and preserve their causes.
func RefreshCatalog(ctx context.Context, options RefreshOptions, runner CommandRunner) (RefreshResult, error) {
	return refreshCatalog(ctx, options, runner, diskRefreshOps())
}

const fontconfigFormat = `%{file|cescape}\t%{family[0]|cescape}\t%{weight}\t%{slant}\t%{index}\t%{variable}\n`

func refreshCatalog(ctx context.Context, options RefreshOptions, runner CommandRunner, ops refreshOps) (result RefreshResult, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if parser(options.Provider) == nil && options.Provider != fontfind.ProviderGoogleFonts {
		return result, fmt.Errorf("%w: choose fontconfig, macos, windows or google for refresh", fontfind.ErrInvalidRequest)
	}
	if options.Provider != fontfind.ProviderGoogleFonts && (options.GoogleAPIKey != "" || options.HTTPClient != nil) {
		return result, fmt.Errorf("%w: Google options require the Google provider", fontfind.ErrInvalidRequest)
	}
	destination, err := refreshDestination(options)
	if err != nil {
		return result, err
	}
	fail := func(op string, err error) (RefreshResult, error) {
		return RefreshResult{}, failure(options.Provider, op, destination, err)
	}
	if runner == nil {
		if (options.Provider == fontfind.ProviderMacOS && runtime.GOOS != "darwin") ||
			(options.Provider == fontfind.ProviderWindows && runtime.GOOS != "windows") {
			return fail("refresh", fmt.Errorf("%w: exporter for %s is unavailable on %s", fontfind.ErrUnsupported, options.Provider, runtime.GOOS))
		}
		runner = runCatalogCommand
	}
	if err := checkRefreshTarget(destination); err != nil {
		return fail("destination", err)
	}
	var data []byte
	if options.Provider == fontfind.ProviderGoogleFonts {
		data, err = googlefont.FetchCatalog(ctx, options.GoogleAPIKey, options.HTTPClient)
	} else {
		data, err = generateCatalog(ctx, options.Provider, runner)
	}
	if err = errors.Join(err, ctx.Err()); err != nil {
		return fail("export command", err)
	}
	data = bytes.Clone(data) // validate and publish the same owned bytes
	var count int
	if options.Provider == fontfind.ProviderGoogleFonts {
		count, err = googlefont.ValidateCatalog(data)
	} else {
		var entries []candidate
		entries, err = parser(options.Provider)(data)
		count = len(entries)
	}
	if err = errors.Join(err, ctx.Err()); err != nil {
		return fail("validate refresh", err)
	}
	return publishCatalog(ctx, options.Provider, destination, data, count, "refresh", ops)
}

// Shared by refresh and import: publication never runs exporters or changes bytes.
func publishCatalog(ctx context.Context, provider fontfind.Provider, destination string, data []byte, count int, operation string, ops refreshOps) (result RefreshResult, err error) {
	fail := func(op string, err error) (RefreshResult, error) {
		return RefreshResult{}, failure(provider, op, destination, err)
	}
	dir, name := filepath.Split(destination)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fail("catalog directory", err)
	}
	dir, err = filepath.EvalSymlinks(dir)
	if err != nil {
		return fail("catalog directory", err)
	}
	destination = filepath.Join(dir, name)
	if err := checkRefreshTarget(destination); err != nil {
		return fail("destination", err)
	}
	if err := ctx.Err(); err != nil {
		return fail(operation, err)
	}
	file, err := ops.createTemp(dir, ".fontfind-catalog-*.tmp")
	if err != nil {
		return fail("stage "+operation, err)
	}
	closed, published := false, false
	defer func() {
		var cleanup error
		if !closed {
			cleanup = file.Close()
		}
		if !published {
			cleanup = errors.Join(cleanup, ops.remove(file.Name()))
		}
		if cleanup != nil {
			err = errors.Join(err, failure(provider, operation+" cleanup", file.Name(), cleanup))
		}
	}()
	if err := ctx.Err(); err != nil {
		return fail("stage "+operation, err)
	}
	n, err := file.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err = errors.Join(err, ctx.Err()); err != nil {
		return fail("write "+operation, err)
	}
	if err := errors.Join(file.Sync(), ctx.Err()); err != nil {
		return fail("sync "+operation, err)
	}
	closed = true
	if err := errors.Join(file.Close(), ctx.Err()); err != nil {
		return fail("close "+operation, err)
	}
	if err := checkRefreshTarget(destination); err != nil {
		return fail("destination", err)
	}
	if err := ctx.Err(); err != nil {
		return fail("publish "+operation, err)
	}
	if err := ops.rename(file.Name(), destination); err != nil {
		return fail("publish "+operation, err)
	}
	published = true
	return RefreshResult{Provider: provider, Path: destination, Entries: count}, nil
}

func generateCatalog(ctx context.Context, provider fontfind.Provider, runner CommandRunner) (data []byte, err error) {
	switch provider {
	case fontfind.ProviderFontconfig:
		rows, err := runner(ctx, "fc-list", "--format="+fontconfigFormat)
		if err != nil {
			return nil, err
		}
		return append([]byte(fontconfigHeader+"\n"), rows...), nil
	case fontfind.ProviderMacOS:
		return runner(ctx, "system_profiler", "-json", "SPFontsDataType", "-detailLevel", "full")
	case fontfind.ProviderWindows:
		// Only private staging paths reach PowerShell. The real catalog is never
		// handed to an exporter that could fail after writing partial output.
		var stage string
		stage, err = os.MkdirTemp("", "fontfind-windows-refresh-*")
		if err != nil {
			return nil, err
		}
		defer func() { err = errors.Join(err, os.RemoveAll(stage)) }()
		var script string
		script, err = fontfind.WriteWindowsExporter(stage)
		if err != nil {
			return nil, err
		}
		output := filepath.Join(stage, "fonts.json")
		if _, err := runner(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-File", script, "-OutputPath", output); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return os.ReadFile(output)
	}
	return nil, fmt.Errorf("%w: unknown catalog provider", fontfind.ErrInvalidRequest)
}

func refreshDestination(options RefreshOptions) (string, error) {
	if options.OutputPath != "" && options.AppKey != "" {
		return "", fmt.Errorf("%w: output path and app key are exclusive", fontfind.ErrInvalidRequest)
	}
	destination := options.OutputPath
	if destination == "" {
		key := options.AppKey
		if key == "" {
			key = "fontfind"
		}
		if strings.TrimSpace(key) == "" || key == "." || key == ".." || strings.ContainsAny(key, "/\\:\x00\r\n<>\"|?*") {
			return "", fmt.Errorf("%w: app key must be one directory name", fontfind.ErrInvalidRequest)
		}
		config, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		subdir, name := "fontconfig", "fontlist.txt"
		if options.Provider == fontfind.ProviderMacOS {
			subdir, name = "macos", "fonts.json"
		} else if options.Provider == fontfind.ProviderWindows {
			subdir, name = "windows", "fonts.json"
		} else if options.Provider == fontfind.ProviderGoogleFonts {
			subdir, name = "google", "fonts.json"
		}
		destination = filepath.Join(config, key, subdir, name)
	}
	if strings.TrimSpace(destination) == "" || strings.ContainsRune(destination, 0) {
		return "", fmt.Errorf("%w: refresh destination must name a file", fontfind.ErrInvalidRequest)
	}
	if !filepath.IsAbs(destination) {
		if filepath.VolumeName(destination) != "" || os.IsPathSeparator(destination[0]) {
			return "", fmt.Errorf("%w: use an absolute or ordinary relative path", fontfind.ErrInvalidRequest)
		}
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		// Preserve symlink/.. traversal until the parent is resolved on disk.
		destination = cwd + string(filepath.Separator) + destination
	}
	_, name := filepath.Split(destination)
	if name == "" || name == "." || name == ".." {
		return "", fmt.Errorf("%w: refresh destination must name a file", fontfind.ErrInvalidRequest)
	}
	return destination, nil
}

func checkRefreshTarget(destination string) error {
	info, err := os.Lstat(destination)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return &fs.PathError{Op: "refresh destination", Path: destination, Err: fmt.Errorf("%w: destination must be a regular file, not a symlink or directory", fs.ErrInvalid)}
	}
	return nil
}

func runCatalogCommand(ctx context.Context, program string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.WaitDelay = 2 * time.Second
	var stdout bytes.Buffer
	stderr := &commandStderr{}
	cmd.Stdout, cmd.Stderr = &stdout, stderr
	if err := errors.Join(cmd.Run(), ctx.Err()); err != nil {
		return nil, fmt.Errorf("%s: %w; stderr: %s", program, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

type commandStderr struct{ buffer bytes.Buffer }

func (s *commandStderr) String() string { return s.buffer.String() }

func (s *commandStderr) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := 8192 - s.buffer.Len(); remaining > 0 {
		_, _ = s.buffer.Write(p[:min(len(p), remaining)])
	}
	return n, nil
}

// Private failure-injection seam for publication tests; there are no global
// runner/filesystem hooks, and lookup IO retains its existing read-only scope.
type refreshFile interface {
	io.Writer
	Sync() error
	Close() error
	Name() string
}

type refreshOps struct {
	createTemp func(string, string) (refreshFile, error)
	rename     func(string, string) error
	remove     func(string) error
}

func diskRefreshOps() refreshOps {
	return refreshOps{
		createTemp: func(dir, pattern string) (refreshFile, error) { return os.CreateTemp(dir, pattern) },
		rename:     os.Rename,
		remove:     os.Remove,
	}
}
