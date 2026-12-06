package systemfont

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/npillmayer/fontfind"
)

type candidate struct {
	path        string
	attributes  fontfind.Attributes
	legacyStyle string
	problem     error
	scope       fontfind.RegistrationScope
	// Admission for the broader matcher, independently of missing attributes.
	// Strict selection continues to use problem and its existing rules.
	supportKnown bool
	// Retained only for the opt-in preparation adapter. Strict admission still
	// uses problem/supportKnown, including rejection of collections/variables.
	preparationIndex   *int
	preparationProblem error
	needsInspection    bool
	variableDesign     bool
	preparationCount   *int
	macTypefaceName    string // saved _name; preparation-only PostScript identity
}

type catalog struct {
	provider fontfind.Provider
	entries  []candidate
}

type systemService struct {
	loadOnce sync.Once
	catalog  catalog
	loadErr  error
	metadata sync.Map // path -> *fileMetadata; scoped to this locator
}

func failure(provider fontfind.Provider, op, path string, err error) error {
	return &fontfind.LookupError{Provider: provider, Op: op, Path: path, Err: err}
}

func readFile(fsys fs.FS, name string, host IO) ([]byte, error) {
	if readFS, ok := fsys.(fs.ReadFileFS); ok {
		return readFS.ReadFile(name)
	}
	file, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return host.ReadAll(file)
}

// A present fontconfig catalog is authoritative. Only absence permits trying
// macOS, then Windows; read/parse errors and misses never change providers.
func (s *systemService) load(appkey string, host IO) {
	s.loadOnce.Do(func() {
		if appkey == "" {
			s.loadErr = fmt.Errorf("%w: no catalog app key", fontfind.ErrNotFound)
			return
		}
		dir, err := host.UserConfigDir()
		if err != nil {
			s.loadErr = failure("", "config directory", appkey, err)
			return
		}
		fsys := host.DirFS(path.Join(dir, appkey))
		var missing []error
		for _, source := range []struct {
			provider fontfind.Provider
			file     string
			parse    func([]byte) ([]candidate, error)
		}{
			{fontfind.ProviderFontconfig, "fontconfig/fontlist.txt", parseFontconfig},
			{fontfind.ProviderMacOS, "macos/fonts.json", parseMacOS},
			{fontfind.ProviderWindows, "windows/fonts.json", parseWindowsCatalog},
		} {
			data, err := readFile(fsys, source.file, host)
			if errors.Is(err, fs.ErrNotExist) {
				missing = append(missing, failure(source.provider, "catalog", source.file, err))
				continue
			}
			s.catalog.provider = source.provider
			if err == nil {
				s.catalog.entries, err = source.parse(data)
			}
			if err != nil {
				s.loadErr = failure(source.provider, "catalog", source.file, err)
			}
			return
		}
		s.loadErr = errors.Join(append([]error{fontfind.ErrNotFound}, missing...)...)
	})
}

func collectionPath(file string) bool {
	ext := strings.ToLower(filepath.Ext(file))
	return ext == ".ttc" || ext == ".otc"
}
