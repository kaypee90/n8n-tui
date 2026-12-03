package tui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/kaypee90/n8n-tui/internal/api"
	"github.com/kaypee90/n8n-tui/internal/config"
	"github.com/kaypee90/n8n-tui/internal/models"
)

// pollFake is a scriptable client for log polling tests. It embeds
// fakeClient for the Client methods log polling does not use.
type pollFake struct {
	fakeClient

	mu       sync.Mutex
	execs    []models.Execution
	details  map[string]*models.Execution
	missing  map[string]bool // detail endpoint answers 404
	fail     map[string]bool // detail endpoint answers 500 (transient)
	got      []string
	gotCount map[string]int
}

func newPollFake() *pollFake {
	return &pollFake{
		details:  map[string]*models.Execution{},
		missing:  map[string]bool{},
		fail:     map[string]bool{},
		gotCount: map[string]int{},
	}
}

func (f *pollFake) ListExecutions(context.Context, api.ExecutionFilter) (models.Page[models.Execution], error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return models.Page[models.Execution]{Data: append([]models.Execution(nil), f.execs...)}, nil
}

func (f *pollFake) GetExecution(_ context.Context, id string, _ bool) (*models.Execution, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, id)
	f.gotCount[id]++
	if f.missing[id] {
		return nil, &api.Error{StatusCode: 404}
	}
	if f.fail[id] {
		return nil, &api.Error{StatusCode: 500}
	}
	if d, ok := f.details[id]; ok {
		return d, nil
	}
	for _, e := range f.execs {
		if e.ID == id {
			ex := e
			return &ex, nil
		}
	}
	return nil, &api.Error{StatusCode: 404}
}

