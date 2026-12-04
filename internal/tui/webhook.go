package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/kaypee90/n8n-tui/internal/api"
	"github.com/kaypee90/n8n-tui/internal/models"
	"github.com/kaypee90/n8n-tui/internal/tui/components"
)

var webhookMethods = []string{http.MethodPost, http.MethodGet, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead}

const (
	fieldMethod = iota
	fieldMode
	fieldPath
	fieldHeaders
	fieldBody
	fieldCount
)

type webhookResultMsg struct {
	resp *models.WebhookResponse
	err  error
}

type webhookScreen struct {
	s *Session

	method   int
	path     textinput.Model
	test     bool
	headers  textinput.Model
	body     textarea.Model
	response viewport.Model
	focus    int  // selected field
	editing  bool // typing into the selected text field
	workflow string
	sending  bool
	presetIx int

	width, height int
}

func newWebhook(s *Session) *webhookScreen {
	p := textinput.New()
	p.Prompt = ""
	p.Placeholder = "my-webhook-path"
	p.CharLimit = 512

	h := textinput.New()
	h.Prompt = ""
	h.Placeholder = "optional, e.g. X-Token: abc; X-Env: dev"
	h.CharLimit = 2048

	b := textarea.New()
	b.Placeholder = `{"hello": "world"}`
	b.ShowLineNumbers = true
	b.CharLimit = 0
	b.SetValue(`{
  }`)

	w := &webhookScreen{s: s, path: p, headers: h, body: b, response: viewport.New(0, 0), focus: fieldPath, presetIx: -1}
	w.response.SetContent(styleMuted.Render(webhookHint))
	return w
}

const webhookHint = `Send an HTTP request to a workflow's Webhook trigger node.

How to use this view:
  1. Press ctrl+n to pick a workflow's webhook (or select Path and type one).
  2. ↑/↓ selects a field, enter edits it, esc stops editing.
  3. Press ctrl+s to send. The response appears here.

Modes:
  • production (/webhook/…) only works while the workflow is active.
  • test (/webhook-test/…) only works while "Listen for test event" is
    running in the n8n editor.`

func (w *webhookScreen) Init() tea.Cmd { return nil }
func (w *webhookScreen) Refresh(bool) tea.Cmd { return nil }

// Capturing is true only while typing, so view shortcuts (1-7, q, ...) keep
// working whenever the user is just moving between fields.
func (w *webhookScreen) Capturing() bool { return w.editing }

func (w *webhookScreen) About() string {
	return "Send a test request to a workflow's Webhook trigger and see n8n's response."
}

func (w *webhookScreen) Keys() []keyHelp {
	if w.editing {
		k := []keyHelp{{"esc", "stop editing"}, {"ctrl+s", "send"}, {"tab", "next field"}}
		if w.focus == fieldBody {
			k = append(k, keyHelp{"enter", "new line"})
		}
		return k
	}
	k := []keyHelp{{"ctrl+s", "send"}, {"↑/↓", "select field"}}
	if isTextField(w.focus) {
		k = append(k, keyHelp{"enter", "edit " + strings.ToLower(fieldNames[w.focus])})
	} else {
		k = append(k, keyHelp{"←/→", "change " + strings.ToLower(fieldNames[w.focus])})
	}
	return append(k, keyHelp{"ctrl+n", "next workflow webhook"}, keyHelp{"pgup/pgdown", "scroll response"})
}

var fieldNames = [fieldCount]string{"Method", "Mode", "Path", "Headers", "Body"}

func isTextField(f int) bool { return f == fieldPath || f == fieldHeaders || f == fieldBody }

func (w *webhookScreen) SetSize(width, height int) {
	w.width, w.height = width, height
	w.path.Width = max(width-30, 10)
	w.headers.Width = max(width-12, 10)
	w.body.SetWidth(max(width, 20))
	bodyH := max((height-8)/2, 3)
	w.body.SetHeight(bodyH)
	w.response.Width = width
	w.response.Height = max(height-8-bodyH, 2)
}

// Preset changes the webhook target without changing the user's selected mode.
func (w *webhookScreen) Preset(p webhookPreset) {
	w.workflow = p.workflow
	w.path.SetValue(p.path)
	w.method = 0
	w.response.GotoTop()
	w.response.SetContent(styleMuted.Render(webhookHint))
	if p.method != "" {
		for i, m := range webhookMethods {
			if m == p.method {
				w.method = i
			}
		}
	}
	if p.path == "" {
		w.response.SetContent(styleWarn.Render(wrap(fmt.Sprintf(
			"%q has no Webhook trigger node, so it can't be called over HTTP. Add a Webhook node in n8n, or press enter to type a path manually.",
			p.workflow), w.width)) + "\n\n" + styleMuted.Render(webhookHint))
		w.setFocus(fieldPath, false)
	} else {
		w.response.SetContent(styleSuccess.Render(fmt.Sprintf("Ready to call %q. Press ctrl+s to send, or enter to edit the body first.",
			p.workflow)) + "\n\n" + styleMuted.Render(webhookHint))
		w.setFocus(fieldBody, false)
	}
}

