package fontfind

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"golang.org/x/image/font/sfnt"
)

// ObtainedFont retains the bytes of one ordinary static SFNT font. Use Obtain
// or Prepare to construct it. Its byte snapshot is independent of later source
// changes. Source describes the original resource after Obtain, the concrete
// output after Prepare, or the managed file after Cache.Store. Reading that
// resource again can observe changed bytes; use Bytes for the retained snapshot.
// Methods may be called concurrently. Copying an ObtainedFont shares only its
// immutable snapshot; Bytes returns a separate copy for the caller to own.
type ObtainedFont struct {
	source ScalableFont
	data   []byte
}

// Obtain reads the selected resource once through its retained filesystem and
// snapshots its bytes. It never reopens LocalPath or Origin, searches for an
// alternative, downloads a font, or invokes an external helper.
//
// The snapshot must be a standalone static TrueType or OpenType/CFF font that
// x/image/sfnt can parse. Collections, variation tables, CFF2 and other containers
// are unsupported, regardless of filename or catalog claims. Invalid SFNT
// directories and parser failures wrap ErrInvalidFont; unsupported formats wrap
// ErrUnsupported. This checks structure and parser support, not every glyph,
// rendering behavior or the catalog's family/weight/slant claims.
//
// Matching confidence and source metadata are not revised. Errors retain IO and
// cancellation causes and return no font. Cancellation is checked between the
// synchronous read and validation operations; nil ctx is allowed.
func Obtain(ctx context.Context, source ScalableFont) (*ObtainedFont, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	fail := func(err error) (*ObtainedFont, error) {
		return nil, &LookupError{Provider: source.Provenance().Provider, Op: "obtain", Path: source.Path(), Err: err}
	}
	if err := ctx.Err(); err != nil {
		return fail(err)
	}
	if source.Path() == "" {
		return fail(fmt.Errorf("%w: a selected resource is required", ErrInvalidRequest))
	}
	data, err := source.ReadFontData()
	if err = errors.Join(err, ctx.Err()); err != nil {
		return fail(err)
	}
	// Retain the same owned bytes we validate, even for an injected filesystem
	// whose ReadFile implementation returns a shared buffer.
	data = bytes.Clone(data)
	if err := errors.Join(validateStaticFont(data), ctx.Err()); err != nil {
		return fail(err)
	}
	return &ObtainedFont{source: source, data: data}, nil
}

// Source returns the resource associated with the snapshot. For ordinary Obtain
// this is the original resource; Prepare and Cache.Store bind their concrete
// output instead. Reading a file-backed resource again can observe changed bytes.
// Use Bytes for the retained snapshot.
func (f *ObtainedFont) Source() ScalableFont {
	if f == nil {
		return ScalableFont{}
	}
	return f.source
}

// Bytes returns a caller-owned copy of the retained bytes, without IO.
func (f *ObtainedFont) Bytes() []byte {
	if f == nil {
		return nil
	}
	return bytes.Clone(f.data)
}

// Size returns the byte count of the retained snapshot, without IO.
func (f *ObtainedFont) Size() int {
	if f == nil {
		return 0
	}
	return len(f.data)
}

func validateStaticFont(data []byte) error {
	if len(data) < 4 {
		return fmt.Errorf("%w: truncated SFNT header", ErrInvalidFont)
	}
	switch string(data[:4]) {
	case "ttcf":
		return fmt.Errorf("%w: font collection requires face extraction", ErrUnsupported)
	case "\x00\x01\x00\x00", "OTTO", "true":
	default:
		return fmt.Errorf("%w: expected a standalone TrueType or OpenType/CFF font", ErrUnsupported)
	}
	if len(data) < 12 {
		return fmt.Errorf("%w: truncated SFNT header", ErrInvalidFont)
	}
	count := int(binary.BigEndian.Uint16(data[4:6]))
	directoryEnd := uint64(12 + count*16)
	if count == 0 || directoryEnd > uint64(len(data)) {
		return fmt.Errorf("%w: invalid SFNT directory", ErrInvalidFont)
	}
	type extent struct{ start, end uint64 }
	var extents []extent
	seen := make(map[string]bool, count)
	for i := 12; i < int(directoryEnd); i += 16 {
		tag := string(data[i : i+4])
		if seen[tag] {
			return fmt.Errorf("%w: duplicate table %q", ErrInvalidFont, tag)
		}
		seen[tag] = true
		switch tag {
		case "fvar", "gvar", "avar", "HVAR", "VVAR", "MVAR", "cvar":
			return fmt.Errorf("%w: variation table %q requires instancing", ErrUnsupported, tag)
		case "CFF2":
			return fmt.Errorf("%w: CFF2 outlines", ErrUnsupported)
		}
		offset := uint64(binary.BigEndian.Uint32(data[i+8 : i+12]))
		length := uint64(binary.BigEndian.Uint32(data[i+12 : i+16]))
		if offset+length > uint64(len(data)) || (length > 0 && offset < directoryEnd) {
			return fmt.Errorf("%w: table %q is out of bounds", ErrInvalidFont, tag)
		}
		if length > 0 {
			extents = append(extents, extent{offset, offset + length})
		}
	}
	slices.SortFunc(extents, func(a, b extent) int {
		if a.start < b.start {
			return -1
		}
		if a.start > b.start {
			return 1
		}
		return 0
	})
	for i := 1; i < len(extents); i++ {
		if extents[i].start < extents[i-1].end {
			return fmt.Errorf("%w: overlapping SFNT tables", ErrInvalidFont)
		}
	}
	if _, err := sfnt.Parse(data); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidFont, err)
	}
	return nil
}
