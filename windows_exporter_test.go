package fontfind_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/npillmayer/fontfind"
)

func TestWriteWindowsExporterBundle(t *testing.T) {
	// Read the maintained sources only to establish expected bytes. Extraction
	// itself runs from an unrelated directory with no scripts or shell on PATH.
	want := map[string][]byte{}
	for _, name := range []string{"export-windows-fonts.ps1", "WindowsFontCatalog.psm1"} {
		data, err := os.ReadFile(filepath.Join("scripts", name))
		if err != nil {
			t.Fatal(err)
		}
		want[name] = data
	}
	t.Chdir(t.TempDir())
	t.Setenv("PATH", t.TempDir())
	dir := filepath.Join("export tools", "Windows fonts")
	script, err := fontfind.WriteWindowsExporter(dir)
	if err != nil {
		t.Fatal(err)
	}
	absoluteDir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if script != filepath.Join(absoluteDir, "export-windows-fonts.ps1") || !filepath.IsAbs(script) {
		t.Fatalf("entry-point path = %q", script)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != len(want) {
		t.Fatalf("bundle contains %d entries, %v", len(entries), err)
	}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(data, want[entry.Name()]) {
			t.Fatalf("exported %s differs from maintained source: %v", entry.Name(), err)
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			t.Fatalf("exported entry is not a regular file: %v", err)
		}
		if runtime.GOOS != "windows" && info.Mode().Perm()&0111 != 0 {
			t.Fatalf("script was made executable: %v", info.Mode())
		}
	}
	// A second extraction must not silently replace even identical scripts.
	if path, err := fontfind.WriteWindowsExporter(dir); path != "" || !errors.Is(err, fs.ErrExist) {
		t.Fatalf("repeat extraction = %q, %v", path, err)
	}
	for name, data := range want {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || !bytes.Equal(got, data) {
			t.Fatalf("repeat extraction changed %s: %v", name, err)
		}
	}
}

func TestWriteWindowsExporterExistingEntriesAndRollback(t *testing.T) {
	for _, name := range []string{"WindowsFontCatalog.psm1", "export-windows-fonts.ps1"} {
		for _, kind := range []string{"file", "directory", "symlink"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, name)
				const preserved = "caller-owned content"
				target := filepath.Join(t.TempDir(), "outside-target")
				switch kind {
				case "file":
					if err := os.WriteFile(path, []byte(preserved), 0600); err != nil {
						t.Fatal(err)
					}
				case "directory":
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
				case "symlink":
					if err := os.WriteFile(target, []byte(preserved), 0600); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(target, path); err != nil {
						if runtime.GOOS == "windows" {
							t.Skipf("symlink creation unavailable: %v", err)
						}
						t.Fatal(err)
					}
				}
				unrelated := filepath.Join(dir, "keep.txt")
				if err := os.WriteFile(unrelated, []byte(preserved), 0600); err != nil {
					t.Fatal(err)
				}
				got, err := fontfind.WriteWindowsExporter(dir)
				if got != "" || !errors.Is(err, fs.ErrExist) {
					t.Fatalf("collision = %q, %v", got, err)
				}
				var pathErr *fs.PathError
				if !errors.As(err, &pathErr) || pathErr.Path != path {
					t.Fatalf("lost conflicting path: %v", err)
				}
				entries, err := os.ReadDir(dir)
				if err != nil || len(entries) != 2 {
					t.Fatalf("partial bundle left behind: %v, %v", entries, err)
				}
				for _, retained := range []string{unrelated, path} {
					if kind == "directory" && retained == path {
						continue
					}
					data, err := os.ReadFile(retained)
					if err != nil || string(data) != preserved {
						t.Fatalf("changed %s: %q, %v", retained, data, err)
					}
				}
				if kind == "symlink" {
					if link, err := os.Readlink(path); err != nil || link != target {
						t.Fatalf("symlink replaced: %q, %v", link, err)
					}
				}
			})
		}
	}
}

func TestWriteWindowsExporterDirectoryErrors(t *testing.T) {
	if path, err := fontfind.WriteWindowsExporter(""); path != "" || !errors.Is(err, fs.ErrInvalid) {
		t.Fatalf("empty directory = %q, %v", path, err)
	}
	file := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(file, []byte("preserved"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{file, filepath.Join(file, "nested")} {
		path, err := fontfind.WriteWindowsExporter(dir)
		var pathErr *fs.PathError
		if path != "" || !errors.As(err, &pathErr) {
			t.Fatalf("directory failure = %q, %v", path, err)
		}
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "preserved" {
		t.Fatalf("parent file changed: %q, %v", data, err)
	}
}
