package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/npillmayer/fontfind"
	"github.com/npillmayer/fontfind/matching"
	"github.com/urfave/cli/v3"
)

func requestFromFlags(c *cli.Command) (matching.Request, error) {
	var r matching.Request
	if c.IsSet("descriptor") {
		if c.IsSet("family") || c.IsSet("weight") || c.IsSet("slant") {
			return r, fmt.Errorf("--descriptor and preference flags are mutually exclusive")
		}
		data, err := os.ReadFile(c.String("descriptor"))
		if err != nil {
			return r, err
		}
		return decodeDescriptor(data)
	}
	for _, family := range c.StringSlice("family") {
		r.Families = append(r.Families, matching.FamilyPreference{Name: family})
	}
	for _, weight := range c.StringSlice("weight") {
		if value, err := strconv.ParseFloat(weight, 64); err == nil {
			r.Weights = append(r.Weights, matching.WeightPreference{Value: value})
		} else {
			r.Weights = append(r.Weights, matching.WeightPreference{Label: weight})
		}
	}
	for _, slant := range c.StringSlice("slant") {
		r.Slants = append(r.Slants, fontfind.Slant(slant))
	}
	return r, r.Validate()
}

// Descriptor JSON deliberately has a small schema. Unknown/duplicate fields,
// nulls, trailing documents and unsupported attributes are rejected.
func decodeDescriptor(data []byte) (matching.Request, error) {
	var r matching.Request
	fields, err := object(data)
	if err != nil {
		return r, fmt.Errorf("descriptor: %w", err)
	}
	for field, raw := range fields {
		if field != "name" && field != "weight" && field != "slant" {
			return r, fmt.Errorf("unknown descriptor field %q", field)
		}
		var values []json.RawMessage
		if err := json.Unmarshal(raw, &values); err != nil || values == nil {
			return r, fmt.Errorf("descriptor %s must be an array", field)
		}
		for _, value := range values {
			if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
				return r, fmt.Errorf("descriptor %s must not contain null", field)
			}
			var text string
			textErr := json.Unmarshal(value, &text)
			switch field {
			case "name":
				if textErr == nil {
					r.Families = append(r.Families, matching.FamilyPreference{Name: text})
					continue
				}
				literal, err := object(value)
				if err != nil || len(literal) != 1 || literal["family"] == nil || json.Unmarshal(literal["family"], &text) != nil || text == "" {
					return r, fmt.Errorf("name preference must be a string or {\"family\":\"literal name\"}")
				}
				r.Families = append(r.Families, matching.FamilyPreference{Name: text, Literal: true})
			case "weight":
				if textErr == nil {
					r.Weights = append(r.Weights, matching.WeightPreference{Label: text})
				} else {
					var number float64
					if err := json.Unmarshal(value, &number); err != nil {
						return r, fmt.Errorf("weight preference must be a number or bucket label")
					}
					r.Weights = append(r.Weights, matching.WeightPreference{Value: number})
				}
			case "slant":
				if textErr != nil {
					return r, fmt.Errorf("slant preference must be a string")
				}
				r.Slants = append(r.Slants, fontfind.Slant(text))
			}
		}
	}
	return r, r.Validate()
}

func decodeGenerics(data []byte) (map[string][]string, error) {
	fields, err := object(data)
	if err != nil {
		return nil, err
	}
	groups := make(map[string][]string, len(fields))
	for family, raw := range fields {
		var values []string
		if err := json.Unmarshal(raw, &values); err != nil || values == nil {
			return nil, fmt.Errorf("membership for %q must be an array of generic keywords", family)
		}
		groups[family] = values
	}
	return groups, nil
}

func object(data []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	start, err := d.Token()
	if err != nil || start != json.Delim('{') {
		return nil, fmt.Errorf("expected a JSON object")
	}
	fields := map[string]json.RawMessage{}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return nil, err
		}
		key, ok := token.(string)
		if !ok {
			return nil, fmt.Errorf("expected a field name")
		}
		if _, exists := fields[key]; exists {
			return nil, fmt.Errorf("duplicate field %q", key)
		}
		var raw json.RawMessage
		if err := d.Decode(&raw); err != nil {
			return nil, err
		}
		fields[key] = raw
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing content after JSON object")
	}
	return fields, nil
}
