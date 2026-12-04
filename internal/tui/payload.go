package tui

import (
	"bytes"
	"encoding/json"
	"unicode/utf8"
)

// Payload budget: the inspector and the webhook view show at most
// maxOutputBytes bytes of payload (node output items, or a response body).
// Headings, item labels, separators, capBodyMarker and "… N more item(s)"
// lines are outside the budget.

// maxFormatInput is the largest payload that is pretty-printed. Larger
// inputs are shown as a raw preview, so validating and formatting stay
// bounded no matter how big the payload is.
const maxFormatInput = 4 * maxOutputBytes

// capBodyMarker ends a payload that was shortened. It is not counted in
// the limit: a capped body is at most limit+len(capBodyMarker) bytes.
const capBodyMarker = "\n…"

// capBody keeps at most limit bytes of s, cut back to the last rune
// boundary so a multibyte character is never split (and never shown as a
// replacement glyph), and appends capBodyMarker when it cut anything.
func capBody(s string, limit int) string {
	if kept, cut := cutAtRune(s, limit); cut {
		return kept + capBodyMarker
	}
	return s
}

// cutAtRune keeps at most limit bytes of s, cut back to the last rune
// boundary, and reports whether it cut anything.
func cutAtRune(s string, limit int) (string, bool) {
	if len(s) <= limit {
		return s, false
	}
	if limit <= 0 {
		return "", true
	}
	cut := limit
	// A UTF-8 sequence has at most utf8.UTFMax-1 continuation bytes, so
	// valid input needs at most that many steps back. Invalid input is not
	// scanned further; a stray continuation byte at the cut may cost up to
	// utf8.UTFMax-1 bytes before it.
	for i := 0; i < utf8.UTFMax-1 && cut > 0 && !utf8.RuneStart(s[cut]); i++ {
		cut--
	}
	return s[:cut], true
}

// formatPayload renders raw for display within limit bytes and reports
// whether it was cut (the caller adds capBodyMarker). Valid JSON up to
// maxFormatInput bytes is indented as json.Indent(dst, raw, "", "  ")
// would, but formatting stops once the limit is reached, so deep nesting
// cannot expand without bound. Anything else is shown as is. The work and
// the memory used are O(min(len(raw), maxFormatInput) + limit).
func formatPayload(raw []byte, limit int) (string, bool) {
	if limit < 0 {
		limit = 0
	}
	if len(raw) <= maxFormatInput && json.Valid(raw) {
		return indentBounded(raw, limit)
	}
	// Convert only the bytes that can be shown, plus enough to tell
	// whether the cut lands inside a character.
	if n := limit + utf8.UTFMax; len(raw) > n {
		raw = raw[:n]
	}
	return cutAtRune(string(raw), limit)
}

// boundedBuf collects output up to max bytes and drops the rest.
type boundedBuf struct {
	b   []byte
	max int
}

func (w *boundedBuf) full() bool { return len(w.b) >= w.max }

func (w *boundedBuf) put(c byte) {
	if !w.full() {
		w.b = append(w.b, c)
	}
}

func (w *boundedBuf) newline(depth int) {
	w.put('\n')
	for i := 0; i < depth && !w.full(); i++ {
		w.put(' ')
		w.put(' ')
	}
}

// indentBounded pretty-prints valid JSON exactly like json.Indent with no
// prefix and a two-space indent, stopping after limit bytes of output. It
// follows the same rules as the standard library: whitespace outside
// strings is dropped except after the value, empty objects and arrays stay
// on one line, and strings are copied unchanged.
func indentBounded(src []byte, limit int) (string, bool) {
	// Collect a few bytes past the limit so cutAtRune can see whether the
	// cut lands inside a character.
	w := &boundedBuf{max: limit + utf8.UTFMax}
	// json.Indent keeps whitespace that follows the value.
	body := bytes.TrimRight(src, " \t\r\n")
	trailing := src[len(body):]
	src = body
	depth := 0
	needIndent := false // an opening bracket was written; indent before the next value
	inString, escaped := false, false
	for _, c := range src {
		if w.full() {
			break
		}
		if inString {
			w.put(c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch c {
		case ' ', '\t', '\n', '\r':
			continue
		}
		if needIndent && c != '}' && c != ']' {
			needIndent = false
			depth++
			w.newline(depth)
		}
		switch c {
		case '{', '[':
			needIndent = true
			w.put(c)
		case ',':
			w.put(c)
			w.newline(depth)
		case ':':
			w.put(c)
			w.put(' ')
		case '}', ']':
			if needIndent {
				needIndent = false // empty object or array
			} else {
				depth--
				w.newline(depth)
			}
			w.put(c)
		case '"':
			inString = true
			w.put(c)
		default:
			w.put(c)
		}
	}
	for _, c := range trailing {
		w.put(c)
	}
	return cutAtRune(string(w.b), limit)
}
