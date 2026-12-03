package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/kaypee90/n8n-tui/internal/api"
	"github.com/kaypee90/n8n-tui/internal/models"
	"github.com/kaypee90/n8n-tui/internal/tui/components"
)

const (
	executionsPageSize = 50
	maxAutoRefreshRows = 250
)

type (
	executionsMsg struct {
		reqID  int
		page   models.Page[models.Execution]
		append bool
		err    error
	}
	executionDeletedMsg struct {
		id  string
		err error
	}
	executionRetriedMsg struct {
		id   string
		exec *models.Execution
		err  error
	}
)

type executionsScreen struct {
	s *Session

	rows        []models.Execution
	table       *components.Table
	workflowID  string
	statusIdx   int // -1 = all, otherwise index into models.FilterableStatuses
	nextCursor  string
	reqID       int
	loading     bool
	loadingMore bool
	loaded      bool
	err         error

	width, height int
}

func newExecutions(s *Session) *executionsScreen {
	t := components.NewTable([]components.Column{{Title: "ID", Width: 8}, {Title: "STATUS", Width: 11}, {Title: "WORKFLOW", Width: 16, Flex: 1}, {Title: "MODE", Width: 9, Priority: 2}, {Title: "STARTED", Width: 19, Priority: 3}, {Title: "DURATION", Width: 9, Priority: 1}})
	t.Empty = "No executions found."
	e := &executionsScreen{s: s, table: t, statusIdx: -1}
	t.CellStyle = func(row, col int, _ string) lipgloss.Style {
		switch col {
		case 1:
			if row < len(e.rows) {
				return statusStyle(e.rows[row].EffectiveStatus())
			}
		case 0, 3, 4:
			return styleMuted
		}
		return lipgloss.NewStyle()
	}
	return e
}

func (e *executionsScreen) Init() tea.Cmd { return e.load(false) }

func (e *executionsScreen) Refresh(auto bool) tea.Cmd { return e.load(auto) }

func (e *executionsScreen) Capturing() bool { return false }

func (e *executionsScreen) Keys() []keyHelp {
	keys := []keyHelp{{"enter", "inspect"}, {"f", "filter by status"}}
	if e.workflowID != "" {
		keys = append(keys, keyHelp{"a", "show all workflows"})
	}
	return append(keys, keyHelp{"R", "retry failed run"}, keyHelp{"d", "delete"}, keyHelp{"r", "refresh"})
}

func (e *executionsScreen) About() string { return "Past and running executions (workflow runs), newest first. Press enter on one to see what every node did. Older runs load as you scroll down." }

func (e *executionsScreen) SetSize(w, h int) { e.width, e.height = w, h; e.table.SetSize(w-4, h-3) }

func (e *executionsScreen) SetWorkflowFilter(id string) tea.Cmd {
	if id == e.workflowID && e.loaded { return nil }
	e.workflowID = id
	e.reset()
	return e.load(false)
}

func (e *executionsScreen) reset() {
	e.rows = nil
	e.nextCursor = ""
	e.loaded = false
	e.loading = false
	e.loadingMore = false
	e.err = nil
	e.table.SetRows(nil)
	e.table.SetCursor(0)
}

func (e *executionsScreen) filter() api.ExecutionFilter {
	f := api.ExecutionFilter{WorkflowID: e.workflowID, Limit: executionsPageSize}
	if e.statusIdx >= 0 { f.Status = models.FilterableStatuses[e.statusIdx] }
	return f
}

func (e *executionsScreen) load(auto bool) tea.Cmd {
	if auto && (e.loading || e.loadingMore || len(e.rows) > maxAutoRefreshRows) { return nil }
	e.reqID++
	e.loading = true
	e.loadingMore = false
	f := e.filter()
	if auto && len(e.rows) > f.Limit { f.Limit = min(len(e.rows), maxAutoRefreshRows) }
	id := e.reqID
	return e.s.do(func(ctx context.Context, c Client) tea.Msg {
		page, err := c.ListExecutions(ctx, f)
		return executionsMsg{reqID: id, page: page, err: err}
	})
}