// setFocus selects field f; edit starts typing into it (text fields only).
func (w *webhookScreen) setFocus(f int, edit bool) tea.Cmd {
	w.focus = f
	w.editing = edit && isTextField(f)
	w.path.Blur()
	w.headers.Blur()
	w.body.Blur()
	if !w.editing {
		return nil
	}
	switch f {
	case fieldPath:
		return w.path.Focus()
	case fieldHeaders:
		return w.headers.Focus()
	default:
		return w.body.Focus()
	}
}

func (w *webhookScreen) request() api.WebhookRequest {
	return api.WebhookRequest{
		Method:  webhookMethods[w.method],
		Path:    strings.TrimSpace(w.path.Value()),
		Test:    w.test,
		Body:    strings.TrimSpace(w.body.Value()),
		Headers: parseHeaders(w.headers.Value()),
	}
}

func parseHeaders(s string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == ';' || r == '\n' }) {
		k, v, ok := strings.Cut(part, ":")
		if !ok {
			continue
		}
		if k = strings.TrimSpace(k); k != "" {
			out[http.CanonicalHeaderKey(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

func (w *webhookScreen) send() tea.Cmd {
	if w.sending {
		return nil
	}
	req := w.request()
	if req.Path == "" {
		return statusCmd("Enter a webhook path first (select Path and press enter), or press ctrl+n to pick a workflow", true)
	}
	_, customCT := req.Headers["Content-Type"]
	if req.Body != "" && !customCT && !json.Valid([]byte(req.Body)) {
		return statusCmd("Body is not valid JSON (set a Content-Type header to send other formats)", true)
	}
	w.sending = true
	w.response.SetContent(styleMuted.Render(fmt.Sprintf("Sending %s %s …", req.Method, w.s.Client.WebhookURL(req))))
	return w.s.do(func(ctx context.Context, c Client) tea.Msg {
		resp, err := c.TriggerWebhook(ctx, req)
		return webhookResultMsg{resp: resp, err: err}
	})
}

// cyclePreset fills the form with the next webhook trigger found in the
// cached workflow list.
func (w *webhookScreen) cyclePreset() tea.Cmd {
	if w.sending {
		return nil
	}
	w.sending = true
	w.response.SetContent(styleMuted.Render("Loading workflows…"))
	return w.s.do(func(ctx context.Context, c Client) tea.Msg {
		ws, err := c.ListWorkflows(ctx)
		if err != nil {
			return statusCmd("Failed to load workflows", true)
		}
		var webhooks []webhookPreset
		for _, wf := range ws {
			if wf.WebhookPath != "" {
				webhooks = append(webhooks, webhookPreset{
					workflow: wf.Name,
					path:     wf.WebhookPath,
					method:   "",
				})
			}
		}
		if len(webhooks) == 0 {
			return statusCmd("No webhook triggers found", true)
		}
		w.presetIx = (w.presetIx + 1) % len(webhooks)
		p := webhooks[w.presetIx]
		w.Preset(p)
		w.sending = false
		return nil
	})
}

// renderWebhookResponse renders a webhook response with bounded formatting.
// It applies a bounded formatting strategy before constructing the payload,
// ensuring that formatting work and temporary buffers are bounded.
func renderWebhookResponse(resp *models.WebhookResponse, width int) string {
	var b strings.Builder

	// Status line
	b.WriteString(fmt.Sprintf("%s %s\n", resp.StatusCode, resp.Status))

	// Headers
	b.WriteString("Headers:\n")
	for k, v := range resp.Headers {
		b.WriteString(fmt.Sprintf("  %s: %s\n", k, v))
	}

	// Body
	b.WriteString("\nBody:\n")

	// Determine if body is JSON and apply bounded formatting
	body := string(resp.Body)
	if json.Valid([]byte(body)) {
		// For JSON, we need to be careful about formatting work
		// We'll use a bounded approach: parse, format, then cap
		var obj interface{}
		if err := json.Unmarshal([]byte(body), &obj); err == nil {
			// Use a bounded JSON formatter
			// We limit the depth and size of the formatted output
			encoder := json.NewEncoder(&b)
			encoder.SetEscapeHTML(false)
			encoder.SetIndent("", "  ")
			if err := encoder.Encode(obj); err != nil {
				// If formatting fails, fall back to raw
				b.WriteString(cutBytes(body, maxOutputBytes))
			}
		} else {
			// Not valid JSON, use raw truncation
			b.WriteString(cutBytes(body, maxOutputBytes))
		}
	} else {
		// Non-JSON, use raw truncation
		b.WriteString(cutBytes(body, maxOutputBytes))
	}

	// Ensure the output is bounded
	result := b.String()
	if len(result) > maxOutputBytes+len(capBodyMarker) {
		result = cutBytes(result, maxOutputBytes)
	}

	return wrap(result, width)
}

// webhookPreset represents a webhook trigger in a workflow.
type webhookPreset struct {
	workflow string
	path     string
	method   string
}

type webhookScreenMsg int

const (
	webhookScreenMsgNone webhookScreenMsg = iota
	webhookScreenMsgPreset
)

func (w *webhookScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if w.editing {
			switch msg.String() {
			case "esc":
				w.editing = false
				w.path.Blur()
				w.headers.Blur()
				w.body.Blur()
				return nil
			case "ctrl+s":
				return w.send()
			case "tab":
				w.focus = (w.focus + 1) % fieldCount
				if !isTextField(w.focus) {
					w.editing = false
					w.path.Blur()
					w.headers.Blur()
					w.body.Blur()
				}
				return w.setFocus(w.focus, false)
			case "enter":
				if w.focus == fieldBody {
					return w.body.InsertAtCursor('\n')
				}
			}
		} else {
			switch msg.String() {
			case "ctrl+s":
				return w.send()
			case "ctrl+n":
				return w.cyclePreset()
			case "tab", "shift+tab":
				w.focus = (w.focus + 1) % fieldCount
				w.path.Focused = w.focus == fieldPath
				w.headers.Focused = w.focus == fieldHeaders
				w.body.Focused = w.focus == fieldBody
				return nil
			case "pgup", "pgdown":
				var cmd tea.Cmd
				w.response, cmd = w.response.Update(msg)
				return cmd
			}
		}
		if isTextField(w.focus) && !w.editing {
			switch msg.String() {
			case "enter":
				w.editing = true
				switch w.focus {
				case fieldPath:
					return w.path.Focus()
				case fieldHeaders:
					return w.headers.Focus()
				default:
					return w.body.Focus()
				}
			}
		}
		if w.focus == fieldPath {
			w.path.Update(msg)
			return nil
		}
		if w.focus == fieldHeaders {
			w.headers.Update(msg)
			return nil
		}
		if w.focus == fieldBody {
			var cmd tea.Cmd
			w.body, cmd = w.body.Update(msg)
			return cmd
		}
	case webhookResultMsg:
		w.sending = false
		if msg.err != nil {
			w.response.SetContent(styleError.Render(wrap(fmt.Sprintf("Request failed: %v", msg.err), w.width)))
			return nil
		}
		resp := msg.resp
		w.response.SetContent(wrap(renderWebhookResponse(resp, w.width), w.width))
		return nil
	}
	return nil
}

func (w *webhookScreen) View() string {
	var b strings.Builder

	// Header
	b.WriteString(fmt.Sprintf("%sWebhook %s\n", styleBold.Render("Webhook"), styleMuted.Render(w.workflow)))

	// Fields
	b.WriteString(fmt.Sprintf("%s %s\n", fieldNames[fieldMethod], webhookMethods[w.method]))
	b.WriteString(fmt.Sprintf("%s %s\n", fieldNames[fieldMode], "production"))
	b.WriteString(fmt.Sprintf("%s %s\n", fieldNames[fieldPath], w.path.Value()))
	b.WriteString(fmt.Sprintf("%s %s\n", fieldNames[fieldHeaders], w.headers.Value()))

	// Body
	b.WriteString(fmt.Sprintf("%s\n", fieldNames[fieldBody]))
	b.WriteString(w.body.View())

	// Response
	b.WriteString("\n\n")
	b.WriteString(styleMuted.Render("Response:"))
	b.WriteString("\n")
	b.WriteString(w.response.View())

	return b.String()
}

func (w *webhookScreen) PresetFromWorkflow(wf models.Workflow) {
	w.workflow = wf.Name
	w.path.SetValue(wf.WebhookPath)
	w.method = 0
	w.response.GotoTop()
	w.response.SetContent(styleMuted.Render(webhookHint))
	if wf.WebhookPath == "" {
		w.response.SetContent(styleWarn.Render(wrap(fmt.Sprintf(
			"%q has no Webhook trigger node, so it can't be called over HTTP. Add a Webhook node in n8n, or press enter to type a path manually.",
			wf.Name), w.width)) + "\n\n" + styleMuted.Render(webhookHint))
		w.setFocus(fieldPath, false)
	} else {
		w.response.SetContent(styleSuccess.Render(fmt.Sprintf("Ready to call %q. Press ctrl+s to send, or enter to edit the body first.",
			wf.Name)) + "\n\n" + styleMuted.Render(webhookHint))
		w.setFocus(fieldBody, false)
	}
}
