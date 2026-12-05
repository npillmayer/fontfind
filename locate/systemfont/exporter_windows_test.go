//go:build windows_exporter

package systemfont

import (
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/npillmayer/fontfind"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gobolditalic"
	"golang.org/x/image/font/gofont/goitalic"
	"golang.org/x/image/font/gofont/goregular"
)

// Windows-only: real WPF metadata from valid, controlled font files. Portable
// reader tests never start a process. This test needs no Pester or font install.
func TestWindowsPowerShellExporter(t *testing.T) {
	shell, err := exec.LookPath("powershell.exe")
	if err != nil {
		t.Fatal("Windows exporter tests require Windows PowerShell:", err)
	}
	dir := t.TempDir()
	files := map[string][]byte{"Regular.ttf": goregular.TTF, "Bold.ttf": gobold.TTF, "Italic.ttf": goitalic.TTF, "BoldItalic.ttf": gobolditalic.TTF}
	files["Collection.ttc"] = collectionFixture(goregular.TTF, goitalic.TTF)
	variable := metadataFont(4, 400, 0)
	copy(variable[12:], "fvar")
	files["VariableHeader.ttf"] = variable
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	// Exercise the distributed bundle, not scripts loaded from the checkout.
	// Only the test harness is copied; production files come from go:embed.
	exportDir := t.TempDir()
	if _, err := fontfind.WriteWindowsExporter(exportDir); err != nil {
		t.Fatal(err)
	}
	harness, err := os.ReadFile("../../scripts/test-windows-font-catalog.ps1")
	if err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(exportDir, "test-windows-font-catalog.ps1")
	if err := os.WriteFile(script, harness, 0600); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(dir, "exported.json")
	cmd := exec.Command(shell, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", script, "-FixtureDir", dir, "-OutputPath", output)
	cmd.Dir = dir
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("PowerShell exporter: %v\n%s", err, log)
	} else {
		t.Log(string(log))
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	entries, err := parseWindowsCatalog(data)
	if err != nil || len(entries) < 4 {
		t.Fatalf("actual exporter JSON: %d entries, %v", len(entries), err)
	}
	// Consume the actual export with ordinary system IO, not just a schema parser.
	config := t.TempDir()
	catalogDir := filepath.Join(config, "app", "windows")
	if err := os.MkdirAll(catalogDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(catalogDir, "fonts.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	r := fontfind.Request{Family: "Go", Weight: 700, Slant: fontfind.SlantItalic}
	f, err := FindStrict("app", &catalogOSIO{config: config})(nil, r)
	if err != nil || !f.Match().IsExact(r) {
		t.Fatalf("exported match: %+v, %v", f.Match(), err)
	}
	if b, err := f.ReadFontData(); err != nil || string(b) != string(gobolditalic.TTF) {
		t.Fatalf("exported bytes: %v", err)
	}
	if local, ok := f.LocalPath(); !ok || local != filepath.Join(dir, "BoldItalic.ttf") {
		t.Fatalf("exported local path: %q, %v", local, ok)
	}
}

func collectionFixture(fonts ...[]byte) []byte {
	data := make([]byte, 12+4*len(fonts))
	copy(data, "ttcf")
	binary.BigEndian.PutUint32(data[4:], 0x10000)
	binary.BigEndian.PutUint32(data[8:], uint32(len(fonts)))
	for i, font := range fonts {
		for len(data)%4 != 0 {
			data = append(data, 0)
		}
		base := len(data)
		binary.BigEndian.PutUint32(data[12+i*4:], uint32(base))
		f := append([]byte(nil), font...)
		count := int(binary.BigEndian.Uint16(f[4:]))
		for j := 0; j < count; j++ {
			record := 12 + j*16
			offset := binary.BigEndian.Uint32(f[record+8:])
			if string(f[record:record+4]) == "head" {
				// checkSumAdjustment is unused and zero in a collection.
				binary.BigEndian.PutUint32(f[int(offset)+8:], 0)
			}
			binary.BigEndian.PutUint32(f[record+8:], offset+uint32(base))
		}
		data = append(data, f...)
	}
	return data
}
