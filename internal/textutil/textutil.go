// Package textutil holds the small text helpers the other packages share.
package textutil

import "strings"

// shortSHALen is the length git abbreviates a commit hash to by default.
const shortSHALen = 7

// FirstLine returns the first line of s with the surrounding blank space gone.
func FirstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")

	return strings.TrimRight(line, "\r")
}

// Plural returns singular when n is one and plural otherwise.
func Plural(n int, singular, plural string) string {
	if n == 1 {
		return singular
	}

	return plural
}

// ShortSHA abbreviates a commit hash to the length git uses by default.
func ShortSHA(sha string) string {
	if len(sha) <= shortSHALen {
		return sha
	}

	return sha[:shortSHALen]
}
