package fontfind

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/npillmayer/fontfind/internal/fontcache"
)

// ErrInvalidCache identifies corrupt or conflicting managed cache entries.
var ErrInvalidCache = fontcache.ErrCorrupt

// CacheOptions chooses an explicit host directory or an application directory
// beneath os.UserCacheDir. Neither set means app key "fontfind". Directory and
// AppKey are exclusive. This cache is separate from the legacy Google cache.
type CacheOptions struct {
	Directory string
	AppKey    string
}

// Cache is a shareable host-backed store of immutable static font snapshots.
// Files are content-addressed, checked on reuse and never silently repaired.
// No expiry, eviction, catalog scanning or automatic download is performed.
// Its directory must support hard links and must not be concurrently renamed.
type Cache struct{ directory string }

// NewCache resolves configuration without creating directories or reading fonts.
// Relative directory paths are anchored without cleaning symlink/.. traversal.
func NewCache(options CacheOptions) (*Cache, error) {
	if options.Directory != "" && options.AppKey != "" {
		return nil, fmt.Errorf("%w: cache directory and app key are exclusive", ErrInvalidRequest)
	}
	dir := options.Directory
	if dir == "" {
		key := options.AppKey
		if key == "" {
			key = "fontfind"
		}
		if strings.TrimSpace(key) == "" || key == "." || key == ".." || strings.ContainsAny(key, "/\\:\x00\r\n<>\"|?*") {
			return nil, fmt.Errorf("%w: cache app key must be one directory name", ErrInvalidRequest)
		}
		base, err := os.UserCacheDir()
		if err != nil {
			return nil, err
		}
		dir = filepath.Join(base, key, "fonts", "managed-v1")
	}
	if strings.TrimSpace(dir) == "" || strings.ContainsRune(dir, 0) {
		return nil, fmt.Errorf("%w: cache directory required", ErrInvalidRequest)
	}
	if !filepath.IsAbs(dir) {
		if filepath.VolumeName(dir) != "" || os.IsPathSeparator(dir[0]) {
			return nil, fmt.Errorf("%w: invalid relative cache path", ErrInvalidRequest)
		}
		cwd, err := os.Getwd()
		if err != nil {
			return nil, err
		}
		dir = appendLocalPath(cwd, dir)
	}
	return &Cache{directory: dir}, nil
}

// Directory returns the configured absolute host directory, without IO.
func (c *Cache) Directory() string {
	if c == nil {
		return ""
	}
	return c.directory
}

// CacheResult includes a snapshot whose Source points at the managed file.
// Provider, Origin and match metadata are retained. The input snapshot/resource
// is unchanged. Hit means the same object already existed (including a race).
type CacheResult struct {
	Font *ObtainedFont
	Path string
	Hit  bool
}

// Store publishes an already obtained static font with mode 0600. It creates
// parents with 0700, stages/syncs/closes bytes, and uses an atomic no-replace hard
// link. Errors can leave a complete reusable object, but never a partial one;
// cleanup errors are reported. This is not a crash-durability guarantee.
func (c *Cache) Store(ctx context.Context, font *ObtainedFont) (CacheResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if c == nil || c.directory == "" || font == nil || font.Size() == 0 {
		return CacheResult{}, fmt.Errorf("%w: initialized cache and obtained font required", ErrInvalidRequest)
	}
	// Resolve parents before joining generated names; preserve symlink/.. paths.
	if err := ctx.Err(); err != nil {
		return CacheResult{}, err
	}
	if err := os.MkdirAll(c.directory, 0700); err != nil {
		return CacheResult{}, err
	}
	root, err := filepath.EvalSymlinks(c.directory)
	if err != nil {
		return CacheResult{}, err
	}
	path, hit, err := fontcache.Store(ctx, root, font.data)
	if err != nil {
		return CacheResult{}, err
	}
	source := font.source
	provenance, match := source.Provenance(), source.Match()
	prepared := provenance.Source == SourcePrepared
	provenance.Source = SourceManagedCache
	if provenance.Provider == ProviderGoogleFonts && !prepared {
		provenance.Source = SourceDownloadCache
	}
	source.SetFSWithProvenance(LocalDirFS(filepath.Dir(path)), filepath.Base(path), provenance)
	source.SetMatch(match)
	return CacheResult{Font: &ObtainedFont{source: source, data: font.data}, Path: path, Hit: hit}, nil
}

// Obtain reads/validates through the source's retained filesystem, then caches
// the snapshot. It never uses LocalPath/Origin to bypass that filesystem.
func (c *Cache) Obtain(ctx context.Context, source ScalableFont) (CacheResult, error) {
	if c.Directory() == "" {
		return CacheResult{}, fmt.Errorf("%w: initialized cache required", ErrInvalidRequest)
	}
	font, err := Obtain(ctx, source)
	if err != nil {
		return CacheResult{}, err
	}
	return c.Store(ctx, font)
}
