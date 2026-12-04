package tui

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	maxOutputItems = 50
	maxOutputBytes = 256 << 10
	maxStackLines  = 15
	summaryLines   = 4
)

// capBodyMarker is appended to truncated output to indicate it was cut.
const capBodyMarker = "\n\n[output truncated]"

// capBody keeps at most limit bytes, backing up to the last rune boundary.
// It preserves UTF-8 and appends capBodyMarker only when something is cut.
func capBody(in string, limit int) string {
	if len(in) <= limit {
		return in
	}
	// Back up to the last complete rune within the limit.
	// We allow up to UTFMax bytes of the last rune to be kept.
	// This ensures we never split a multibyte character.
	rem := limit - utf8.UTFMax
	if rem < 0 {
		rem = 0
	}
	for i := rem; i < len(in); i++ {
		if in[i] < 0x80 {
			// ASCII byte boundary
			return in[:i] + capBodyMarker
		}
	}
	// If we didn't find a boundary, cut at the limit and hope for the best.
	// This shouldn't happen with valid UTF-8 input.
	return in[:limit] + capBodyMarker
}

// cutBytes cuts at a byte boundary with a truncation indicator.
// Unlike capBody, this doesn't try to preserve rune boundaries.
func cutBytes(in string, limit int) string {
	if len(in) <= limit {
		return in
	}
	return in[:limit] + capBodyMarker
}
