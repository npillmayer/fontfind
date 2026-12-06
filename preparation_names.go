package fontfind

import "encoding/binary"

// Name ID 6 is an ASCII PostScript identifier even when stored as UTF-16BE.
// Read it directly so an unrelated maxp/glyf/parser failure cannot erase the
// identity needed to report an enabled catalog face's preparation error.
// Conflicting or malformed identity records are unknown, never guessed.
func readPostScriptName(data []byte) string {
	if len(data) < 6 {
		return ""
	}
	u16 := binary.BigEndian.Uint16
	format, count, storage := u16(data[:2]), int(u16(data[2:4])), int(u16(data[4:6]))
	end := 6 + 12*count
	if format > 1 || end > len(data) {
		return ""
	}
	if format == 1 {
		if end+2 > len(data) {
			return ""
		}
		end += 2 + 4*int(u16(data[end:end+2]))
	}
	if end > storage || storage > len(data) {
		return ""
	}
	name := ""
	for i := 0; i < count; i++ {
		r := data[6+12*i : 18+12*i]
		if u16(r[6:8]) != 6 {
			continue
		}
		length, offset := int(u16(r[8:10])), storage+int(u16(r[10:12]))
		if offset+length > len(data) {
			return ""
		}
		value := data[offset : offset+length]
		platform, encoding := u16(r[:2]), u16(r[2:4])
		switch {
		case platform == 0 && encoding <= 6, platform == 3 && (encoding == 0 || encoding == 1 || encoding == 10):
			if length%2 != 0 || length > 126 {
				return ""
			}
			ascii := make([]byte, length/2)
			for j := range ascii {
				if value[2*j] != 0 {
					return ""
				}
				ascii[j] = value[2*j+1]
			}
			value = ascii
		case platform == 1 && encoding == 0:
		default:
			return ""
		}
		if len(value) == 0 || len(value) > 63 {
			return ""
		}
		for _, c := range value {
			if c < 33 || c > 126 {
				return ""
			}
			switch c {
			case '[', ']', '(', ')', '{', '}', '<', '>', '/', '%':
				return ""
			}
		}
		if name != "" && name != string(value) {
			return ""
		}
		name = string(value)
	}
	return name
}
