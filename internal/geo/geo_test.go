package geo

import (
	"math"
	"testing"
)

func TestAngleDiff(t *testing.T) {
	cases := []struct{ a, b, want float64 }{{0, 0, 0}, {350, 10, 20}, {10, 350, 20}, {90, 270, 180}, {0, 181, 179}}
	for _, c := range cases {
		if got := AngleDiff(c.a, c.b); math.Abs(got-c.want) > 1e-9 {
			t.Errorf("AngleDiff(%v,%v)=%v want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestNorm(t *testing.T) {
	for in, want := range map[float64]float64{-90: 270, 360: 0, 725: 5, 0: 0} {
		if got := Norm(in); got != want {
			t.Errorf("Norm(%v)=%v want %v", in, got, want)
		}
	}
}

func TestProjectRoundTrip(t *testing.T) {
	lat, lon := 35.6595, 139.7005
	la, lo := Project(lat, lon, 45, 100)
	if d := HaversineM(lat, lon, la, lo); math.Abs(d-100) > 0.01 {
		t.Fatalf("distance %v, want 100", d)
	}
	if b := Bearing(lat, lon, la, lo); AngleDiff(b, 45) > 0.01 {
		t.Fatalf("bearing %v, want 45", b)
	}
}

func TestLonSpansSplitsAntimeridian(t *testing.T) {
	_, _, minLon, maxLon := BBox(0, 179.99995, 20)
	spans := LonSpans(minLon, maxLon)
	if len(spans) != 2 {
		t.Fatalf("spans = %v, want two ranges across ±180", spans)
	}
	if spans[0][1] != 180 || spans[1][0] != -180 {
		t.Fatalf("spans = %v, want the window split at ±180", spans)
	}
	plain := LonSpans(-122.9, -122.8)
	if len(plain) != 1 || plain[0] != [2]float64{-122.9, -122.8} {
		t.Fatalf("plain spans = %v", plain)
	}
}

func TestBBoxContainsCircle(t *testing.T) {
	a, b, c, d := BBox(35.66, 139.70, 150)
	for _, h := range []float64{0, 90, 180, 270} {
		la, lo := Project(35.66, 139.70, h, 149)
		if la < a || la > b || lo < c || lo > d {
			t.Fatalf("point at heading %v outside bbox", h)
		}
	}
}
