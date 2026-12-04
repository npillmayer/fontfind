package systemfont

import (
	"encoding/binary"
	"fmt"

	"github.com/npillmayer/fontfind"
)

// Read the SFNT directory and OS/2 fields needed for selection. x/image/sfnt
// does not expose usWeightClass or fsSelection. This does not validate outlines
// or reinterpret names from font bytes.
// https://learn.microsoft.com/en-us/typography/opentype/spec/os2#fsselection
func fontAttributes(data []byte) (a fontfind.Attributes, err error) {
	if len(data) < 4 {
		return a, fmt.Errorf("%w: truncated SFNT header", fontfind.ErrInvalidFont)
	}
	switch string(data[:4]) {
	case "ttcf":
		return a, fmt.Errorf("%w: font collection", fontfind.ErrUnsupported)
	case "\x00\x01\x00\x00", "OTTO", "true":
	default:
		return a, fmt.Errorf("%w: non-SFNT font format", fontfind.ErrUnsupported)
	}
	if len(data) < 12 {
		return a, fmt.Errorf("%w: truncated SFNT directory", fontfind.ErrInvalidFont)
	}
	u16, u32 := binary.BigEndian.Uint16, binary.BigEndian.Uint32
	count := int(u16(data[4:6]))
	end := 12 + count*16
	if end > len(data) {
		return a, fmt.Errorf("%w: truncated table records", fontfind.ErrInvalidFont)
	}
	var os2 []byte
	found := false
	for i := 12; i < end; i += 16 {
		tag := string(data[i : i+4])
		if tag == "fvar" {
			return a, fmt.Errorf("%w: variable font axes are not selected", fontfind.ErrUnsupported)
		}
		if tag != "OS/2" {
			continue
		}
		if found {
			return a, fmt.Errorf("%w: duplicate OS/2 tables", fontfind.ErrInvalidFont)
		}
		found = true
		offset, length := uint64(u32(data[i+8:i+12])), uint64(u32(data[i+12:i+16]))
		if offset < uint64(end) || offset+length > uint64(len(data)) {
			return a, fmt.Errorf("%w: invalid OS/2 bounds", fontfind.ErrInvalidFont)
		}
		os2 = data[offset : offset+length]
	}
	if !found {
		return a, fmt.Errorf("%w: absent OS/2 metadata", fontfind.ErrUnverified)
	}
	if len(os2) < 2 {
		return a, fmt.Errorf("%w: truncated OS/2 version", fontfind.ErrInvalidFont)
	}
	version := u16(os2[:2])
	if version > 5 {
		return a, fmt.Errorf("%w: OS/2 version %d", fontfind.ErrUnsupported, version)
	}
	// Legacy Apple version-0 tables may end at usLastCharIndex (68 bytes).
	minimum := [...]int{68, 86, 96, 96, 96, 100}
	if len(os2) < minimum[version] {
		return a, fmt.Errorf("%w: truncated OS/2 version %d", fontfind.ErrInvalidFont, version)
	}
	weight := u16(os2[4:6])
	if weight >= 1 && weight <= 1000 {
		a.Weight = float64(weight)
	}
	flags := u16(os2[62:64])
	italic := flags&1 != 0
	oblique := version >= 4 && flags&(1<<9) != 0
	switch {
	case oblique:
		a.Slant = fontfind.SlantOblique
	case italic && version >= 4:
		a.Slant = fontfind.SlantItalic
	case !italic:
		a.Slant = fontfind.SlantUpright
	}
	// Before v4, ITALIC also meant oblique. Do not invent that distinction.
	// REGULAR contradicting italic/oblique/bold cannot establish a slant either.
	if flags&(1<<6) != 0 && (italic || oblique || flags&(1<<5) != 0) {
		a.Slant = fontfind.SlantUnknown
	}
	if a.Weight == 0 || a.Slant == fontfind.SlantUnknown {
		return a, fmt.Errorf("%w: missing weight or indeterminate slant", fontfind.ErrUnverified)
	}
	return a, nil
}
