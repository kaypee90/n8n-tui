package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kaypee90/n8n-tui/internal/models"
)

func stdIndent(t *testing.T, src string) string {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, json.Indent(&buf, []byte(src), "", "  "))
	return buf.String()
}

// TestIndentBoundedMatchesJSONIndent pins the formatter to json.Indent's
// output when the limit is not reached.
func TestIndentBoundedMatchesJSONIndent(t *testing.T) {
	samples := []string{
		`{}`, `[]`, `"x"`, `42`, `true`, `null`,
		`{"a":1,"b":[1,2,{"c":null}],"d":{}}`,
		`[[],{},[[]],{"e":[]}]`,
		" { \"a\" :\n\t[ 1 , 2 ] ,\r\n \"b\" : { } } ",
		"[1]\n\t ",
		`{"brackets in strings":"{[,:]}","escaped":"quote \" backslash \\ end","unicode":"界😀é"}`,
		`[-1.5e10,0,"\\",""]`,
	}
	for _, s := range samples {
		got, cut := indentBounded([]byte(s), 1<<20)
		assert.False(t, cut, s)
		assert.Equal(t, stdIndent(t, s), got, s)
	}
}

// TestIndentBoundedStopsAtLimit checks that formatting stops once the
// limit is reached, and that the kept part is exactly json.Indent's prefix.
func TestIndentBoundedStopsAtLimit(t *testing.T) {
	nested := strings.Repeat("[", 300) + strings.Repeat("]", 300) // ~180 KB indented
	full := stdIndent(t, nested)
	for _, limit := range []int{0, 1, 999, 1000, len(full) - 1} {
		got, cut := indentBounded([]byte(nested), limit)
		assert.True(t, cut, "limit %d", limit)
		assert.Equal(t, full[:limit], got, "limit %d", limit)
	}
	got, cut := indentBounded([]byte(nested), len(full))
	assert.False(t, cut, "exactly the formatted size")
	assert.Equal(t, full, got)

	// A cut inside a multibyte character drops the whole character.
	s := `["` + strings.Repeat("界", 100) + `"]`
	full = stdIndent(t, s)
	prefix := len("[\n  \"") // 5 bytes, then 3-byte characters
	got, cut = indentBounded([]byte(s), prefix+4)
	assert.True(t, cut)
	assert.Equal(t, full[:prefix+3], got)
	assert.True(t, utf8.ValidString(got))
}

func TestFormatPayload(t *testing.T) {
	t.Run("invalid JSON is shown as is", func(t *testing.T) {
		got, cut := formatPayload([]byte("not {json}"), 100)
		assert.Equal(t, "not {json}", got)
		assert.False(t, cut)
	})
	t.Run("oversized JSON is a raw preview", func(t *testing.T) {
		raw := []byte(`["` + strings.Repeat("x", maxFormatInput) + `"]`)
		got, cut := formatPayload(raw, 10)
		assert.True(t, cut)
		assert.Equal(t, `["xxxxxxxx`, got, "not indented")
	})
	t.Run("negative limit", func(t *testing.T) {
		got, cut := formatPayload([]byte(`{"a":1}`), -5)
		assert.Equal(t, "", got)
		assert.True(t, cut)
	})
	t.Run("deep nesting stays bounded", func(t *testing.T) {
		// 9,000 levels (under encoding/json's nesting limit of 10,000, so it
		// is formatted rather than previewed): fully indented ~160 MB.
		raw := []byte(strings.Repeat("[", 9000) + strings.Repeat("]", 9000))
		got, cut := formatPayload(raw, 4096)
		assert.True(t, cut)
		assert.Len(t, got, 4096)
	})
}

// cutMarker is how a cut item ends in renderNodeRun's output. The bare
// capBodyMarker would also match the "… N more item(s)" line.
const cutMarker = capBodyMarker + "\n"

// TestFormatPayloadBoundsAllocation checks the formatting work, not only
// its output: indenting 9,000 nested arrays in full would allocate ~160 MB.
func TestFormatPayloadBoundsAllocation(t *testing.T) {
	raw := []byte(strings.Repeat("[", 9000) + strings.Repeat("]", 9000))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got, cut := formatPayload(raw, maxOutputBytes)
	runtime.ReadMemStats(&after)
	require.True(t, cut)
	require.Len(t, got, maxOutputBytes)
	assert.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(16<<20), "allocation is bounded by the limit, not the formatted size")
}

// jsonString is a JSON string item of exactly n bytes.
func jsonString(n int, fill string) json.RawMessage {
	return json.RawMessage(`"` + strings.Repeat(fill, (n-2)/len(fill)) + `"`)
}

