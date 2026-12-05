package fontfind

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Export writes the retained bytes to a new local file and returns its absolute
// path. Parent directories must exist; their symlinks are resolved for the
// returned path. The destination itself is never followed or overwritten, even
// when it contains identical bytes or aliases the original source. Collisions
// preserve fs.ErrExist. Source paths and provenance are unchanged.
//
// A mode-0600 temporary file is written, synced and closed in the destination
// directory, then published with an atomic no-replace hard link. The destination
// filesystem must support hard links. Failures before publication leave no
// destination created by this call; temporary cleanup errors are reported.
// After publication, a cleanup failure returns the completed path with an error.
// This guarantees complete-file visibility, not directory durability after a
// system crash. Callers must not concurrently rename the destination directory.
//
// Export never rereads the source. Cancellation is checked between synchronous
// file operations and immediately before publication; once published, late
// cancellation does not undo the export. Nil ctx is allowed. A nil or zero-value
// ObtainedFont cannot be exported.
func (f *ObtainedFont) Export(ctx context.Context, destination string) (string, error) {
	return f.export(ctx, destination, diskExportOps())
}

// Private operation seam for deterministic write/sync/close/publication failure
// tests. No process-global hooks or alternate public filesystem model is needed.
type exportFile interface {
	io.Writer
	Sync() error
	Close() error
	Name() string
}

type exportOps struct {
	createTemp func(string, string) (exportFile, error)
	link       func(string, string) error
	remove     func(string) error
}

func diskExportOps() exportOps {
	return exportOps{
		createTemp: func(dir, pattern string) (exportFile, error) { return os.CreateTemp(dir, pattern) },
		link:       os.Link,
		remove:     os.Remove,
	}
}

func (f *ObtainedFont) export(ctx context.Context, destination string, ops exportOps) (published string, err error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if f == nil || len(f.data) == 0 {
		return "", fmt.Errorf("%w: obtain a font before exporting it", ErrInvalidRequest)
	}
	destination, err = exportDestination(destination)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(destination); err == nil {
		return "", &fs.PathError{Op: "export", Path: destination, Err: fs.ErrExist}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	tmp, err := ops.createTemp(filepath.Dir(destination), ".fontfind-*.tmp")
	if err != nil {
		return "", err
	}
	closed := false
	defer func() {
		var cleanup error
		if !closed {
			cleanup = tmp.Close()
		}
		cleanup = errors.Join(cleanup, ops.remove(tmp.Name()))
		if cleanup != nil {
			if published != "" {
				cleanup = fmt.Errorf("font exported to %q; temporary cleanup failed: %w", published, cleanup)
			} else {
				cleanup = fmt.Errorf("export temporary cleanup: %w", cleanup)
			}
			err = errors.Join(err, cleanup)
		}
	}()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	n, err := tmp.Write(f.data)
	if err == nil && n != len(f.data) {
		err = io.ErrShortWrite
	}
	if err := errors.Join(err, ctx.Err()); err != nil {
		return "", err
	}
	if err := errors.Join(tmp.Sync(), ctx.Err()); err != nil {
		return "", err
	}
	closed = true // os.File.Close closes the descriptor even when it reports an error.
	if err := errors.Join(tmp.Close(), ctx.Err()); err != nil {
		return "", err
	}
	if err := ops.link(tmp.Name(), destination); err != nil {
		return "", err
	}
	return destination, nil
}

func exportDestination(destination string) (string, error) {
	if strings.TrimSpace(destination) == "" {
		return "", fmt.Errorf("%w: export destination must name a file", ErrInvalidRequest)
	}
	// Anchor before resolving symlinks, without cleaning away link/.. traversal.
	if !filepath.IsAbs(destination) {
		if filepath.VolumeName(destination) != "" || os.IsPathSeparator(destination[0]) {
			return "", fmt.Errorf("%w: use an absolute or ordinary relative destination", ErrInvalidRequest)
		}
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		destination = appendLocalPath(cwd, destination)
	}
	dir, name := filepath.Split(destination)
	if name == "" || name == "." || name == ".." {
		return "", fmt.Errorf("%w: export destination must name a file", ErrInvalidRequest)
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}
