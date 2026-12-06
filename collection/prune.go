package collection

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/npillmayer/fontfind/internal/fontcache"
)

// Project fonts obtained without a cache can exceed the cache's size limit.
// Verify the entire file with bounded memory before considering it for pruning.
// As with publication, callers must not concurrently mutate the project.
func projectFontDigest(ctx context.Context, path string) (digest string, err error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: non-regular project font %q", fontcache.ErrCorrupt, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	return streamDigest(ctx, f)
}

func streamDigest(ctx context.Context, reader io.Reader) (string, error) {
	h := sha256.New()
	var buffer [32 * 1024]byte
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := reader.Read(buffer[:])
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if n > 0 {
			_, _ = h.Write(buffer[:n]) // SHA-256 writes cannot fail.
		}
		if err == io.EOF {
			return hex.EncodeToString(h.Sum(nil)), nil
		}
		if err != nil {
			return "", err
		}
	}
}
