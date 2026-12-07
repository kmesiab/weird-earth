package streetview

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"net/url"
)

// Sign appends a Maps URL signature (HMAC-SHA1 over path?query with the URL-safe base64
// signing secret). Optional: only used when GOOGLE_MAPS_SIGNING_SECRET is configured.
func Sign(u *url.URL, secret string) error {
	key, err := base64.URLEncoding.DecodeString(secret)
	if err != nil {
		return err
	}
	m := hmac.New(sha1.New, key)
	m.Write([]byte(u.EscapedPath() + "?" + u.RawQuery))
	q := u.RawQuery + "&signature=" + base64.URLEncoding.EncodeToString(m.Sum(nil))
	u.RawQuery = q
	return nil
}
