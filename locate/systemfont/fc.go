package systemfont

import (
	"bufio"
	"bytes"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/npillmayer/fontfind"
)

const fontconfigHeader = "fontfind-fontconfig-v1"

// Legacy style text is only a best-effort ranking hint, never verified metadata.
func parseFontconfig(data []byte) ([]candidate, error) {
	scanner := bufio.NewScanner(bytes.NewReader(data))
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	var entries []candidate
	rich, first := false, true
	line := 0
	for scanner.Scan() {
		line++
		s := strings.TrimSuffix(scanner.Text(), "\r")
		if strings.TrimSpace(s) == "" {
			continue
		}
		if first {
			first = false
			if s == fontconfigHeader {
				rich = true
				continue
			}
		}
		var c candidate
		var err error
		if rich {
			c, err = parseNumericRow(s)
		} else {
			c, err = parseLegacyRow(s)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: line %d: %v", fontfind.ErrInvalidCatalog, line, err)
		}
		entries = append(entries, c)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", fontfind.ErrInvalidCatalog, err)
	}
	return entries, nil
}

func parseNumericRow(line string) (candidate, error) {
	fields := strings.Split(line, "\t")
	if len(fields) != 6 {
		return candidate{}, fmt.Errorf("expected six tab-separated fields")
	}
	file, err := strconv.Unquote(`"` + fields[0] + `"`)
	if err != nil || file == "" {
		return candidate{}, fmt.Errorf("invalid escaped filename")
	}
	family, err := strconv.Unquote(`"` + fields[1] + `"`)
	if err != nil || strings.TrimSpace(family) == "" {
		return candidate{}, fmt.Errorf("invalid escaped family")
	}
	c := candidate{path: file, attributes: fontfind.Attributes{Family: family}}
	weight, err := strconv.ParseFloat(fields[2], 64)
	if err == nil {
		c.attributes.Weight = openTypeWeight(weight)
	}
	switch fields[3] {
	case "0":
		c.attributes.Slant = fontfind.SlantUpright
	case "100":
		c.attributes.Slant = fontfind.SlantItalic
	case "110":
		c.attributes.Slant = fontfind.SlantOblique
	}
	if c.attributes.Weight == 0 || c.attributes.Slant == fontfind.SlantUnknown {
		c.problem = fontfind.ErrUnverified
	}
	index, indexErr := strconv.ParseUint(fields[4], 10, 32)
	variable, varErr := strconv.ParseBool(fields[5])
	if indexErr != nil || varErr != nil {
		c.problem = fontfind.ErrUnverified
	} else if index != 0 || variable {
		c.problem = fmt.Errorf("%w: named instance or variable face", fontfind.ErrUnsupported)
	}
	if collectionPath(file) {
		c.problem = fmt.Errorf("%w: font collection", fontfind.ErrUnsupported)
	}
	c.supportKnown = indexErr == nil && varErr == nil && index == 0 && !variable && !collectionPath(file)
	if indexErr != nil || varErr != nil {
		c.preparationProblem = fontfind.ErrUnverified
	} else {
		face := int(index & 0xffff)
		c.preparationIndex = &face
		c.variableDesign = variable || index>>16 != 0
		c.needsInspection = index != 0 || variable || collectionPath(file)
	}
	return c, nil
}

func parseLegacyRow(line string) (candidate, error) {
	sep := strings.Index(line, ": ")
	style := strings.LastIndex(line, ":style=")
	if sep < 1 || style <= sep+2 {
		return candidate{}, fmt.Errorf("unrecognized legacy fc-list record; export %s", fontconfigHeader)
	}
	c := candidate{
		path:               strings.TrimSpace(line[:sep]),
		attributes:         fontfind.Attributes{Family: strings.TrimSpace(line[sep+2 : style])},
		legacyStyle:        strings.TrimSpace(line[style+7:]),
		problem:            fontfind.ErrUnverified,
		preparationProblem: fontfind.ErrUnverified,
	}
	if collectionPath(c.path) {
		c.problem = fmt.Errorf("%w: font collection", fontfind.ErrUnsupported)
	}
	return c, nil
}

// Fontconfig's scale is piecewise linear, not CSS weight / 100.
// https://github.com/fontconfig/fontconfig/blob/main/src/fcweight.c
// Keep fractions: rounding could turn a nearby weight into an exact match.
func openTypeWeight(fc float64) float64 {
	if math.IsNaN(fc) || fc < 0 || fc > 215 {
		return 0
	}
	points := [...]struct{ fc, ot float64 }{
		{0, 100}, {40, 200}, {50, 300}, {55, 350}, {75, 380}, {80, 400},
		{100, 500}, {180, 600}, {200, 700}, {205, 800}, {210, 900}, {215, 1000},
	}
	if fc == 0 {
		return 100
	}
	for i := 1; i < len(points); i++ {
		lo, hi := points[i-1], points[i]
		if fc <= hi.fc {
			return lo.ot + (fc-lo.fc)*(hi.ot-lo.ot)/(hi.fc-lo.fc)
		}
	}
	return 0
}
