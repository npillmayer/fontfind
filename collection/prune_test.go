package collection

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/npillmayer/fontfind/internal/fontcache"
)

type digestReaderFunc func([]byte) (int, error)

func (read digestReaderFunc) Read(p []byte) (int, error) { return read(p) }

func TestStreamDigestRequiresCompleteUncanceledRead(t *testing.T) {
	fault := errors.New("controlled digest read failure")
	for _, mode := range []string{"complete", "read failure", "cancel before", "cancel during"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancel before" {
				cancel()
			}
			calls := 0
			reader := digestReaderFunc(func(p []byte) (int, error) {
				calls++
				if calls != 1 || mode == "cancel before" {
					t.Fatal("unexpected read", calls)
				}
				n := copy(p, "font bytes")
				if mode == "read failure" {
					return n, fault
				}
				if mode == "cancel during" {
					cancel()
				}
				return n, io.EOF // EOF can arrive alongside the final bytes.
			})
			digest, err := streamDigest(ctx, reader)
			if mode == "complete" {
				if err != nil || digest != fontcache.Digest([]byte("font bytes")) {
					t.Fatal("final bytes were not included", digest, err)
				}
				return
			}
			want := error(context.Canceled)
			if mode == "read failure" {
				want = fault
			}
			if digest != "" || !errors.Is(err, want) {
				t.Fatal("incomplete/canceled read supplied a digest", digest, err)
			}
		})
	}
}
