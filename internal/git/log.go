package git

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// logFormat separates fields with ASCII US (\x1f), records are NUL-separated by
// -z. Subject and body share the last field, so a US byte in a crafted message
// cannot shift the others.
const logFormat = "%H%x1f%h%x1f%aN%x1f%aE%x1f%cI%x1f%P%x1f%D%x1f%s%n%b"

// logFields is the number of fields in logFormat.
const logFields = 8

// LogRecord is one commit as `git log` printed it, nothing in it is sanitized.
type LogRecord struct {
	Hash      string
	ShortHash string
	Author    string
	Email     string
	Subject   string
	Body      string // message after the subject, empty when absent
	Date      time.Time
	Parents   []string
	Refs      []string // decorations: branch and tag names pointing here
}

// ReadLog returns up to limit commits reachable from rev (empty for HEAD),
// newest first.
func (r *Runner) ReadLog(ctx context.Context, rev string, limit int) ([]LogRecord, error) {
	args := []string{
		"log", "--no-color", "--no-show-signature", "-z",
		"--format=" + logFormat, "-n", strconv.Itoa(limit),
	}
	if rev != "" {
		args = append(args, rev)
	}

	out, err := r.Run(ctx, RunOpts{Background: true}, append(args, "--")...)
	if err != nil {
		return nil, err
	}

	return parseLog(out)
}

func parseLog(out string) ([]LogRecord, error) {
	var records []LogRecord
	for raw := range strings.SplitSeq(out, "\x00") {
		if raw == "" {
			continue
		}

		f := strings.SplitN(raw, "\x1f", logFields)
		if len(f) < logFields {
			return nil, fmt.Errorf("log: malformed record %q", raw)
		}

		rec := LogRecord{Hash: f[0], ShortHash: f[1], Author: f[2], Email: f[3], Parents: strings.Fields(f[5]), Refs: parseRefs(f[6])}
		rec.Subject, rec.Body = splitCommitDesc(f[7])
		if t, err := time.Parse(time.RFC3339, f[4]); err == nil {
			rec.Date = t
		}

		records = append(records, rec)
	}

	return records, nil
}

// parseRefs splits a %D decoration. A ref name may hold a comma but no space,
// so only a comma followed by a space separates two of them.
func parseRefs(decoration string) []string {
	var refs []string
	for ref := range strings.SplitSeq(decoration, ", ") {
		ref = strings.TrimPrefix(strings.TrimPrefix(ref, "HEAD -> "), "tag: ")
		if ref != "" && ref != "HEAD" {
			refs = append(refs, ref)
		}
	}

	return refs
}
