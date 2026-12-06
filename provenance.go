package fontfind

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
)

// Provider identifies how a resource was discovered, independently of its storage.
type Provider string

// Providers identify saved catalogs, best-effort directory lookup and embedded
// resources. Provider does not imply a known local path or verified metadata.
const (
	ProviderFontconfig  Provider = "fontconfig"
	ProviderMacOS       Provider = "macos-catalog"
	ProviderWindows     Provider = "windows-catalog"
	ProviderDirectory   Provider = "directory"
	ProviderGoogleFonts Provider = "google-fonts"
	ProviderFallback    Provider = "fallback"
	ProviderTest        Provider = "test"
)

// Source identifies the storage supplying a resource's bytes. A download cache
// may be local or virtual; LocalPath reports whether its backing path is known.
type Source string

// RegistrationScope records Windows registry membership, not byte storage.
// A file registered in both hives carries both bits. Zero means unspecified.
type RegistrationScope uint8

// Registration scopes can be combined when a Windows font is registered both
// system-wide and for the current user.
const (
	ScopeSystem RegistrationScope = 1 << iota
	ScopeUser
)

// Sources describe byte storage. SourceRemote requires explicit obtaining;
// SourcePrepared identifies generated static bytes before managed caching.
const (
	SourceLocalFile     Source = "local-file"
	SourceDownloadCache Source = "download-cache"
	SourceManagedCache  Source = "managed-cache"
	SourceRemote        Source = "remote"   // catalog location; no bytes downloaded
	SourcePrepared      Source = "prepared" // concrete bytes extracted/instanced from Origin
	SourceEmbedded      Source = "embedded"
	SourceFilesystem    Source = "filesystem" // opaque or virtual storage
)

// Provenance describes the selected resource, not the original search request.
// Zero fields mean unknown. Origin is the provider's selected file name or URL;
// it is a label, not evidence of a local backing file. Use LocalPath for that.
type Provenance struct {
	Provider Provider
	Source   Source
	Origin   string
	Scope    RegistrationScope
}

// Provenance returns a copy of the resource's origin information without I/O.
func (f *ScalableFont) Provenance() Provenance { return f.provenance }

// LocalPath returns the known absolute OS path supplying ReadFontData, if any.
// It performs no I/O. Symlinks are preserved, not resolved: use os.Stat and
// os.SameFile for identity checks. This is neither a snapshot nor a promise of
// permanent availability, including for downloaded cache files.
func (f *ScalableFont) LocalPath() (string, bool) { return f.localPath, f.localPath != "" }

// LocalPathFS is an optional capability for filesystems with known OS backing.
// LocalPath must return an absolute path for the same resource as Open(name),
// or ("", false). The mapping must remain valid for the filesystem's lifetime
// and must not read, probe, download or materialize files. Arbitrary fs.FS values,
// including bare os.DirFS values, do not imply this capability.
type LocalPathFS interface {
	fs.FS
	LocalPath(name string) (string, bool)
}

// SetFSWithProvenance binds a resource and its provider information together.
// It replaces all previous provenance. An omitted Source is derived from the
// filesystem's explicit capabilities; local paths are never derived from Origin.
func (f *ScalableFont) SetFSWithProvenance(fsys fs.FS, path string, provenance Provenance) {
	f.fileSystem, f.path = fsys, path
	f.provenance, f.localPath = provenance, ""
	f.match = MatchInfo{}
	if local, ok := fsys.(LocalPathFS); ok && fs.ValidPath(path) {
		if p, known := local.LocalPath(path); known && filepath.IsAbs(p) {
			f.localPath = p
		}
	}
	if f.provenance.Source == "" && fsys != nil {
		switch {
		case f.localPath != "":
			f.provenance.Source = SourceLocalFile
		default:
			f.provenance.Source = SourceFilesystem
			if _, ok := fsys.(embed.FS); ok {
				f.provenance.Source = SourceEmbedded
			}
		}
	}
}

// LocalDirFS is os.DirFS with explicit local-path provenance. Relative roots
// are anchored to the current directory at construction so later Chdir calls
// cannot separate the font's bytes from its recorded location. Root spelling,
// including symlinks and "..", is preserved. Like os.DirFS, it is not a sandbox.
// If the root cannot be anchored (or is empty), it returns an opaque os.DirFS.
func LocalDirFS(dir string) fs.FS {
	if dir == "" {
		return os.DirFS(dir)
	}
	root := dir
	if !filepath.IsAbs(root) {
		cwd, err := os.Getwd()
		if err != nil || filepath.VolumeName(root) != "" || os.IsPathSeparator(root[0]) {
			return os.DirFS(dir)
		}
		root = appendLocalPath(cwd, root)
	}
	return localDirFS{FS: os.DirFS(root), root: root}
}

type localDirFS struct {
	fs.FS
	root string
}

func (dir localDirFS) LocalPath(name string) (string, bool) {
	local, err := filepath.Localize(name)
	if err != nil {
		return "", false
	}
	return appendLocalPath(dir.root, local), true
}

func (dir localDirFS) ReadFile(name string) ([]byte, error) {
	return fs.ReadFile(dir.FS, name)
}

// Do not clean: resolving a symlink followed by ".." is an OS operation.
func appendLocalPath(root, name string) string {
	if os.IsPathSeparator(root[len(root)-1]) {
		return root + name
	}
	return root + string(filepath.Separator) + name
}
