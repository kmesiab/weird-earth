package walk

import (
	"errors"
	"math"
	"testing"
)

func TestParseDistance(t *testing.T) {
	tests := []struct {
		name, distance, unit string
		wantM                float64
		wantClamped          bool
		wantErr              bool
	}{
		{name: "omitted means one step", wantM: 0},
		{name: "bare meters", distance: "10", wantM: 10},
		{name: "explicit meters", distance: "150", unit: "meters", wantM: 150},
		{name: "half a mile as a number", distance: "0.5", unit: "miles", wantM: 804.672},
		{name: "half a mile", distance: "half a mile", wantM: 804.672},
		{name: "half mile", distance: "Half mile", wantM: 804.672},
		{name: "feet", distance: "500", unit: "feet", wantM: 152.4},
		{name: "kilometers", distance: "1.2", unit: "kilometers", wantM: 1200},
		{name: "embedded unit", distance: "500 ft", wantM: 152.4},
		{name: "embedded compact unit", distance: "0.25mi", wantM: 402.336},
		{name: "argument unit wins over embedded", distance: "100 ft", unit: "meters", wantM: 100},
		{name: "case and spacing", distance: " 1 KM ", wantM: 1000},
		{name: "clamped to a mile", distance: "5", unit: "miles", wantM: MaxDistanceM, wantClamped: true},
		{name: "float exponent from JSON", distance: "1e+06", wantM: MaxDistanceM, wantClamped: true},
		{name: "zero is rejected", distance: "0", wantErr: true},
		{name: "negative is rejected", distance: "-5", wantErr: true},
		{name: "NaN is rejected", distance: "NaN", wantErr: true},
		{name: "Inf is rejected", distance: "Inf", wantErr: true},
		{name: "words are rejected", distance: "far", wantErr: true},
		{name: "unknown unit", distance: "3", unit: "parsecs", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseDistance(tt.distance, tt.unit, MaxDistanceM)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseDistance(%q, %q) error = %v, wantErr %v", tt.distance, tt.unit, err, tt.wantErr)
			}
			if tt.wantErr {
				if !errors.Is(err, ErrBadDistance) {
					t.Fatalf("error %v does not wrap ErrBadDistance", err)
				}
				return
			}
			if math.Abs(got.Meters-tt.wantM) > 0.01 || got.Clamped != tt.wantClamped {
				t.Fatalf("ParseDistance(%q, %q) = %+v, want %.3f m clamped=%v", tt.distance, tt.unit, got, tt.wantM, tt.wantClamped)
			}
		})
	}
}
