package matching

import (
	"fmt"
	"math"
	"slices"

	"github.com/npillmayer/fontfind"
)

// ValidateAxes checks explicit user-space coordinates without reading fonts.
func ValidateAxes(axes map[string]float64) error {
	for tag, value := range axes {
		valid := len(tag) == 4 && !math.IsNaN(value) && !math.IsInf(value, 0)
		for _, c := range tag {
			valid = valid && (c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_')
		}
		if !valid {
			return fmt.Errorf("%w: invalid axis %q or coordinate", fontfind.ErrInvalidRequest, tag)
		}
	}
	return nil
}

// InstanceCoordinates resolves one inspected design against ordered preferences.
// Explicit axes are hard constraints; unsupported/out-of-range coordinates make
// this face ineligible (ok=false), never clamped. Weight preferences use wght:
// exact numbers or the closest value to a bucket center within the design range.
// ital selects 0/1; slnt selects zero for upright, otherwise keeps its default.
// No oblique angle is invented. Other omitted axes use their fvar defaults.
// Actual describes coordinates, not rewritten OS/2 fields in future output.
func InstanceCoordinates(request Request, face fontfind.FaceInfo, explicit map[string]float64) (actual fontfind.Attributes, coordinates []fontfind.AxisCoordinate, ok bool, err error) {
	p, err := compile(request)
	if err != nil {
		return actual, nil, false, err
	}
	if err := ValidateAxes(explicit); err != nil {
		return actual, nil, false, err
	}
	actual = face.Actual
	axes := map[string]fontfind.Axis{}
	values := map[string]float64{}
	for _, a := range face.Axes {
		if err := ValidateAxes(map[string]float64{a.Tag: a.Default}); err != nil {
			return actual, nil, false, fmt.Errorf("%w: invalid inspected axis", fontfind.ErrInvalidFont)
		}
		if _, duplicate := axes[a.Tag]; duplicate || math.IsNaN(a.Min) || math.IsNaN(a.Max) || math.IsNaN(a.Default) || math.IsInf(a.Min, 0) || math.IsInf(a.Max, 0) || a.Min > a.Default || a.Default > a.Max {
			return actual, nil, false, fmt.Errorf("%w: invalid inspected axis", fontfind.ErrInvalidFont)
		}
		axes[a.Tag], values[a.Tag] = a, a.Default
	}
	if a, exists := axes["wght"]; exists && (a.Min < 1 || a.Max > 1000) {
		return actual, nil, false, fmt.Errorf("%w: wght outside 1..1000", fontfind.ErrUnsupported)
	}
	if a, exists := axes["ital"]; exists && (a.Min < 0 || a.Max > 1) {
		return actual, nil, false, fmt.Errorf("%w: ital outside 0..1", fontfind.ErrUnsupported)
	}
	if a, exists := axes["slnt"]; exists && (a.Min <= -90 || a.Max >= 90) {
		return actual, nil, false, fmt.Errorf("%w: slnt outside (-90,90)", fontfind.ErrUnsupported)
	}
	for tag, value := range explicit {
		a, exists := axes[tag]
		if !exists || value < a.Min || value > a.Max {
			return actual, nil, false, nil
		}
		values[tag] = value
	}
	if a, exists := axes["wght"]; exists {
		if _, pinned := explicit["wght"]; !pinned && len(p.weights) > 0 {
			found := false
			for _, w := range p.weights {
				value := w.value
				if w.label != "" {
					value = max(a.Min, min(a.Max, w.nominal))
				}
				if value >= a.Min && value <= a.Max && (w.label == "" || w.contains(value)) {
					values["wght"], found = value, true
					break
				}
			}
			if !found {
				return actual, nil, false, nil
			}
		}
		actual.Weight = values["wght"]
	}
	projectSlant := func(v map[string]float64) fontfind.Slant {
		s := face.Actual.Slant
		if ital, exists := v["ital"]; exists {
			switch ital {
			case 1:
				return fontfind.SlantItalic
			case 0:
				s = fontfind.SlantUpright
			default:
				return fontfind.SlantUnknown
			}
		}
		if slnt, exists := v["slnt"]; exists && s != fontfind.SlantItalic {
			if slnt == 0 {
				return fontfind.SlantUpright
			}
			return fontfind.SlantOblique
		}
		return s
	}
	actual.Slant = projectSlant(values)
	for _, wanted := range p.slants {
		trial := map[string]float64{}
		for tag, value := range values {
			trial[tag] = value
		}
		valid := true
		for _, tag := range []string{"ital", "slnt"} {
			a, exists := axes[tag]
			_, pinned := explicit[tag]
			if !exists || pinned {
				continue
			}
			v := a.Default
			if tag == "ital" {
				v = 0
				if wanted == fontfind.SlantItalic {
					v = 1
				}
			}
			if tag == "slnt" && wanted == fontfind.SlantUpright {
				v = 0
			}
			if v < a.Min || v > a.Max {
				valid = false
			}
			trial[tag] = v
		}
		if valid && projectSlant(trial) == wanted {
			values, actual.Slant = trial, wanted
			break
		}
	}
	for tag, value := range values {
		coordinates = append(coordinates, fontfind.AxisCoordinate{Tag: tag, Value: value})
	}
	slices.SortFunc(coordinates, func(a, b fontfind.AxisCoordinate) int {
		if a.Tag < b.Tag {
			return -1
		}
		if a.Tag > b.Tag {
			return 1
		}
		return 0
	})
	return actual, coordinates, true, nil
}
