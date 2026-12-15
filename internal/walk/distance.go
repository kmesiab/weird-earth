package walk

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Distance limits and unit sizes.
const (
	// MaxDistanceM is the longest single walk the tool accepts (one mile). Longer requests are clamped.
	MaxDistanceM = 1609.344

	metersPerFoot = 0.3048
	metersPerKm   = 1000.0
	metersPerMile = 1609.344
)

// ErrBadDistance is returned for a distance or unit the parser cannot use.
var ErrBadDistance = errors.New("invalid distance")

// units maps accepted spellings to metres. The JSON-schema enum advertises only
// meters, feet, kilometers and miles; the rest are leniency for models that improvise.
var units = map[string]float64{
	"m": 1, "meter": 1, "meters": 1, "metre": 1, "metres": 1,
	"ft": metersPerFoot, "foot": metersPerFoot, "feet": metersPerFoot,
	"km": metersPerKm, "kilometer": metersPerKm, "kilometers": metersPerKm, "kilometre": metersPerKm, "kilometres": metersPerKm,
	"mi": metersPerMile, "mile": metersPerMile, "miles": metersPerMile,
}

// Distance is a parsed walk request.
type Distance struct {
	Meters    float64 // 0 means "one step"
	Clamped   bool    // the request exceeded MaxDistanceM and was reduced to it
	Requested float64 // metres before clamping
}

// ParseDistance turns the tool's distance and unit arguments into metres.
//
// distance may be empty (a single step), a number ("0.5"), or a number with an
// embedded unit ("500 ft", "1.2km"); an embedded unit wins over the unit argument
// only when unit is empty. unit defaults to meters. Values above limitM are clamped.
func ParseDistance(distance, unit string, limitM float64) (Distance, error) {
	distance, unit = strings.ToLower(strings.TrimSpace(distance)), strings.ToLower(strings.TrimSpace(unit))
	if distance == "" {
		return Distance{}, nil
	}
	if meters, ok := namedDistance(distance); ok {
		d := Distance{Meters: meters, Requested: meters}
		if limitM > 0 && d.Meters > limitM {
			d.Meters, d.Clamped = limitM, true
		}
		return d, nil
	}
	num, suffix := splitNumber(distance)
	if num == "" {
		return Distance{}, fmt.Errorf("%w: %q is not a number", ErrBadDistance, distance)
	}
	v, err := strconv.ParseFloat(num, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return Distance{}, fmt.Errorf("%w: %q is not a finite number", ErrBadDistance, distance)
	}
	if v <= 0 {
		return Distance{}, fmt.Errorf("%w: must be positive (omit distance for a single step)", ErrBadDistance)
	}
	if unit == "" {
		unit = suffix
	}
	if unit == "" {
		unit = "meters"
	}
	per, ok := units[unit]
	if !ok {
		return Distance{}, fmt.Errorf("%w: unknown unit %q (use meters, feet, kilometers or miles)", ErrBadDistance, unit)
	}
	d := Distance{Meters: v * per, Requested: v * per}
	if limitM > 0 && d.Meters > limitM {
		d.Meters, d.Clamped = limitM, true
	}
	return d, nil
}

// namedDistance recognizes a few natural phrases the model may write instead of a number.
func namedDistance(s string) (float64, bool) {
	switch strings.Join(strings.Fields(s), " ") {
	case "half a mile", "half mile", "a half mile":
		return 0.5 * metersPerMile, true
	default:
		return 0, false
	}
}

// splitNumber splits "1.5 km" into ("1.5", "km"). A bare float such as "1e+06" (how
// fmt.Sprint renders large JSON numbers) is returned whole.
func splitNumber(s string) (num, rest string) {
	if _, err := strconv.ParseFloat(s, 64); err == nil {
		return s, ""
	}
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.' || i == 0 && (s[0] == '+' || s[0] == '-')) {
		i++
	}
	return s[:i], strings.TrimSpace(s[i:])
}
