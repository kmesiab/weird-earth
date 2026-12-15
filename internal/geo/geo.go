// Package geo has the small amount of spherical geometry the harness needs.
package geo

import "math"

const earthRadiusM = 6_371_000.0

func rad(d float64) float64 { return d * math.Pi / 180 }
func deg(r float64) float64 { return r * 180 / math.Pi }

// HaversineM returns the great-circle distance in metres.
func HaversineM(lat1, lon1, lat2, lon2 float64) float64 {
	p1, p2 := rad(lat1), rad(lat2)
	dp, dl := p2-p1, rad(lon2-lon1)
	a := math.Sin(dp/2)*math.Sin(dp/2) + math.Cos(p1)*math.Cos(p2)*math.Sin(dl/2)*math.Sin(dl/2)
	return 2 * earthRadiusM * math.Asin(math.Sqrt(a))
}

// Bearing returns the initial heading in degrees [0,360) from point 1 to point 2.
func Bearing(lat1, lon1, lat2, lon2 float64) float64 {
	p1, p2, dl := rad(lat1), rad(lat2), rad(lon2-lon1)
	y := math.Sin(dl) * math.Cos(p2)
	x := math.Cos(p1)*math.Sin(p2) - math.Sin(p1)*math.Cos(p2)*math.Cos(dl)
	return Norm(deg(math.Atan2(y, x)))
}

// Project returns the point distM metres from (lat, lon) along heading.
func Project(lat, lon, heading, distM float64) (float64, float64) {
	d, h := distM/earthRadiusM, rad(heading)
	p1, l1 := rad(lat), rad(lon)
	p2 := math.Asin(math.Sin(p1)*math.Cos(d) + math.Cos(p1)*math.Sin(d)*math.Cos(h))
	l2 := l1 + math.Atan2(math.Sin(h)*math.Sin(d)*math.Cos(p1), math.Cos(d)-math.Sin(p1)*math.Sin(p2))
	return deg(p2), math.Mod(deg(l2)+540, 360) - 180
}

// Norm wraps a heading into [0,360).
func Norm(h float64) float64 { return math.Mod(math.Mod(h, 360)+360, 360) }

// AngleDiff is the smallest absolute difference between two headings.
func AngleDiff(a, b float64) float64 { return math.Abs(math.Mod(a-b+540, 360) - 180) }

// BBox returns a lat/lon box enclosing a circle of radiusM (SQL prefilter for proximity).
func BBox(lat, lon, radiusM float64) (minLat, maxLat, minLon, maxLon float64) {
	dlat := deg(radiusM / earthRadiusM)
	dlon := deg(radiusM / (earthRadiusM * math.Max(math.Cos(rad(lat)), 1e-6)))
	return lat - dlat, lat + dlat, lon - dlon, lon + dlon
}

// LonSpans splits a longitude window into one or two ranges. A window that
// crosses ±180 is returned as the two sides of the antimeridian.
func LonSpans(minLon, maxLon float64) [][2]float64 {
	switch {
	case minLon < -180:
		return [][2]float64{{minLon + 360, 180}, {-180, maxLon}}
	case maxLon > 180:
		return [][2]float64{{minLon, 180}, {-180, maxLon - 360}}
	default:
		return [][2]float64{{minLon, maxLon}}
	}
}
