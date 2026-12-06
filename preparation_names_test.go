package fontfind

import (
	"encoding/binary"
	"strings"
	"testing"
)

func identityNameTable(name string) []byte {
	// Macintosh Roman and Windows Unicode ID 6 records referring to the same
	// ASCII PostScript identity; no other font tables are needed for this read.
	data := make([]byte, 30+3*len(name))
	put := binary.BigEndian.PutUint16
	put(data[2:4], 2)
	put(data[4:6], 30)
	put(data[6:8], 1)
	put(data[12:14], 6)
	put(data[14:16], uint16(len(name)))
	put(data[18:20], 3)
	put(data[20:22], 1)
	put(data[22:24], 0x409)
	put(data[24:26], 6)
	put(data[26:28], uint16(2*len(name)))
	put(data[28:30], uint16(len(name)))
	copy(data[30:], name)
	for i, c := range []byte(name) {
		data[30+len(name)+2*i+1] = c
	}
	return data
}

func TestPostScriptIdentityRecords(t *testing.T) {
	for _, name := range []string{"FixtureFirst", "Go-Regular", strings.Repeat("a", 63)} {
		data := identityNameTable(name)
		if got := readPostScriptName(data); got != name {
			t.Fatalf("identity %q: %q", name, got)
		}
		// Format 1 has a language-tag count before string storage.
		v1 := append(append(append([]byte{}, data[:30]...), 0, 0), data[30:]...)
		binary.BigEndian.PutUint16(v1[:2], 1)
		binary.BigEndian.PutUint16(v1[4:6], 32)
		if got := readPostScriptName(v1); got != name {
			t.Fatalf("format 1: %q", got)
		}
		// Platform 0 uses Unicode, too.
		binary.BigEndian.PutUint16(data[18:20], 0)
		if got := readPostScriptName(data); got != name {
			t.Fatalf("Unicode platform: %q", got)
		}
	}
	for _, name := range []string{"", strings.Repeat("a", 64), "Bad Name", "Bad/Name", "Bad%Name", "Bad(Name)", "NonASCIIé"} {
		if got := readPostScriptName(identityNameTable(name)); got != "" {
			t.Fatalf("invalid identifier accepted: %q", got)
		}
	}
	for _, tc := range []struct {
		name   string
		change func([]byte) []byte
	}{
		{"short header", func(b []byte) []byte { return b[:5] }},
		{"short records", func(b []byte) []byte { return b[:29] }},
		{"storage overlap", func(b []byte) []byte { binary.BigEndian.PutUint16(b[4:6], 6); return b }},
		{"storage outside", func(b []byte) []byte { binary.BigEndian.PutUint16(b[4:6], 65535); return b }},
		{"offset outside", func(b []byte) []byte { binary.BigEndian.PutUint16(b[28:30], 65535); return b }},
		{"length outside", func(b []byte) []byte { binary.BigEndian.PutUint16(b[26:28], 65535); return b }},
		{"odd Unicode", func(b []byte) []byte { binary.BigEndian.PutUint16(b[26:28], 3); return b }},
		{"non-ASCII Unicode", func(b []byte) []byte { b[30+len("FixtureFirst")] = 1; return b }},
		{"conflicting identities", func(b []byte) []byte { b[len(b)-1] = 'Z'; return b }},
		{"unsupported encoding", func(b []byte) []byte { binary.BigEndian.PutUint16(b[20:22], 7); return b }},
		{"unknown format", func(b []byte) []byte { binary.BigEndian.PutUint16(b[:2], 2); return b }},
		{"truncated lang tags", func(b []byte) []byte { binary.BigEndian.PutUint16(b[:2], 1); return b }},
		{"missing ID 6", func(b []byte) []byte {
			binary.BigEndian.PutUint16(b[12:14], 1)
			binary.BigEndian.PutUint16(b[24:26], 1)
			return b
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := readPostScriptName(tc.change(identityNameTable("FixtureFirst"))); got != "" {
				t.Fatal("malformed identity accepted", got)
			}
		})
	}
}

func FuzzPostScriptIdentity(f *testing.F) {
	f.Add(identityNameTable("FixtureFirst"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		name := readPostScriptName(data)
		if len(name) > 63 {
			t.Fatal("oversized identity", name)
		}
		for _, c := range []byte(name) {
			if c < 33 || c > 126 || strings.ContainsRune("[](){}<>/%", rune(c)) {
				t.Fatal("invalid identity", name)
			}
		}
	})
}