func nodeRun(items ...json.RawMessage) models.NodeRun {
	return models.NodeRun{Node: "Node", Status: models.StatusSuccess, Items: len(items), Output: items}
}

// TestRenderNodeRunSharesBudget covers issue #5: all output items of a node
// share one maxOutputBytes payload budget.
func TestRenderNodeRunSharesBudget(t *testing.T) {
	const kib = 1 << 10
	payload := func(out string) int { return strings.Count(out, "x") }

	t.Run("two 160 KiB items", func(t *testing.T) {
		out := renderNodeRun(nodeRun(jsonString(160*kib, "x"), jsonString(160*kib, "x")), 0)
		assert.LessOrEqual(t, payload(out), maxOutputBytes)
		assert.Greater(t, payload(out), maxOutputBytes-4)
		assert.Contains(t, out, "[1] ", "the second item gets the remaining budget")
		assert.Contains(t, out, cutMarker)
	})
	t.Run("exact budget", func(t *testing.T) {
		out := renderNodeRun(nodeRun(jsonString(maxOutputBytes, "x"), jsonString(10, "x")), 0)
		assert.Equal(t, maxOutputBytes-2, payload(out), "first item whole")
		assert.NotContains(t, out, cutMarker)
		assert.Contains(t, out, "… 1 more item(s) not shown")
	})
	t.Run("one byte over budget", func(t *testing.T) {
		out := renderNodeRun(nodeRun(jsonString(maxOutputBytes+1, "x")), 0)
		assert.Equal(t, maxOutputBytes-1, payload(out))
		assert.Contains(t, out, cutMarker)
	})
	t.Run("single huge item", func(t *testing.T) {
		out := renderNodeRun(nodeRun(jsonString(maxFormatInput+kib, "x")), 0)
		assert.Equal(t, maxOutputBytes-1, payload(out), "raw preview: opening quote plus x")
		assert.Contains(t, out, cutMarker)
	})
	t.Run("many items fill the budget", func(t *testing.T) {
		var items []json.RawMessage
		for i := 0; i < 40; i++ {
			items = append(items, jsonString(10*kib, "x"))
		}
		out := renderNodeRun(nodeRun(items...), 0)
		assert.LessOrEqual(t, payload(out), maxOutputBytes)
		assert.Contains(t, out, "[25] ")
		assert.Contains(t, out, "… 14 more item(s) not shown")
	})
	t.Run("many small items hit the item limit", func(t *testing.T) {
		var items []json.RawMessage
		for i := 0; i < maxOutputItems+10; i++ {
			items = append(items, json.RawMessage(`{"a":1}`))
		}
		out := renderNodeRun(nodeRun(items...), 0)
		assert.Contains(t, out, fmt.Sprintf("[%d] ", maxOutputItems-1))
		assert.NotContains(t, out, fmt.Sprintf("[%d] ", maxOutputItems))
		assert.Contains(t, out, "… 10 more item(s) not shown")
		assert.NotContains(t, out, cutMarker)
	})
	t.Run("multibyte items stay valid UTF-8", func(t *testing.T) {
		out := renderNodeRun(nodeRun(jsonString(160*kib, "界"), jsonString(160*kib, "😀")), 0)
		assert.True(t, utf8.ValidString(out))
		assert.NotContains(t, out, "�")
	})
	t.Run("deeply nested item", func(t *testing.T) {
		deep := json.RawMessage(strings.Repeat("[", 9000) + strings.Repeat("]", 9000))
		out := renderNodeRun(nodeRun(deep, json.RawMessage(`{"a":1}`)), 0)
		assert.Less(t, len(out), maxOutputBytes+kib, "indentation is bounded too")
		assert.Contains(t, out, cutMarker)
		assert.Contains(t, out, "… 1 more item(s) not shown")
	})
}

// TestRenderWebhookResponseBoundsFormatting checks the webhook view uses
// the same bounded formatter: deep nesting and oversized JSON stay within
// the payload budget.
func TestRenderWebhookResponseBoundsFormatting(t *testing.T) {
	for name, body := range map[string]string{
		"deeply nested JSON": strings.Repeat("[", 9000) + strings.Repeat("]", 9000),
		"oversized JSON":     `["` + strings.Repeat("y", maxFormatInput) + `"]`,
	} {
		t.Run(name, func(t *testing.T) {
			out := renderWebhookResponse(&models.WebhookResponse{
				StatusCode: http.StatusOK, Status: "200 OK", Body: []byte(body),
			}, 80)
			_, payload, ok := strings.Cut(out, "\n\n")
			require.True(t, ok)
			assert.LessOrEqual(t, len(payload), maxOutputBytes+len(capBodyMarker))
			assert.True(t, strings.HasSuffix(payload, capBodyMarker))
		})
	}
}
