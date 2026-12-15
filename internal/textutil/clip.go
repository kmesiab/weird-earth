// Package textutil holds small text helpers shared across packages.
package textutil

// Clip truncates s to at most n runes, appending an ellipsis when it cut anything.
func Clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
