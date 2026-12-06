package fontfind

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"

	"github.com/npillmayer/fontfind/internal/fontcache"
	"golang.org/x/image/font/sfnt"
)

// Axis describes user-space coordinates from fvar, without choosing an instance.
type Axis struct {
	Tag     string  `json:"tag"`
	Min     float64 `json:"min"`
	Default float64 `json:"default"`
	Max     float64 `json:"max"`
}

// FaceInfo describes one targeted file face. Actual comes from its font tables,
// not catalog claims. Unknown attributes stay zero-valued. Inspection does not
// certify renderer support or change the source's catalog/strict match metadata.
type FaceInfo struct {
	Index  int        `json:"index"`
	Actual Attributes `json:"actual"`
	// Families includes available typographic and legacy family names.
	Families []string `json:"families,omitempty"`
	// PostScriptName is a unique, valid name ID 6 read independently of outline
	// parsing. Empty means absent, malformed, conflicting or unsupported encoding.
	PostScriptName string `json:"postscript_name,omitempty"`
	Outline        string `json:"outline"`
	Axes           []Axis `json:"axes,omitempty"`
	// PreparationError reports unsupported/malformed outlines for this face,
	// without preventing inspection of other faces in the same container.
	PreparationError error `json:"-"`
}

// FontInspection concerns one explicitly supplied file; it never scans folders.
type FontInspection struct {
	Collection   bool       `json:"collection"`
	Faces        []FaceInfo `json:"faces"`
	SourceDigest string     `json:"source_digest"`
}

// InspectFont reads through the retained filesystem once and inspects face
// directories and variation axes in Go. No helpers, downloads or cache writes
// occur. A later Prepare rereads the source and revalidates the chosen face.
func InspectFont(ctx context.Context, source ScalableFont) (FontInspection, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	data, err := preparationBytes(ctx, source)
	if err != nil {
		return FontInspection{}, err
	}
	container, err := parseContainer(data)
	if err != nil {
		return FontInspection{}, err
	}
	info := FontInspection{Collection: container.collection, SourceDigest: fontcache.Digest(data)}
	for i := range container.offsets {
		if err := ctx.Err(); err != nil {
			return FontInspection{}, err
		}
		face, err := container.face(i)
		if err != nil {
			return FontInspection{}, err
		}
		meta, err := describeFace(face, i)
		if err != nil {
			return FontInspection{}, err
		}
		meta.PreparationError = preparationSupport(face, meta)
		info.Faces = append(info.Faces, meta)
	}
	return info, ctx.Err()
}

func preparationBytes(ctx context.Context, source ScalableFont) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if source.Path() == "" {
		return nil, fmt.Errorf("%w: a source resource is required", ErrInvalidRequest)
	}
	data, err := source.ReadFontData()
	if err := errors.Join(err, ctx.Err()); err != nil {
		return nil, err
	}
	if len(data) > fontcache.MaxFontBytes {
		return nil, fmt.Errorf("%w: preparation input exceeds %d bytes", ErrUnsupported, fontcache.MaxFontBytes)
	}
	return bytes.Clone(data), nil
}

type tableRange struct {
	tag        string
	start, end uint64
}
type fontContainer struct {
	data       []byte
	offsets    []uint64
	protected  []tableRange
	collection bool
}

func parseContainer(data []byte) (fontContainer, error) {
	c := fontContainer{data: data}
	bad := func() (fontContainer, error) {
		return c, fmt.Errorf("%w: invalid collection/SFNT header", ErrInvalidFont)
	}
	if len(data) < 4 {
		return bad()
	}
	if string(data[:4]) != "ttcf" {
		c.offsets = []uint64{0}
		if _, _, err := c.directory(0); err != nil {
			return c, err
		}
		return c, nil
	}
	c.collection = true
	if len(data) < 12 {
		return bad()
	}
	u32 := binary.BigEndian.Uint32
	version := u32(data[4:8])
	n := uint64(u32(data[8:12]))
	headerEnd := uint64(12) + 4*n
	if version == 0x20000 {
		headerEnd += 12
	} else if version != 0x10000 {
		return c, fmt.Errorf("%w: collection version", ErrUnsupported)
	}
	if n == 0 || headerEnd > uint64(len(data)) {
		return bad()
	}
	if n > 4096 {
		return c, fmt.Errorf("%w: preparation supports at most 4096 collection faces", ErrUnsupported)
	}
	c.protected = append(c.protected, tableRange{start: 0, end: headerEnd})
	for i := uint64(0); i < n; i++ {
		offset := uint64(u32(data[12+4*i : 16+4*i]))
		if offset < headerEnd || offset%4 != 0 {
			return bad()
		}
		_, end, err := c.directory(offset)
		if err != nil {
			return c, err
		}
		c.offsets = append(c.offsets, offset)
		c.protected = append(c.protected, tableRange{start: offset, end: end})
	}
	if version == 0x20000 {
		i := 12 + 4*n
		tag, length, offset := u32(data[i:i+4]), uint64(u32(data[i+4:i+8])), uint64(u32(data[i+8:i+12]))
		if tag != 0 || length != 0 || offset != 0 {
			if tag != 0x44534947 || offset+length > uint64(len(data)) {
				return bad()
			}
			c.protected = append(c.protected, tableRange{start: offset, end: offset + length})
		}
	}
	slices.SortFunc(c.protected, func(a, b tableRange) int {
		if a.start < b.start {
			return -1
		}
		if a.start > b.start {
			return 1
		}
		return 0
	})
	for i := 1; i < len(c.protected); i++ {
		if c.protected[i].start < c.protected[i-1].end {
			return bad()
		}
	}
	return c, nil
}

