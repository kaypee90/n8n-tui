package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestErrorMessageTruncatesAtRuneBoundaries covers issue #8: a non-JSON
// error body is capped at maxErrorRunes characters (runes), never split
// inside a multibyte sequence. Several fixtures put the naive 200-byte cut
// in the middle of a character, so byte slicing fails them.
func TestErrorMessageTruncatesAtRuneBoundaries(t *testing.T) {
	require.Equal(t, 200, maxErrorRunes, "fixtures assume a 200-rune limit")
	rep := strings.Repeat
	cases := []struct {
		name string
		body string
		want string
	}{
		{"below limit, 3-byte", rep("界", 199), rep("界", 199)},
		{"exact limit, 3-byte", rep("界", 200), rep("界", 200)},
		{"exact limit, 4-byte", rep("😀", 200), rep("😀", 200)},
		// byte 200 is the second byte of an é
		{"over limit, 2-byte crossing the cut", "a" + rep("é", 250), "a" + rep("é", 199) + "…"},
		// byte 200 is the third byte of the 67th 界
		{"over limit, 3-byte crossing the cut", rep("界", 250), rep("界", 200) + "…"},
		// byte 200 is the third byte of the 50th emoji
		{"over limit, 4-byte crossing the cut", "ab" + rep("😀", 250), "ab" + rep("😀", 198) + "…"},
		{"over limit, ASCII prefix then 3-byte", "error: " + rep("界", 300), "error: " + rep("界", 193) + "…"},
		{"over limit, ASCII only", rep("x", 250), rep("x", 200) + "…"},
		{"surrounding space is trimmed first", "  " + rep("界", 200) + "\n", rep("界", 200)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := errorMessage([]byte(c.body))
			assert.Equal(t, c.want, got)
			assert.True(t, utf8.ValidString(got), "valid UTF-8")
			assert.NotContains(t, got, "�", "no replacement glyph")
			kept := strings.TrimSuffix(got, "…")
			assert.LessOrEqual(t, utf8.RuneCountInString(kept), maxErrorRunes, "counts runes, not bytes")
		})
	}
}

func TestTruncateRunesEdgeCases(t *testing.T) {
	assert.Equal(t, "", truncateRunes("", 0))
	assert.Equal(t, "", truncateRunes("", 5))
	assert.Equal(t, "…", truncateRunes("界", 0))
	assert.Equal(t, "界", truncateRunes("界", 1), "exactly at the limit")
	assert.Equal(t, "\xff\xfe…", truncateRunes("\xff\xfe界", 2), "invalid bytes count as one rune each and are kept")
	assert.Equal(t, "", errorMessage(nil))
}

func TestErrorMessageKeepsJSONAndDropsHTML(t *testing.T) {
	assert.Equal(t, "Execution not found", errorMessage([]byte(`{"message":"Execution not found"}`)))
	assert.Equal(t, "", errorMessage([]byte("<html>"+strings.Repeat("界", 300)+"</html>")))
}

// TestErrorBodyTruncationThroughClient checks the same rule end to end: a
// long plain-text error body from n8n ends up in Error.Message intact.
func TestErrorBodyTruncationThroughClient(t *testing.T) {
	f := newFake(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(strings.Repeat("界", 300)))
	})
	_, err := client(f).ListWorkflows(context.Background())
	var e *Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, strings.Repeat("界", 200)+"…", e.Message)
	assert.True(t, utf8.ValidString(err.Error()))
}
