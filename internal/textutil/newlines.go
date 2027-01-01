package textutil

import "strings"

// NormalizeNewlines turns CRLF and lone CR line ends into LF. A carriage return
// that reaches the terminal moves the cursor to the start of the row and
// overwrites what is there.
func NormalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")

	return strings.ReplaceAll(s, "\r", "\n")
}
