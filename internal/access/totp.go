package access

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// code is what an authenticator app shows in a given half minute (RFC 6238).
func code(secret []byte, step int64) string {
	h := hmac.New(sha1.New, secret)
	binary.Write(h, binary.BigEndian, step)
	s := h.Sum(nil)
	o := s[len(s)-1] & 15
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(s[o:])&0x7fffffff%1000000)
}

// matches returns the half minute that a code belongs to, or 0. Clocks may differ a little.
func matches(secret, c string, now time.Time) int64 {
	b, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	if err != nil || len(b) < 16 || len(c) != 6 {
		return 0
	}
	for d := int64(-1); d <= 1; d++ {
		if step := now.Unix()/30 + d; subtle.ConstantTimeCompare([]byte(code(b, step)), []byte(c)) == 1 {
			return step
		}
	}
	return 0
}

// address is what the app reads from a square code.
func address(secret, name, server string) string {
	q := url.Values{"secret": {secret}, "issuer": {"ArkNAS " + server}}
	return "otpauth://totp/" + url.PathEscape("ArkNAS "+server+":"+name) + "?" + strings.ReplaceAll(q.Encode(), "+", "%20")
}