func (e *executionsScreen) loadMore() tea.Cmd {
	if e.nextCursor == "" || e.loadingMore || e.loading { return nil }
	e.loadingMore = true
	f := e.filter()
	f.Cursor = e.nextCursor
	id := e.reqID
	return e.s.do(func(ctx context.Context, c Client) tea.Msg {
		page, err := c.ListExecutions(ctx, f)
		return executionsMsg{reqID: id, page: page, append: true, err: err}
	})
}

func (e *executionsScreen) selected() (models.Execution, bool) {
	i := e.table.Cursor()
	if i < 0 || i >= len(e.rows) { return models.Execution{}, false }
	return e.rows[i], true
}

func (e *executionsScreen) SelectedWorkflow() (models.Workflow, bool) {
	ex, ok := e.selected()
	if !ok { return models.Workflow{}, false }
	return e.s.Workflow(ex.WorkflowID)
}

func (e *executionsScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case executionsMsg:
		if msg.reqID != e.reqID { return nil }
		if msg.append { e.loadingMore = false } else { e.loading = false }
		if msg.err != nil { e.err = msg.err; return errStatus("Loading executions", msg.err) }
		recovered := e.err != nil
		e.err = nil
		e.loaded = true
		sel, hadSel := e.selected()
		if msg.append { e.rows = append(e.rows, msg.page.Data...) } else { e.rows = msg.page.Data }
		e.nextCursor = msg.page.NextCursor
		e.rebuild()
		if hadSel {
			for i, r := range e.rows { if r.ID == sel.ID { e.table.SetCursor(i); break } }
		}
		if recovered { return statusCmd("Executions refreshed · connection restored", false) }
		return nil

	case executionDeletedMsg:
		if msg.err != nil { return errStatus("Deleting execution", msg.err) }
		for i, r := range e.rows { if r.ID == msg.id { e.rows = append(e.rows[:i], e.rows[i+1:]...); break } }
		e.rebuild()
		return statusCmd("Deleted execution #"+msg.id, false)

	case executionRetriedMsg:
		if msg.err != nil {
			if api.IsNotFound(msg.err) {
				// 404 means execution missing or inaccessible, not unsupported version
				return statusCmd("Execution not found or inaccessible: "+msg.err.Error(), true)
			}
			if api.IsUnsupported(msg.err) {
				return statusCmd("Retry is not supported by this n8n version", true)
			}
			return errStatus("Retrying execution", msg.err)
		}
		text := "Retried execution #" + msg.id
		if msg.exec != nil && msg.exec.ID != "" { text += " → #" + msg.exec.ID }
		return tea.Batch(statusCmd(text, false), e.load(true))

	case workflowsMsg:
		e.rebuild()
		return nil

	case tea.KeyMsg:
		if e.table.Update(msg) {
			if e.table.AtBottom() { return e.loadMore() }
			return nil
		}
		return e.handleKey(msg)
	}
	return nil
}

func (e *executionsScreen) handleKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "R":
		if ex, ok := e.selected(); ok {
			return e.s.do(func(ctx context.Context, c Client) tea.Msg {
				exec, err := c.RetryExecution(ctx, ex.ID, false)
				return executionRetriedMsg{id: ex.ID, exec: exec, err: err}
			})
		}
	}
	return nil
}

// rebuild updates the table rows based on e.rows.
func (e *executionsScreen) rebuild() {
	rows := make([][]string, len(e.rows))
	for i, r := range e.rows {
		rows[i] = []string{r.ID, string(r.EffectiveStatus()), r.WorkflowID, string(r.Mode), r.Started.Format(time.RFC3339), r.Duration.String()}
	}
	e.table.SetRows(rows)
}

// Helper functions omitted for brevity (min, statusStyle, styleMuted, errStatus, statusCmd, etc.)
