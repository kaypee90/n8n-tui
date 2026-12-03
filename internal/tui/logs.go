package tui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/kaypee90/n8n-tui/internal/api"
	"github.com/kaypee90/n8n-tui/internal/models"
	"github.com/kaypee90/n8n-tui/internal/tui/components"
)

const (
	logPollLimit       = 30
	maxLogLines        = 2000
	maxDetailFetches   = 8
	logTimestampFormat = "15:04:05"
)

type (
	logTickMsg struct{}
	logPollMsg struct {
		execs   []models.Execution
		details map[string]*models.Execution
		gone    []string
		// attempted lists the executions whose details were requested on
		// poll seq; the update loop records them in lastAttempt.
		attempted []string
		seq       int
		err       error
	}
)

// logsScreen streams execution events by polling GET /executions and the
// details of in-flight executions. n8n's public API has no push channel, so
// polling at refresh_interval is the documented mitigation.
type logsScreen struct {
	s *Session

	view  viewport.Model
	lines []string
	// wrapped holds lines wrapped to wrapWidth, so a render only joins them.
	wrapped   []string
	wrapWidth int
	follow    bool
	paused    bool
	started   bool
	polling   bool
	baseline  bool
	lastErr   string

	seen     map[string]models.ExecutionStatus
	nodeSeen map[string]map[string]bool
	// lastAttempt is the fair detail-fetch scheduler: it records the poll
	// sequence number of the last detail request per execution. Only mutated
	// from the update loop; poll passes a snapshot to its command goroutine.
	lastAttempt map[string]int
	pollSeq     int

	width, height int
}

func newLogs(s *Session) *logsScreen {
	return &logsScreen{
		s:           s,
		view:        viewport.New(0, 0),
		follow:      true,
		seen:        map[string]models.ExecutionStatus{},
		nodeSeen:    map[string]map[string]bool{},
		lastAttempt: map[string]int{},
	}
}

func (l *logsScreen) Init() tea.Cmd {
	l.started = true
	l.appendLine(styleMuted.Render(fmt.Sprintf("— watching %s for executions every %s. New runs appear here as they start, "+
		"with one line per finished node. Run a workflow (t on the Workflows view) to see it in action. —",
		l.s.Instance.Name, l.s.Config.RefreshInterval)))
	return l.poll()
}

// Refresh: the log stream has its own polling loop that keeps running while
// other views are shown, so only manual refreshes trigger an extra poll.
func (l *logsScreen) Refresh(auto bool) tea.Cmd {
	if auto {
		return nil
	}
	return l.poll()
}

func (l *logsScreen) Capturing() bool { return false }

func (l *logsScreen) Keys() []keyHelp {
	pause := "pause"
	if l.paused {
		pause = "resume"
	}
	return []keyHelp{{"p", pause}, {"x", "clear"}, {"↑/↓", "scroll"}, {"G", "jump to newest"}}
}

func (l *logsScreen) About() string {
	return "A live feed of executions as they start, as each node finishes, and when they succeed or fail. It checks n8n every refresh interval and keeps running while you use other views."
}

func (l *logsScreen) SetSize(w, h int) {
	l.width, l.height = w, h
	l.view.Width = w
	l.view.Height = max(h-1, 1)
	if w != l.wrapWidth {
		l.wrapWidth = w
		l.wrapped = make([]string, len(l.lines))
		for i, line := range l.lines {
			l.wrapped[i] = wrap(line, w)
		}
	}
	l.render()
}

func (l *logsScreen) scheduleTick() tea.Cmd {
	gen := l.s.gen
	return tea.Tick(l.s.Config.RefreshInterval, func(time.Time) tea.Msg {
		return envelope{gen: gen, msg: logTickMsg{}}
	})
}

func (l *logsScreen) poll() tea.Cmd {
	if l.polling {
		return nil
	}
	l.polling = true
	l.pollSeq++
	// Snapshot state for the command goroutine.
	known := make(map[string]bool, len(l.seen))
	var track []string
	for id, st := range l.seen {
		known[id] = true
		if !st.IsTerminal() {
			track = append(track, id)
		}
	}
	attempted := make(map[string]int, len(l.lastAttempt))
	for id, n := range l.lastAttempt {
		attempted[id] = n
	}
	first := !l.baseline
	seq := l.pollSeq
	return l.s.do(func(ctx context.Context, c Client) tea.Msg {
		page, err := c.ListExecutions(ctx, api.ExecutionFilter{Limit: logPollLimit})
		if err != nil {
			return logPollMsg{err: err}
		}
		// Fetch node data for in-flight executions, for ones in flight on the
		// previous poll (to emit their final node runs), and for executions
		// that appeared since the previous poll.
		want := map[string]bool{}
		for _, id := range track {
			want[id] = true
		}
		for _, ex := range page.Data {
			if !ex.EffectiveStatus().IsTerminal() || (!first && !known[ex.ID]) {
				want[ex.ID] = true
			}
		}
		details, gone, selected := fetchDetails(ctx, c, want, page.Data, attempted)
		return logPollMsg{execs: page.Data, details: details, gone: gone, attempted: selected, seq: seq}
	})
}

