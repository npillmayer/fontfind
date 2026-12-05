package fontfind

import (
	_ "embed"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

// Embed the maintained source files directly so the distributed exporter cannot
// drift from the scripts exercised by the Windows integration tests.
//
//go:embed scripts/export-windows-fonts.ps1
var windowsExporterScript string

//go:embed scripts/WindowsFontCatalog.psm1
var windowsExporterModule string

// WriteWindowsExporter writes the bundled export-windows-fonts.ps1 and
// WindowsFontCatalog.psm1 into dir, returning the entry-point script's absolute
// path. Applications do not need a source checkout, PowerShell or WPF to write
// these files. The function never executes them or reads/refreshes a font catalog.
//
// dir must be nonempty and may be relative. Missing directories are created with
// mode 0755, and files with mode 0644 (subject to umask). Existing files, including
// symlinks and identical copies, are never overwritten: errors.Is(err,
// fs.ErrExist) reports a collision. Use a fresh caller-owned directory to stage
// a new exporter version. Callers must not concurrently modify that directory.
//
// On failure, files created by this call are removed; cleanup failures are joined
// to the original error. Created directories may remain. Execution and its
// platform requirements are the caller's separate, explicit responsibility.
func WriteWindowsExporter(dir string) (scriptPath string, err error) {
	if dir == "" {
		return "", &fs.PathError{Op: "write Windows exporter", Path: dir, Err: fs.ErrInvalid}
	}
	dir, err = filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		return "", err
	}
	var created []string
	defer func() {
		if err != nil {
			for _, name := range created {
				if cleanupErr := os.Remove(name); cleanupErr != nil {
					err = errors.Join(err, cleanupErr)
				}
			}
		}
	}()
	// Publish the entry point last; its $PSScriptRoot import finds the sibling
	// module. Neither a shell nor an executable permission bit is needed here.
	for _, asset := range []struct{ name, data string }{
		{"WindowsFontCatalog.psm1", windowsExporterModule},
		{"export-windows-fonts.ps1", windowsExporterScript},
	} {
		name := filepath.Join(dir, asset.name)
		file, openErr := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if openErr != nil {
			return "", openErr
		}
		created = append(created, name)
		_, writeErr := io.WriteString(file, asset.data)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			return "", errors.Join(writeErr, closeErr)
		}
	}
	return filepath.Join(dir, "export-windows-fonts.ps1"), nil
}