// requestsPerPoll groups the recorded detail requests by poll (each poll
// issues at most maxDetailFetches requests, all before the next poll).
func (f *pollFake) requestsPerPoll() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	var cur []string
	for _, id := range f.got {
		if len(cur) == maxDetailFetches {
			out = append(out, cur)
			cur = nil
		}
		cur = append(cur, id)
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

func newPollScreen(f *pollFake) *logsScreen {
	l := newLogs(&Session{
		Config: &config.Config{Timeout: 5 * time.Second},
		Client: f,
	})
	l.baseline = true
	return l
}

// pollOnce runs one poll command to completion and feeds the result back.
func pollOnce(t *testing.T, l *logsScreen) {
	t.Helper()
	cmd := l.poll()
	require.NotNil(t, cmd, "a poll must be scheduled")
	msg := cmd()
	env, ok := msg.(envelope)
	require.True(t, ok)
	pm, ok := env.msg.(logPollMsg)
	require.True(t, ok)
	require.NoError(t, pm.err)
	l.Update(pm)
}

// TestLogSchedulerServesStarvedExecution is the reproduction from issue #6:
// a tracked execution whose detail endpoint returns 404 must be fetched and
// forgotten within a bounded number of polls, even while eight newer
// nonterminal executions compete for the detail-fetch budget.
func TestLogSchedulerServesStarvedExecution(t *testing.T) {
	f := newPollFake()
	l := newPollScreen(f)
	l.seen["gone"] = models.StatusWaiting

	f.mu.Lock()
	for i := 0; i < maxDetailFetches; i++ {
		f.execs = append(f.execs, models.Execution{ID: fmt.Sprintf("new-%d", i), Status: models.StatusWaiting})
	}
	f.missing["gone"] = true
	f.mu.Unlock()

	// 9 tracked executions, 8 slots per poll: gone is served on poll 2 and
	// forgotten right after its 404.
	pollOnce(t, l)
	assert.Contains(t, l.seen, "gone", "still tracked before its first detail fetch")

	pollOnce(t, l)
	assert.NotContains(t, l.seen, "gone", "forgotten after its 404")
	assert.NotContains(t, l.nodeSeen, "gone")
	assert.Equal(t, 1, f.gotCount["gone"], "fetched exactly once")

	pollOnce(t, l)
	assert.Equal(t, 1, f.gotCount["gone"], "never requested again after cleanup")
}

// TestLogSchedulerCoversAllTracked checks that more than maxDetailFetches
// tracked executions all receive detail requests over successive polls.
func TestLogSchedulerCoversAllTracked(t *testing.T) {
	f := newPollFake()
	l := newPollScreen(f)

	const tracked = 2*maxDetailFetches + 3
	f.mu.Lock()
	for i := 0; i < tracked; i++ {
		id := fmt.Sprintf("t-%02d", i)
		f.execs = append(f.execs, models.Execution{ID: id, Status: models.StatusRunning})
	}
	f.mu.Unlock()

	polls := (tracked + maxDetailFetches - 1) / maxDetailFetches
	for i := 0; i < polls; i++ {
		pollOnce(t, l)
	}
	for i := 0; i < tracked; i++ {
		id := fmt.Sprintf("t-%02d", i)
		assert.GreaterOrEqual(t, f.gotCount[id], 1, "%s must be fetched within %d polls", id, polls)
	}
	for _, batch := range f.requestsPerPoll() {
		assert.LessOrEqual(t, len(batch), maxDetailFetches, "per-poll budget is kept")
	}
}

// TestLogSchedulerIngestsTerminalStatus checks that an older tracked
// execution's terminal status is ingested even while newer executions stay
// nonterminal.
func TestLogSchedulerIngestsTerminalStatus(t *testing.T) {
	f := newPollFake()
	l := newPollScreen(f)
	l.seen["old"] = models.StatusRunning

	f.mu.Lock()
	for i := 0; i < maxDetailFetches; i++ {
		f.execs = append(f.execs, models.Execution{ID: fmt.Sprintf("new-%d", i), Status: models.StatusWaiting})
	}
	f.details["old"] = &models.Execution{ID: "old", Status: models.StatusSuccess, Data: &models.ExecutionData{}}
	f.mu.Unlock()

	pollOnce(t, l)
	assert.Equal(t, models.StatusRunning, l.seen["old"], "not yet served while newer executions fill the budget")

	pollOnce(t, l)
	assert.NotContains(t, l.seen, "old", "terminal status ingested and the execution forgotten")
	assert.Contains(t, strings.Join(l.lines, "\n"), "success")
}

// TestLogSchedulerKeepsStateOnTransientFailure checks that executions whose
// detail fetch fails transiently stay tracked and are retried, without
// monopolizing the request budget.
func TestLogSchedulerKeepsStateOnTransientFailure(t *testing.T) {
	f := newPollFake()
	l := newPollScreen(f)

	f.mu.Lock()
	for i := 0; i < maxDetailFetches; i++ {
		id := fmt.Sprintf("flaky-%d", i)
		f.execs = append(f.execs, models.Execution{ID: id, Status: models.StatusRunning})
		f.fail[id] = true
	}
	f.execs = append(f.execs, models.Execution{ID: "quiet", Status: models.StatusRunning})
	f.mu.Unlock()

	// 9 tracked executions, 8 slots per poll: the flaky ones fill poll 1,
	// quiet must be served on poll 2.
	pollOnce(t, l)
	pollOnce(t, l)

	assert.Equal(t, models.StatusRunning, l.seen["quiet"], "transient failures must not forget executions")
	assert.Equal(t, 1, f.gotCount["quiet"], "the failing subset cannot monopolize the budget")
	for i := 0; i < maxDetailFetches; i++ {
		id := fmt.Sprintf("flaky-%d", i)
		assert.Equal(t, models.StatusRunning, l.seen[id], "%s stays tracked after transient failures", id)
		assert.GreaterOrEqual(t, f.gotCount[id], 1, "%s was requested", id)
	}

	// Failed executions are retried on later polls.
	pollOnce(t, l)
	for i := 0; i < maxDetailFetches; i++ {
		id := fmt.Sprintf("flaky-%d", i)
		assert.GreaterOrEqual(t, f.gotCount[id], 2, "%s is retried", id)
	}
}