// fetchDetails picks up to maxDetailFetches executions fairly: the longer an
// execution has waited since its last detail request, the sooner it is
// served. Every tracked execution is fetched within
// ceil(tracked/maxDetailFetches) polls, even while newer executions keep
// arriving. Executions whose detail endpoint returns 404 are reported in
// gone so the update loop can forget them; transient failures keep their
// tracked state. It returns the selected IDs so the update loop can record
// the attempts; attempted is a read-only snapshot.
func fetchDetails(ctx context.Context, c Client, want map[string]bool, order []models.Execution, attempted map[string]int) (map[string]*models.Execution, []string, []string) {
	// Candidates in a deterministic order: the list page first (newest),
	// then tracked executions that fell off the page, sorted by ID.
	var ids []string
	for _, ex := range order {
		if want[ex.ID] {
			ids = append(ids, ex.ID)
			delete(want, ex.ID)
		}
	}
	var off []string
	for id := range want {
		off = append(off, id)
	}
	sort.Strings(off)
	ids = append(ids, off...)

	// Fair scheduling: least recently attempted first; ties keep the
	// deterministic candidate order. The caller records an attempt for every
	// selected ID, including ones that fail, so a failing subset cannot
	// monopolize the request budget.
	selected := ids
	if len(selected) > maxDetailFetches {
		sort.SliceStable(selected, func(i, j int) bool {
			return attempted[selected[i]] < attempted[selected[j]]
		})
		selected = selected[:maxDetailFetches]
	}

	out := make(map[string]*models.Execution, len(selected))
	goneSet := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, id := range selected {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ex, err := c.GetExecution(ctx, id, true)
			if err != nil {
				if api.IsNotFound(err) {
					mu.Lock()
					goneSet[id] = true
					mu.Unlock()
				}
				return
			}
			mu.Lock()
			out[id] = ex
			mu.Unlock()
		}()
	}
	wg.Wait()
	var gone []string
	for id := range goneSet {
		gone = append(gone, id)
	}
	sort.Strings(gone)
	return out, gone, selected
}

func (l *logsScreen) Update(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case logTickMsg:
		if l.paused {
			return l.scheduleTick()
		}
		return l.poll()

	case logPollMsg:
		l.polling = false
		next := l.scheduleTick()
		if msg.err != nil {
			if e := msg.err.Error(); e != l.lastErr {
				l.lastErr = e
				l.appendLine(l.stamp(l.s.Now()) + styleError.Render("✖ poll failed: "+e))
				l.render()
			}
			return next
		}
		if l.lastErr != "" {
			l.lastErr = ""
			l.appendLine(l.stamp(l.s.Now()) + styleSuccess.Render("✔ connection restored"))
		}
		// Record attempts before ingest, so executions it forgets (404s,
		// finished and off the page) are dropped from lastAttempt too.
		for _, id := range msg.attempted {
			l.lastAttempt[id] = msg.seq
		}
		l.ingest(msg.execs, msg.details, msg.gone)
		l.render()
		return next

	case tea.KeyMsg:
		switch msg.String() {
		case "p":
			l.paused = !l.paused
			if l.paused {
				l.appendLine(styleMuted.Render("— paused —"))
			} else {
				l.appendLine(styleMuted.Render("— resumed —"))
			}
			l.render()
			return nil
		case "x":
			l.lines, l.wrapped = nil, nil
			l.render()
			return nil
		case "G", "end":
			l.follow = true
			l.view.GotoBottom()
			return nil
		}
		var cmd tea.Cmd
		l.view, cmd = l.view.Update(msg)
		l.follow = l.view.AtBottom()
		return cmd
	}
	return nil
}

// ingest diffs a poll result against what has been seen and emits events.
// gone holds executions whose detail fetch returned 404: they were deleted
// or pruned and are forgotten. Executions that failed for any other reason
// keep their tracked state and are retried on a later poll.
func (l *logsScreen) ingest(execs []models.Execution, details map[string]*models.Execution, gone []string) {
	current := make(map[string]bool, len(execs))
	for i := len(execs) - 1; i >= 0; i-- { // oldest first
		ex := execs[i]
		current[ex.ID] = true
		if d, ok := details[ex.ID]; ok && d != nil {
			ex.Data = d.Data
			if d.Status != "" {
				ex.Status = d.Status
			}
			ex.StoppedAt = d.StoppedAt
		}
		st := ex.EffectiveStatus()
		prev, known := l.seen[ex.ID]
		l.seen[ex.ID] = st

		if !l.baseline {
			if !st.IsTerminal() {
				l.emitStarted(ex, "already running")
				l.emitNodes(ex)
			} else {
				l.markNodesSeen(ex)
			}
			continue
		}
		switch {
		case !known:
			l.emitStarted(ex, "started")
			l.emitNodes(ex)
			if st.IsTerminal() || st == models.StatusWaiting {
				l.emitStatus(ex)
			}
		case prev != st:
			l.emitNodes(ex)
			l.emitStatus(ex)
		case !st.IsTerminal():
			l.emitNodes(ex)
		}
	}
	// Tracked executions that dropped off the first page but were fetched.
	for id, d := range details {
		if current[id] || d == nil {
			continue
		}
		if prev, ok := l.seen[id]; ok && prev != d.EffectiveStatus() {
			l.emitNodes(*d)
			l.emitStatus(*d)
		}
		l.seen[id] = d.EffectiveStatus()
		current[id] = !d.EffectiveStatus().IsTerminal()
	}
	// Forget executions confirmed gone (404): deleted or pruned from n8n.
	for _, id := range gone {
		delete(l.seen, id)
		delete(l.nodeSeen, id)
		delete(l.lastAttempt, id)
	}
	// Forget executions that are no longer listed and are finished.
	for id, st := range l.seen {
		if !current[id] && st.IsTerminal() {
			delete(l.seen, id)
			delete(l.nodeSeen, id)
			delete(l.lastAttempt, id)
		}
	}
	l.baseline = true
}

