// Package catalogjson decodes saved catalog JSON without silently overwriting
// object members. It is internal to the catalog readers.
package catalogjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// Unmarshal applies encoding/json's syntax, depth and type checks, then rejects
// repeated object members before the reader can use the decoded catalog. As with
// json.Unmarshal, callers must discard the result on error.
//
// Names are compared after JSON unescaping. Known struct fields also use the
// decoder's case-insensitive matching, including Unicode simple folding. Map
// keys and unknown fields remain case-sensitive. Identical repeated assignments
// are rejected too; separate array records are not object-member duplicates.
func Unmarshal(data []byte, target any) error {
	if err := json.Unmarshal(data, target); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber() // Ignored metadata can contain numbers outside float64.
	return uniqueMembers(decoder, reflect.TypeOf(target))
}

func uniqueMembers(decoder *json.Decoder, typ reflect.Type) error {
	for typ != nil && typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		seen := make(map[string]string)
		for decoder.More() {
			token, err := decoder.Token()
			if err != nil {
				return err
			}
			name := token.(string) // Syntax was validated by json.Unmarshal.
			identity, fieldType := objectMember(typ, name)
			if previous, exists := seen[identity]; exists {
				return fmt.Errorf("duplicate JSON field %q (already assigned as %q) at byte %d", name, previous, decoder.InputOffset())
			}
			seen[identity] = name
			if err := uniqueMembers(decoder, fieldType); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
	case json.Delim('['):
		var element reflect.Type
		if typ != nil && (typ.Kind() == reflect.Slice || typ.Kind() == reflect.Array) {
			element = typ.Elem()
		}
		for decoder.More() {
			if err := uniqueMembers(decoder, element); err != nil {
				return err
			}
		}
		_, err = decoder.Token()
	}
	return err
}

// Catalog schema structs have explicit fields, with no embedded-field promotion.
// Follow their JSON tags and encoding/json's exact-then-folded name lookup.
// Unknown objects (including RawMessage metadata) need only literal key checks.
func objectMember(typ reflect.Type, name string) (string, reflect.Type) {
	if typ == nil {
		return name, nil
	}
	if typ.Kind() == reflect.Map {
		return name, typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return name, nil
	}
	var foldedName string
	var foldedType reflect.Type
	for i := 0; i < typ.NumField(); i++ {
		field := typ.Field(i)
		if !field.IsExported() {
			continue
		}
		key, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if key == "-" {
			continue
		}
		if key == "" {
			key = field.Name
		}
		if key == name {
			return key, field.Type
		}
		if foldedType == nil && strings.EqualFold(key, name) {
			foldedName, foldedType = key, field.Type
		}
	}
	if foldedType != nil {
		return foldedName, foldedType
	}
	return name, nil
}
