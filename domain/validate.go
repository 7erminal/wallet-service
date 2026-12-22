package domain

import (
	"crypto/rand"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	uuidRe    = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	colorRe   = regexp.MustCompile(`^(#[0-9A-Fa-f]{6}|[a-z][a-z0-9_]{0,15})$`) // hex or a palette token
	customRe  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,36}$`)
	idemKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)
)

// NewUUID returns a random (version 4) UUID in lowercase text form.
func NewUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// IsUUID reports whether s is a lowercase UUID. Path IDs that fail this are
// treated as "not found" without touching the database.
func IsUUID(s string) bool { return uuidRe.MatchString(s) }

// IsValidCustomerID checks the caller identity injected by the gateway.
func IsValidCustomerID(s string) bool { return customRe.MatchString(s) }

// IsValidIdempotencyKey checks the Idempotency-Key header.
func IsValidIdempotencyKey(s string) bool { return idemKeyRe.MatchString(s) }

// IsValidColor accepts "#RRGGBB" or a lowercase palette token such as "teal".
func IsValidColor(s string) bool { return colorRe.MatchString(s) }

// CleanText trims s and checks it is 1..max characters with no control
// characters (so names cannot smuggle newlines into logs or exports).
func CleanText(s string, min, max int) (string, bool) {
	s = strings.TrimSpace(s)
	n := utf8.RuneCountInString(s)
	if n < min || n > max {
		return "", false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return "", false
		}
	}
	return s, true
}
