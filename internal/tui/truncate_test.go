package tui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kaypee90/n8n-tui/internal/models"
)

// TestCapBodyTruncatesAtRuneBoundaries covers issue #8: rendered bodies are
// capped at maxOutputBytes bytes plus capBodyMarker, cut back to a rune
// boundary. 262,144 is not a multiple of 3, and the prefixes shift the
// other fixtures, so a naive byte cut splits a character in every
// "crossing" case.
func TestCapBodyTruncatesAtRuneBoundaries(t *testing.T) {
	const limit = maxOutputBytes
	require.Equal(t, 262144, limit, "fixtures assume a 256 KiB limit")
	rep := strings.Repeat
	cases := []struct {
		name string
		in   string
		kept string // expected retained prefix; == in when nothing is cut
	}{
		{"below limit", rep("界", 1000), rep("界", 1000)},
		{"exact limit, 2-byte", rep("é", limit/2), rep("é", limit/2)},
		{"exact limit, 4-byte", rep("😀", limit/4), rep("😀", limit/4)},
		{"over limit, ASCII", rep("a", limit+10), rep("a", limit)},
		// byte limit is the second byte of the last é
		{"over limit, 2-byte crossing the cut", "a" + rep("é", limit/2), "a" + rep("é", limit/2-1)},
		// limit = 3*87381 + 1: byte limit is the second byte of a 界
		{"over limit, 3-byte crossing the cut", rep("界", 87382), rep("界", 87381)},
		// limit-2 = 4*65535 + 2: byte limit is the third byte of an emoji
		{"over limit, 4-byte crossing the cut", "ab" + rep("😀", limit/4), "ab" + rep("😀", limit/4-1)},
		// limit-5 = 3*87379 + 2: byte limit is the third byte of a 界
		{"over limit, ASCII prefix then 3-byte", "err: " + rep("界", 87400), "err: " + rep("界", 87379)},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := capBody(c.in, limit)
			if c.kept == c.in {
				assert.Equal(t, c.in, got, "nothing is cut, no marker")
				return
			}
			require.True(t, strings.HasSuffix(got, capBodyMarker), "marker appended")
			kept := strings.TrimSuffix(got, capBodyMarker)
			assert.Equal(t, len(c.kept), len(kept), "cut position")
			assert.True(t, kept == c.kept, "exact retained prefix")
			assert.True(t, utf8.ValidString(got), "valid UTF-8")
			assert.NotContains(t, got, "�", "no replacement glyph")
			assert.LessOrEqual(t, len(got), limit+len(capBodyMarker), "byte budget plus marker")
			assert.Greater(t, len(kept), limit-utf8.UTFMax, "cuts back at most one character")
		})
	}
}

func TestCapBodyEdgeCases(t *testing.T) {
	assert.Equal(t, "", capBody("", 0), "empty input is never marked")
	assert.Equal(t, capBodyMarker, capBody("界", 0))
	assert.Equal(t, capBodyMarker, capBody("abc", -1), "a negative limit does not panic")
	assert.Equal(t, "a"+capBodyMarker, capBody("a界", 2), "a split character is dropped whole")
	assert.Equal(t, "a界", capBody("a界", 4), "exactly at the limit")
	assert.Equal(t, "\xff"+capBodyMarker, capBody("\xff\xfe\xfd", 1), "invalid bytes are kept as they are")
}

// TestRenderWebhookResponseCapsLargeBodies checks the renderer: large JSON
// and non-JSON responses are both capped on a rune boundary.
func TestRenderWebhookResponseCapsLargeBodies(t *testing.T) {
	big := strings.Repeat("界", 100000) // 300,000 bytes
	jsonBody, err := json.Marshal([]string{big})
	require.NoError(t, err)

	cases := []struct {
		name string
		body []byte
	}{
		{"non-JSON", []byte(big)},
		{"JSON", jsonBody},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := renderWebhookResponse(&models.WebhookResponse{
				StatusCode: http.StatusOK, Status: "200 OK", Method: "POST", URL: "http://n8n/webhook/x", Body: c.body,
			}, 80)
			assert.True(t, utf8.ValidString(out), "valid UTF-8")
			assert.NotContains(t, out, "�", "no replacement glyph")
			require.True(t, strings.HasSuffix(out, capBodyMarker), "capped")

			_, body, ok := strings.Cut(out, "\n\n")
			require.True(t, ok)
			assert.LessOrEqual(t, len(body), maxOutputBytes+len(capBodyMarker), "byte budget plus marker")
			kept := strings.TrimSuffix(body, capBodyMarker)
			assert.Greater(t, len(kept), maxOutputBytes-utf8.UTFMax, "cuts back at most one character")
		})
	}

	small := renderWebhookResponse(&models.WebhookResponse{
		StatusCode: http.StatusOK, Status: "200 OK", Body: []byte(`{"ok":"界"}`),
	}, 80)
	assert.True(t, strings.HasSuffix(small, "{\n  \"ok\": \"界\"\n}"), "small JSON is indented and not capped")
}
