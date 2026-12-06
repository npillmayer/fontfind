// Package fontcache stores immutable font objects and download references.
// It knows nothing about matching or font validation; callers validate bytes.
//
// Store publishes an object under its digest, and Remember publishes a separate
// identity reference after the object exists. Lookup verifies both. Identical
// concurrent publications reuse a winner; conflicts remain ErrCorrupt. Callers
// supply stable host roots and contexts and retain responsibility for lifecycle.
package fontcache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrCorrupt identifies malformed, conflicting or altered cache data.
var ErrCorrupt = errors.New("invalid managed font cache")

// MaxFontBytes also bounds reads of existing objects, not just downloads.
const MaxFontBytes = 64 << 20

// Digest returns the lowercase hexadecimal SHA-256 digest of all supplied bytes.
func Digest(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

// Read rejects final symlinks/non-regular files and limits allocation. Callers
// own their cache directory and must not concurrently replace its parents.
func Read(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: non-regular file %q", ErrCorrupt, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(f, limit+1))
	err = errors.Join(readErr, f.Close())
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: oversized file %q", ErrCorrupt, path)
	}
	return data, nil
}

func objectPath(root, digest string) (string, error) {
	b, err := hex.DecodeString(digest)
	if err != nil || len(b) != sha256.Size || strings.ToLower(digest) != digest {
		return "", fmt.Errorf("%w: invalid object digest", ErrCorrupt)
	}
	return filepath.Join(root, "objects", digest[:2], digest+".sfnt"), nil
}

// Object reads and verifies a content-addressed object, returning owned bytes
// and its host path. Missing files retain fs.ErrNotExist; altered data is ErrCorrupt.
func Object(root, digest string) ([]byte, string, error) {
	path, err := objectPath(root, digest)
	if err != nil {
		return nil, "", err
	}
	data, err := Read(path, MaxFontBytes)
	if err != nil {
		return nil, "", err
	}
	if Digest(data) != digest {
		return nil, "", fmt.Errorf("%w: digest mismatch for %q", ErrCorrupt, path)
	}
	return data, path, nil
}

// Store publishes bytes under their digest without overwriting existing files.
// The bool reports reuse of identical bytes, including concurrent publication.
// It limits size but does not validate font support. Callers must supply a
// non-nil context and keep data and the root directory stable during the call.
func Store(ctx context.Context, root string, data []byte) (string, bool, error) {
	if len(data) > MaxFontBytes {
		return "", false, fmt.Errorf("%w: font exceeds %d bytes", ErrCorrupt, MaxFontBytes)
	}
	path, _ := objectPath(root, Digest(data))
	hit, err := publish(ctx, path, data)
	return path, hit, err
}

// References contain only an object digest. Identity includes the selected
// provider URL/version; hashing it avoids unsafe filenames and credential leaks.
func referencePath(root, identity string) string {
	return filepath.Join(root, "references", Digest([]byte(identity))+".ref")
}

// Lookup resolves an opaque identity and verifies its object. An absent reference
// retains fs.ErrNotExist; a reference whose object is absent returns ErrCorrupt.
func Lookup(root, identity string) ([]byte, string, error) {
	ref, err := Read(referencePath(root, identity), 128)
	if err != nil {
		return nil, "", err
	}
	data, path, err := Object(root, string(ref))
	if errors.Is(err, fs.ErrNotExist) {
		err = fmt.Errorf("%w: referenced object missing: %v", ErrCorrupt, err)
	}
	return data, path, err
}

// Remember publishes an identity-to-digest reference. Call Store first with the
// same bytes; Remember does not verify that its target object exists. Existing
// identical references are reused and conflicting references return ErrCorrupt.
func Remember(ctx context.Context, root, identity string, data []byte) error {
	_, err := publish(ctx, referencePath(root, identity), []byte(Digest(data)))
	return err
}

// publish never overwrites an existing object/reference. Competing identical
// writers reuse the winner; conflicting or corrupt entries remain errors.
func publish(ctx context.Context, path string, data []byte) (hit bool, err error) {
	return publishWith(ctx, path, data, diskOps())
}

type stagedFile interface {
	io.Writer
	Sync() error
	Close() error
	Name() string
}
type operations struct {
	create func(string, string) (stagedFile, error)
	link   func(string, string) error
	remove func(string) error
}

func diskOps() operations {
	return operations{create: func(dir, pattern string) (stagedFile, error) { return os.CreateTemp(dir, pattern) }, link: os.Link, remove: os.Remove}
}

func publishWith(ctx context.Context, path string, data []byte, ops operations) (hit bool, err error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	check := func() error {
		got, err := Read(path, int64(len(data)))
		if err != nil {
			return err
		}
		if !bytes.Equal(got, data) {
			return fmt.Errorf("%w: conflicting entry %q", ErrCorrupt, path)
		}
		return ctx.Err()
	}
	if err := check(); err == nil {
		return true, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return false, err
	}
	f, err := ops.create(filepath.Dir(path), ".fontfind-cache-*.tmp")
	if err != nil {
		return false, err
	}
	closed := false
	defer func() {
		if !closed {
			err = errors.Join(err, f.Close())
		}
		err = errors.Join(err, ops.remove(f.Name()))
	}()
	n, err := f.Write(data)
	if err == nil && n != len(data) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return false, err
	}
	if err := f.Sync(); err != nil {
		return false, err
	}
	closed = true
	if err := f.Close(); err != nil {
		return false, err
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := ops.link(f.Name(), path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return true, check()
		}
		return false, err
	}
	return false, nil
}
