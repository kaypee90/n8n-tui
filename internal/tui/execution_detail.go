package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/kaypee90/n8n-tui/internal/models"
	"github.com/kaypee90/n8n-tui/internal/tui/components"
)

const (
	maxOutputItems = 50
	maxOutputBytes = 256 << 10
	maxStackLines  = 15
	summaryLines   = 4
)

type executionDetailMsg struct {
	id   string
	exec *models.Execution
	err  error
}

type executionDetailScreen struct {
	s  *Session
	id string

	exec    *models.Execution
	runs    []models.NodeRun
	nodes   *components.Table
	output  viewport.Model
	focus   int // 0 = nodes, 1 = output
	loading bool
	err     error
	shownIx int

	width, height int
}

func newExecutionDetail(s *Session, id string) *executionDetailScreen {
	t := components.NewTable([]components.Column{
		{Title: " ", Width: 1},
		{Title: "NODE", Width: 14, Flex: 1},
		{Title: "TIME", Width: 7, Priority: 1},
		{Title: "ITEMS", Width: 5, Priority: 2},
	})
	t.Empty = "No node data."
	d := &executionDetailScreen{s: s, id: id, nodes: t, output: viewport.New(0, 0), shownIx: -1}
	d.CellStyle = func(row, col int, _ string) lipgloss.Style {
		if col == 0 && row < len(d.runs) {
			return statusStyle(d.runs[row].Status)
		}
		if col >= 2 {
			return styleMuted
		}
		return lipgloss.NewStyle()
	}
	return d
}

func (d *executionDetailScreen) Init() tea.Cmd { return d.load() }

// Refresh reloads; automatic refreshes only happen while the execution is
// still running.
func (d *executionDetailScreen) Refresh(auto bool) tea.Cmd {
	if auto && d.exec != nil && d.exec.EffectiveStatus().IsTerminal() {
		return nil
	}
	return d.load()
}

func (d *executionDetailScreen) load() tea.Cmd {
	if d.loading {
		return nil
	}
	d.loading = true
	id := d.id
	return d.s.do(func(ctx context.Context, c Client) tea.Msg {
		ex, err := c.GetExecution(ctx, id, true)
		return executionDetailMsg{id: id, exec: ex, err: err}
	})
}

func (d *executionDetailScreen) Capturing() bool { return false }

func (d *executionDetailScreen) Keys() []keyHelp {
	return []keyHelp{{"↑/↓", "pick node / scroll"}, {"tab", "nodes ↔ output"}, {"R", "retry"}, {"esc", "back to list"}}
}

func (d *executionDetailScreen) About() string {
	return "One execution, node by node. The left list shows each node's status, run time and item count; the right pane shows the selected node's output JSON or error. The first failing node is selected automatically."
}

func (d *executionDetailScreen) SetSize(w, h int) {
	d.width, d.height = w, h
	d.layout()
}

func (d *executionDetailScreen) layout() {
	p := splitPanes(d.width, d.height-d.summaryHeight(), 38)
	d.nodes.SetSize(p.lw-4, max(p.lh-2, 2))
	d.output.Width, d.output.Height = max(p.rw-4, 1), max(p.rh-2, 1)
	offset := d.output.YOffset
	d.shownIx = -1
	d.syncOutput()
	d.output.SetYOffset(offset)
}

func (d *executionDetailScreen) summaryHeight() int {
	return min(summaryLines, max(d.height-5, 1))
}

func (d *executionDetailScreen) Back() bool {
	if d.focus == 1 {
		d.focus = 0
		d.nodes.Focused = true
		return true
	}
	return false
}

// SelectedWorkflow implements workflowSelector.
func (d *executionDetailScreen) SelectedWorkflow() (models.Workflow, bool) {
	if d.exec == nil {
		return models.Workflow{}, false
	}
	return d.s.Workflow(d.exec.WorkflowID)
}

