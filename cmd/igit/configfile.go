package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/jessevdk/go-flags"
)

// configEntry is one key of the config file with every line that sets it.
type configEntry struct {
	section string // header line of the section, empty before the first one
	key     string
	lines   []configLine
}

type configLine struct {
	number int
	text   string
}

// loadConfigFile applies the config file to p. A line igit cannot use is
// reported on warn with its number and key and skipped, the rest of the file
// still applies. A key set here outranks its environment variable. Only the
// default file may be missing silently.
func loadConfigFile(p *flags.Parser, path string, warn io.Writer) {
	ignoreEmptyEnv(p)

	if path == "" {
		return
	}

	data, err := os.ReadFile(path) //nolint:gosec // the user names the config file
	if err != nil {
		if path != defaultConfigPath() || !errors.Is(err, os.ErrNotExist) {
			_, _ = fmt.Fprintf(warn, "warning: config not loaded: %v\n", err)
		}

		return
	}

	ini := flags.NewIniParser(p)
	report := func(line int, what string, err error) {
		msg := err.Error()
		if iniErr, ok := errors.AsType[*flags.IniError](err); ok {
			msg = iniErr.Message
		}

		_, _ = fmt.Fprintf(warn, "warning: config %s:%d: %s ignored: %s\n", path, line, what, msg)
	}

	checkSection := func(l configLine) bool {
		if serr := ini.Parse(strings.NewReader(l.text)); serr != nil {
			report(l.number, "section "+l.text, serr)

			return false
		}

		return true
	}

	for _, e := range readConfigEntries(string(data), checkSection) {
		// one key at a time: go-flags stops at the first error, and it visits
		// the sections in random order
		var text strings.Builder
		text.WriteString(e.section)
		for _, l := range e.lines {
			text.WriteString("\n" + l.text)
		}

		if perr := ini.Parse(strings.NewReader(text.String())); perr != nil {
			report(e.lines[len(e.lines)-1].number, fmt.Sprintf("%q", e.key), perr)
		}
	}
}

// readConfigEntries splits the file into keys, keeping the lines of a repeated
// key together because a list takes them all. Keys under a section checkSection
// turns down are left out.
func readConfigEntries(text string, checkSection func(configLine) bool) []configEntry {
	var entries []configEntry
	section, skip := "", false
	number := 0
	for raw := range strings.Lines(text) {
		number++
		line := configLine{number: number, text: strings.TrimSpace(raw)}
		if line.text == "" || line.text[0] == ';' || line.text[0] == '#' {
			continue
		}

		if line.text[0] == '[' {
			section, skip = line.text, !checkSection(line)
			continue
		}

		if skip {
			continue
		}

		name, _, _ := strings.Cut(line.text, "=")
		key := strings.TrimSpace(name)
		i := slices.IndexFunc(entries, func(e configEntry) bool {
			return strings.EqualFold(e.section, section) && strings.EqualFold(e.key, key)
		})
		if i < 0 {
			entries = append(entries, configEntry{section: section, key: key})
			i = len(entries) - 1
		}

		entries[i].lines = append(entries[i].lines, line)
	}

	return entries
}

// ignoreEmptyEnv makes a variable that is set but empty count as unset, except
// for a plain string option where empty is a value of its own. Go-flags would
// fail on an empty number, switch or choice, and read an empty list as a list
// of one empty item.
func ignoreEmptyEnv(p *flags.Parser) {
	var walk func(groups []*flags.Group)
	walk = func(groups []*flags.Group) {
		for _, g := range groups {
			for _, o := range g.Options() {
				plain := o.Field().Type.Kind() == reflect.String && len(o.Choices) == 0
				if v, set := os.LookupEnv(o.EnvDefaultKey); set && v == "" && !plain {
					o.EnvDefaultKey = ""
				}
			}

			walk(g.Groups())
		}
	}

	walk(p.Groups())
}