func (c fontContainer) directory(offset uint64) ([]tableRange, uint64, error) {
	bad := func() ([]tableRange, uint64, error) {
		return nil, 0, fmt.Errorf("%w: invalid SFNT directory", ErrInvalidFont)
	}
	if offset+12 > uint64(len(c.data)) {
		return bad()
	}
	switch string(c.data[offset : offset+4]) {
	case "\x00\x01\x00\x00", "OTTO", "true":
	default:
		return nil, 0, fmt.Errorf("%w: non-SFNT font format", ErrUnsupported)
	}
	n := uint64(binary.BigEndian.Uint16(c.data[offset+4 : offset+6]))
	end := offset + 12 + 16*n
	if n == 0 || end > uint64(len(c.data)) {
		return bad()
	}
	if n > 4095 {
		return nil, 0, fmt.Errorf("%w: too many SFNT tables", ErrUnsupported)
	}
	var tables []tableRange
	seen := map[string]bool{}
	for i := offset + 12; i < end; i += 16 {
		tag := string(c.data[i : i+4])
		start := uint64(binary.BigEndian.Uint32(c.data[i+8 : i+12]))
		length := uint64(binary.BigEndian.Uint32(c.data[i+12 : i+16]))
		if seen[tag] || start+length > uint64(len(c.data)) || (length > 0 && (start%4 != 0 || start < end && start+length > offset)) {
			return bad()
		}
		seen[tag] = true
		tables = append(tables, tableRange{tag, start, start + length})
	}
	return tables, end, nil
}

// face rewrites absolute collection offsets into a standalone SFNT, preserving
// all selected tables except invalidated signatures. Shared tables across faces
// are allowed; overlapping tables within one face are not.
func (c fontContainer) face(index int) ([]byte, error) {
	tables, _, err := c.directory(c.offsets[index])
	if err != nil {
		return nil, err
	}
	var extents []tableRange
	for _, table := range tables {
		if table.end == table.start {
			continue
		}
		i, _ := slices.BinarySearchFunc(c.protected, table.start, func(region tableRange, start uint64) int {
			if region.end <= start {
				return -1
			}
			return 1
		})
		if i < len(c.protected) && table.end > c.protected[i].start {
			return nil, fmt.Errorf("%w: table overlaps collection directory/signature", ErrInvalidFont)
		}
		extents = append(extents, table)
	}
	slices.SortFunc(extents, func(a, b tableRange) int {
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
			return nil, fmt.Errorf("%w: overlapping font tables", ErrInvalidFont)
		}
	}
	if !c.collection {
		return bytes.Clone(c.data), nil
	}
	tables = slices.DeleteFunc(tables, func(t tableRange) bool { return t.tag == "DSIG" })
	slices.SortFunc(tables, func(a, b tableRange) int { return bytes.Compare([]byte(a.tag), []byte(b.tag)) })
	n := len(tables)
	if n > 4095 {
		return nil, fmt.Errorf("%w: too many tables for a standalone SFNT directory", ErrUnsupported)
	}
	data := make([]byte, 12+16*n)
	copy(data, c.data[c.offsets[index]:c.offsets[index]+4])
	put16 := binary.BigEndian.PutUint16
	put32 := binary.BigEndian.PutUint32
	put16(data[4:6], uint16(n))
	power, selector := 1, 0
	for power*2 <= n {
		power *= 2
		selector++
	}
	put16(data[6:8], uint16(power*16))
	put16(data[8:10], uint16(selector))
	put16(data[10:12], uint16(n*16-power*16))
	head := -1
	for i, table := range tables {
		start := len(data)
		data = append(data, c.data[table.start:table.end]...)
		length := len(data) - start
		if table.tag == "head" {
			if length < 12 {
				return nil, fmt.Errorf("%w: truncated head", ErrInvalidFont)
			}
			head = start
			clear(data[start+8 : start+12])
		}
		for len(data)%4 != 0 {
			data = append(data, 0)
		}
		if len(data) > fontcache.MaxFontBytes {
			return nil, fmt.Errorf("%w: extracted face too large", ErrUnsupported)
		}
		record := data[12+16*i : 28+16*i]
		copy(record, table.tag)
		put32(record[4:8], fontChecksum(data[start:]))
		put32(record[8:12], uint32(start))
		put32(record[12:16], uint32(length))
	}
	if head < 0 {
		return nil, fmt.Errorf("%w: missing head", ErrInvalidFont)
	}
	put32(data[head+8:head+12], 0xB1B0AFBA-fontChecksum(data))
	return data, nil
}