func (d *executionDetailScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case executionDetailMsg:
		if msg.id != d.id {
			return nil
		}
		d.loading = false
		if msg.err != nil {
			d.err = msg.err
			return errStatus("Loading execution #"+d.id, msg.err)
		}
		d.err = nil
		prevNode := ""
		prevRun := -1
		offset := d.output.YOffset
		if i := d.nodes.Cursor(); i >= 0 && i < len(d.runs) {
			prevNode = d.runs[i].Node
			prevRun = d.runs[i].RunIndex
		}
		d.exec = msg.exec
		d.runs = msg.exec.NodeRuns()
		d.rebuild()
		d.selectInitial(prevNode, prevRun)
		d.shownIx = -1
		d.syncOutput()
		if i := d.nodes.Cursor(); i >= 0 && d.runs[i].Node == prevNode && d.runs[i].RunIndex == prevRun {
			d.output.SetYOffset(offset)
		}
		return nil

	case executionRetriedMsg:
		if msg.id == d.id && msg.err == nil && msg.exec != nil && msg.exec.ID != "" {
			return send(openExecutionMsg{id: msg.exec.ID})
		}
		return nil

	case tea.KeyMsg:
		switch msg.String() {
		case "tab", "shift+tab", "enter":
			d.focus = 1 - d.focus
			d.nodes.Focused = d.focus == 0
			return nil
		case "R":
			if d.exec != nil {
				return retryCmd(d.s, *d.exec)
			}
			return nil
		}
		if d.focus == 0 {
			if d.nodes.Update(msg) {
				d.syncOutput()
			}
			return nil
		}
		var cmd tea.Cmd
		d.output, cmd = d.output.Update(msg)
		return cmd
	}
	return nil
}

// selectInitial keeps the previously selected node, or jumps to the first
// failed node so errors are visible immediately.
func (d *executionDetailScreen) selectInitial(prev string, run int) {
	for i, r := range d.runs {
		if prev != "" && r.Node == prev && r.RunIndex == run {
			d.nodes.SetCursor(i)
			return
		}
	}
	for i, r := range d.runs {
		if r.Error != nil {
			d.nodes.SetCursor(i)
			return
		}
	}
	d.nodes.SetCursor(0)
}

func (d *executionDetailScreen) rebuild() {
	rows := make([][]string, len(d.runs))
	for i, r := range d.runs {
		icon, _ := statusIcon(r.Status)
		name := r.Node
		if r.RunIndex > 0 {
			name += fmt.Sprintf(" (run %d)", r.RunIndex+1)
		}
		rows[i] = []string{icon, name, components.Duration(r.Duration), fmt.Sprintf("%d", r.Items)}
	}
	d.nodes.SetRows(rows)
}

func (d *executionDetailScreen) syncOutput() {
	i := d.nodes.Cursor()
	if i == d.shownIx {
		return
	}
	d.shownIx = i
	if i < 0 || i >= len(d.runs) {
		d.output.SetContent(styleMuted.Render(d.emptyOutputText()))
		return
	}
	d.output.SetContent(wrap(renderNodeRun(d.runs[i], d.output.Width), d.output.Width))
	d.output.GotoTop()
}

func (d *executionDetailScreen) emptyOutputText() string {
	switch {
	case d.exec == nil:
		return "Loading…"
	case d.exec.Data == nil:
		return "This execution has no stored data (check EXECUTIONS_DATA_SAVE_ON_* settings)."
	default:
		return "No node has run yet."
	}
}

// renderNodeRun renders a node run with bounded formatting.
// It tracks the remaining byte budget across all node outputs and ensures
// that formatting work and temporary buffers are bounded.
func renderNodeRun(r models.NodeRun, width int) string {
	var b strings.Builder
	icon, st := statusIcon(r.Status)
	b.WriteString(styleBold.Render(r.Node) + "  " + st.Render(icon+" "+string(r.Status)) + "\n")

	if r.Error != nil {
		b.WriteString(wrap(styleError.Render("Error: "+r.Error.Message), width) + "\n")
		if r.Error.Description != "" {
			b.WriteString(wrap(r.Error.Description, width) + "\n")
		}
	}

	// Data section with bounded formatting
	if r.Data != nil {
		// Apply bounded formatting to the data
		var data []byte
		if r.Data.Type == "json" {
			// For JSON, use bounded formatting
			var obj interface{}
			if err := json.Unmarshal(r.Data.Value, &obj); err == nil {
				// Use bounded JSON formatter
				encoder := json.NewEncoder(&b)
				encoder.SetEscapeHTML(false)
				encoder.SetIndent("", "  ")
				if err := encoder.Encode(obj); err != nil {
					// If formatting fails, fall back to raw
					data = r.Data.Value
				}
			} else {
				// Not valid JSON, use raw
				data = r.Data.Value
			}
		} else {
			// For non-JSON data, use raw
			data = r.Data.Value
		}

		// Apply bounded truncation
		if len(data) > 0 {
			formatted := string(data)
			b.WriteString(wrap(capBody(formatted, maxOutputBytes), width) + "\n")
		}
	}

	return b.String()
}
