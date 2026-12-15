package ui

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// JSON colours for the Plan editor: keys, strings, numbers, true/false/null,
// and the punctuation dimmed.
var (
	jKey   = lipgloss.NewStyle().Foreground(cAccent)
	jStr   = sOK
	jNum   = sWarn
	jLit   = sCode
	jPunct = sDim
	jText  = sText
	jErr   = lipgloss.NewStyle().Foreground(cFail).Underline(true).Bold(true)
)

// jsonStyles gives one style per rune of a line of JSON.
func jsonStyles(line []rune) []lipgloss.Style {
	st := make([]lipgloss.Style, len(line))
	for i := 0; i < len(line); {
		c := line[i]
		switch {
		case c == '"':
			j := i + 1
			for j < len(line) && line[j] != '"' {
				if line[j] == '\\' {
					j++
				}
				j++
			}
			end := min(j+1, len(line))
			k := end // a key is a string followed by ':'
			for k < len(line) && (line[k] == ' ' || line[k] == '\t') {
				k++
			}
			s := jStr
			if k < len(line) && line[k] == ':' {
				s = jKey
			}
			for x := i; x < end; x++ {
				st[x] = s
			}
			i = end
		case c == '-' || (c >= '0' && c <= '9'):
			j := i
			for j < len(line) && strings.ContainsRune("-+.eE0123456789", line[j]) {
				st[j] = jNum
				j++
			}
			i = j
		case c >= 'a' && c <= 'z':
			j := i
			for j < len(line) && line[j] >= 'a' && line[j] <= 'z' {
				j++
			}
			s := jText
			if w := string(line[i:j]); w == "true" || w == "false" || w == "null" {
				s = jLit
			}
			for x := i; x < j; x++ {
				st[x] = s
			}
			i = j
		case strings.ContainsRune("{}[]:,", c):
			st[i] = jPunct
			i++
		default:
			st[i] = jText
			i++
		}
	}
	return st
}

// renderJSONLine draws runes [left, left+w) of a line, the cursor (at col,
// or -1) in reverse and an error mark (at errCol, or -1).
func renderJSONLine(line []rune, left, w, col, errCol int) string {
	st := jsonStyles(line)
	var b strings.Builder
	for x := left; x < left+w; x++ {
		var r rune = ' '
		s := jText
		if x < len(line) {
			r, s = line[x], st[x]
		} else if x != col {
			break
		}
		if x == errCol {
			s = jErr
		}
		if x == col {
			s = s.Reverse(true)
		}
		b.WriteString(s.Render(string(r)))
	}
	return b.String()
}

var quoted = regexp.MustCompile(`"([^"]+)"`)

// errorLine guesses the line a config error is about when it has no
// position: the first line naming what the message quotes (a set, a
// storage), as a key.
func errorLine(text, msg string) int {
	lines := strings.Split(text, "\n")
	for _, q := range quoted.FindAllStringSubmatch(msg, -1) {
		for i, l := range lines {
			if strings.Contains(l, fmt.Sprintf("%q:", q[1])) || strings.Contains(l, fmt.Sprintf("%q :", q[1])) {
				return i
			}
		}
	}
	return -1
}