func (l *logsScreen) stamp(t time.Time) string {
	return styleMuted.Render(t.Local().Format(logTimestampFormat) + "  ")
}

func (l *logsScreen) execLabel(ex models.Execution) string {
	return styleMuted.Render("#"+ex.ID) + " " + styleBold.Render(l.s.WorkflowName(ex.WorkflowID))
}

func (l *logsScreen) emitStarted(ex models.Execution, verb string) {
	t := l.s.Now()
	if ex.StartedAt != nil {
		t = *ex.StartedAt
	}
	l.appendLine(l.stamp(t) + styleInfo.Render("▶ ") + l.execLabel(ex) + styleMuted.Render(fmt.Sprintf("  %s (%s)", verb, ex.Mode)))
}

func (l *logsScreen) emitStatus(ex models.Execution) {
	st := ex.EffectiveStatus()
	t := l.s.Now()
	if ex.StoppedAt != nil {
		t = *ex.StoppedAt
	}
	icon, style := statusIcon(st)
	text := fmt.Sprintf("%s %s", icon, st)
	if st.IsTerminal() {
		text += " in " + components.Duration(ex.Duration(l.s.Now()))
	}
	line := l.stamp(t) + style.Render(text) + "  " + l.execLabel(ex)
	if ex.Data != nil && ex.Data.ResultData.Error != nil {
		line += "  " + styleError.Render(truncate(ex.Data.ResultData.Error.Message, 160))
	}
	l.appendLine(line)
}

func (l *logsScreen) markNodesSeen(ex models.Execution) {
	for _, r := range ex.NodeRuns() {
		l.nodeKeys(ex.ID)[nodeKey(r)] = true
	}
}

func (l *logsScreen) nodeKeys(id string) map[string]bool {
	m, ok := l.nodeSeen[id]
	if !ok {
		m = map[string]bool{}
		l.nodeSeen[id] = m
	}
	return m
}

func nodeKey(r models.NodeRun) string { return fmt.Sprintf("%s#%d", r.Node, r.RunIndex) }

func (l *logsScreen) emitNodes(ex models.Execution) {
	seen := l.nodeKeys(ex.ID)
	for _, r := range ex.NodeRuns() {
		k := nodeKey(r)
		if seen[k] {
			continue
		}
		seen[k] = true
		icon, style := statusIcon(r.Status)
		line := l.stamp(r.StartedAt) + styleMuted.Render("   ├ ") + style.Render(icon) + " " + r.Node +
			styleMuted.Render(fmt.Sprintf("  %s · %d item(s)", components.Duration(r.Duration), r.Items)) +
			styleMuted.Render("  #"+ex.ID)
		if r.Error != nil {
			line += "  " + styleError.Render(truncate(r.Error.Message, 160))
		}
		l.appendLine(line)
	}
}

func (l *logsScreen) appendLine(s string) {
	l.lines = append(l.lines, s)
	l.wrapped = append(l.wrapped, wrap(s, l.wrapWidth))
	if over := len(l.lines) - maxLogLines; over > 0 {
		l.lines = append([]string(nil), l.lines[over:]...)
		l.wrapped = append([]string(nil), l.wrapped[over:]...)
	}
}

func (l *logsScreen) render() {
	l.view.SetContent(strings.Join(l.wrapped, "\n"))
	if l.follow {
		l.view.GotoBottom()
	}
}

func (l *logsScreen) View() string {
	state := styleSuccess.Render("● live")
	if l.paused {
		state = styleWarn.Render("⏸ paused")
	} else if l.lastErr != "" {
		state = styleError.Render("✖ disconnected")
	}
	header := state + styleMuted.Render(fmt.Sprintf("  ·  %d running  ·  %d lines", l.inFlight(), len(l.lines)))
	if !l.follow {
		header += styleMuted.Render("  ·  scrolled (G to follow)")
	}
	return header + "\n" + l.view.View()
}

func (l *logsScreen) inFlight() int {
	n := 0
	for _, st := range l.seen {
		if !st.IsTerminal() {
			n++
		}
	}
	return n
}
