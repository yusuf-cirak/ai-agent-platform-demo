// Package scheduler runs a Work's task DAG: it launches a worker per task once
// that task's dependencies are complete, hands upstream results down, and
// advances when a task session finishes. Reuses the same launcher as single
// sessions — multi-agent is just "many ephemeral workers, ordered by a DAG".
package scheduler

import (
	"context"
	"log"
	"strings"
	"sync"

	"aapcp/internal/store"
)

type Launcher interface {
	LaunchWorker(ctx context.Context, sessionID, workID, task, agentID string, chat, gate bool) (string, error)
}

type Store interface {
	GetSettings(ctx context.Context, orgID string) (store.Settings, error)
	GetLoop(ctx context.Context, workID string) (*store.Loop, error)
	SetLoopStatus(ctx context.Context, workID, status string) error
	ReadyTasks(ctx context.Context, workID string) ([]store.Task, error)
	SetTaskStatus(ctx context.Context, taskID, status string) error
	CreateTaskSession(ctx context.Context, orgID, workID, taskID, agentID, task string) (string, error)
	UpstreamSummaries(ctx context.Context, dependsOn []string) ([]string, error)
	TaskForSession(ctx context.Context, sessionID string) (taskID, workID string, err error)
	LoopCounts(ctx context.Context, workID string) (pending, running, done, failed int, err error)
}

// loopPrompt (Ralph-loop style) is prepended to each loop task so the agent works
// persistently toward the goal until done or genuinely blocked.
const loopPrompt = "You are running as part of an autonomous loop. Work persistently " +
	"toward the goal: break it down, use your tools step by step, verify your work, and " +
	"call update_task when the task is done (or report a blocker). Do not stop until the " +
	"task is complete or you are genuinely blocked.\n\nTask: "

type Scheduler struct {
	store    Store
	launcher Launcher
	mu       sync.Mutex // serialize advance() so two finishing tasks can't double-launch
}

func New(s Store, l Launcher) *Scheduler { return &Scheduler{store: s, launcher: l} }

func (sc *Scheduler) StartLoop(ctx context.Context, workID string) error {
	if err := sc.store.SetLoopStatus(ctx, workID, "running"); err != nil {
		return err
	}
	sc.advance(ctx, workID)
	return nil
}

// OnSessionTerminal advances the DAG when a task's session ends. Called from the
// runtime service on TaskCompleted/TaskFailed. No-op for non-task sessions.
func (sc *Scheduler) OnSessionTerminal(ctx context.Context, sessionID, status string) {
	taskID, workID, err := sc.store.TaskForSession(ctx, sessionID)
	if err != nil || taskID == "" {
		return
	}
	ts := "completed"
	if status != "completed" {
		ts = "failed"
	}
	_ = sc.store.SetTaskStatus(ctx, taskID, ts)
	sc.advance(ctx, workID)
}

func (sc *Scheduler) advance(ctx context.Context, workID string) {
	sc.mu.Lock()
	defer sc.mu.Unlock()

	ready, err := sc.store.ReadyTasks(ctx, workID)
	if err != nil {
		log.Printf("scheduler ready %s: %v", workID, err)
		return
	}
	settings, _ := sc.store.GetSettings(ctx, store.DefaultOrgID) // gate_all policy
	for _, t := range ready {
		task := loopPrompt + t.Title
		if sums, _ := sc.store.UpstreamSummaries(ctx, t.DependsOn); len(sums) > 0 {
			task += "\n\nContext from prior tasks:\n- " + strings.Join(sums, "\n- ")
		}
		sid, err := sc.store.CreateTaskSession(ctx, store.DefaultOrgID, workID, t.ID, t.AgentID, task)
		if err != nil {
			log.Printf("scheduler session %s: %v", t.ID, err)
			continue
		}
		_ = sc.store.SetTaskStatus(ctx, t.ID, "running")
		if _, err := sc.launcher.LaunchWorker(ctx, sid, workID, task, t.AgentID, false, settings.GateAll); err != nil {
			log.Printf("scheduler launch %s: %v", t.ID, err)
			_ = sc.store.SetTaskStatus(ctx, t.ID, "failed")
		}
	}

	pending, running, _, failed, err := sc.store.LoopCounts(ctx, workID)
	if err == nil && pending == 0 && running == 0 {
		status := "completed"
		if failed > 0 {
			status = "failed"
		}
		_ = sc.store.SetLoopStatus(ctx, workID, status)
	}
}
