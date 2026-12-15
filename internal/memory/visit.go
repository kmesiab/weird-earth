package memory

import "github.com/kmesiab/weird-earth/internal/geo"

// Visit records and counts panorama stops.

func (s *Store) RecordVisit(turn int, pano string, lat, lon, heading float64) (timesBefore int) {
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM visits WHERE pano_id=?`, pano).Scan(&timesBefore)
	_, _ = s.DB.Exec(`INSERT INTO visits(session_id,turn,ts,pano_id,lat,lon,heading) VALUES (?,?,?,?,?,?,?)`, s.SessionID, turn, now(), pano, lat, lon, heading)
	return timesBefore
}

// VisitCount is how many times a panorama has been stood in.
func (s *Store) VisitCount(pano string) int {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM visits WHERE pano_id=?`, pano).Scan(&n)
	return n
}

// RecentVisits returns the newest stops, oldest first, for loop detection.
func (s *Store) RecentVisits(limit int) []Visit {
	if limit <= 0 {
		return nil
	}
	rows, err := s.DB.Query(`SELECT turn, pano_id FROM visits ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var rev []Visit
	for rows.Next() {
		var v Visit
		if rows.Scan(&v.Turn, &v.PanoID) == nil {
			rev = append(rev, v)
		}
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// Visit is one recorded stop.
type Visit struct {
	Turn   int
	PanoID string
}

// RecordedPano reports whether a panorama has ever been visited.
func (s *Store) RecordedPano(pano string) bool {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM visits WHERE pano_id=?`, pano).Scan(&n)
	return n > 0
}

// SceneCountAtPano counts described scenes at a panorama.
func (s *Store) SceneCountAtPano(pano string) int {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM scenes WHERE pano_id=?`, pano).Scan(&n)
	return n
}

// VisitCountNear counts spatial visits within radiusM.
func (s *Store) VisitCountNear(lat, lon, radiusM float64) (n int, panos int) {
	rows, err := rowsInRadius(s.DB, `SELECT pano_id, lat, lon FROM visits`, lat, lon, radiusM)
	if err != nil {
		return 0, 0
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var p string
		var la, lo float64
		if rows.Scan(&p, &la, &lo) == nil && geo.HaversineM(lat, lon, la, lo) <= radiusM {
			n++
			seen[p] = true
		}
	}
	return n, len(seen)
}