func fontChecksum(data []byte) uint32 {
	var sum uint32
	for i := 0; i < len(data); i += 4 {
		var word [4]byte
		copy(word[:], data[i:min(i+4, len(data))])
		sum += binary.BigEndian.Uint32(word[:])
	}
	return sum
}

func faceTables(data []byte) (map[string][]byte, error) {
	c := fontContainer{data: data}
	tables, _, err := c.directory(0)
	if err != nil {
		return nil, err
	}
	result := make(map[string][]byte, len(tables))
	for _, t := range tables {
		result[t.tag] = data[t.start:t.end]
	}
	return result, nil
}

func describeFace(data []byte, index int) (FaceInfo, error) {
	info := FaceInfo{Index: index, Outline: "unknown"}
	tables, err := faceTables(data)
	if err != nil {
		return info, err
	}
	info.PostScriptName = readPostScriptName(tables["name"])
	switch {
	case tables["CFF2"] != nil:
		info.Outline = "cff2"
	case tables["CFF "] != nil:
		info.Outline = "cff"
	case tables["glyf"] != nil:
		info.Outline = "truetype"
	}
	info.Axes, err = readAxes(tables["fvar"])
	if err != nil {
		return info, err
	}
	if font, err := sfnt.Parse(data); err == nil {
		info.Actual.Family, _ = font.Name(nil, sfnt.NameIDTypographicFamily)
		if info.Actual.Family == "" {
			info.Actual.Family, _ = font.Name(nil, sfnt.NameIDFamily)
		}
		for _, id := range []sfnt.NameID{sfnt.NameIDTypographicFamily, sfnt.NameIDFamily} {
			if name, err := font.Name(nil, id); err == nil && name != "" && !slices.Contains(info.Families, name) {
				info.Families = append(info.Families, name)
			}
		}
	}
	if os2 := tables["OS/2"]; len(os2) >= 64 {
		u16 := binary.BigEndian.Uint16
		version, weight, flags := u16(os2[:2]), u16(os2[4:6]), u16(os2[62:64])
		if weight >= 1 && weight <= 1000 {
			info.Actual.Weight = float64(weight)
		}
		if version <= 5 {
			italic, oblique := flags&1 != 0, version >= 4 && flags&(1<<9) != 0
			switch {
			case oblique:
				info.Actual.Slant = SlantOblique
			case italic && version >= 4:
				info.Actual.Slant = SlantItalic
			case !italic:
				info.Actual.Slant = SlantUpright
			}
			if flags&(1<<6) != 0 && (italic || oblique || flags&(1<<5) != 0) {
				info.Actual.Slant = SlantUnknown
			}
		}
	}
	return info, nil
}

func readAxes(data []byte) ([]Axis, error) {
	if data == nil {
		return nil, nil
	}
	bad := func() ([]Axis, error) { return nil, fmt.Errorf("%w: invalid fvar axes", ErrInvalidFont) }
	if len(data) < 16 {
		return bad()
	}
	u16 := binary.BigEndian.Uint16
	if u16(data[:2]) != 1 || u16(data[2:4]) != 0 {
		return nil, fmt.Errorf("%w: fvar version", ErrUnsupported)
	}
	offset, count, size, instances, instanceSize := int(u16(data[4:6])), int(u16(data[8:10])), int(u16(data[10:12])), int(u16(data[12:14])), int(u16(data[14:16]))
	end := uint64(offset) + uint64(count)*uint64(size) + uint64(instances)*uint64(instanceSize)
	if offset < 16 || count == 0 || size < 20 || instanceSize < 4+4*count || end > uint64(len(data)) {
		return bad()
	}
	fixed := func(p []byte) float64 { return float64(int32(binary.BigEndian.Uint32(p))) / 65536 }
	var axes []Axis
	seen := map[string]bool{}
	for i := 0; i < count; i++ {
		r := data[offset+i*size : offset+i*size+20]
		tag := string(r[:4])
		a := Axis{tag, fixed(r[4:8]), fixed(r[8:12]), fixed(r[12:16])}
		if !axisTag(tag) || seen[tag] || a.Min > a.Default || a.Default > a.Max {
			return bad()
		}
		seen[tag] = true
		axes = append(axes, a)
	}
	slices.SortFunc(axes, func(a, b Axis) int { return bytes.Compare([]byte(a.Tag), []byte(b.Tag)) })
	return axes, nil
}

func axisTag(tag string) bool {
	if len(tag) != 4 {
		return false
	}
	for _, c := range []byte(tag) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}
