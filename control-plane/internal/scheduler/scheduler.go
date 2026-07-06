// Package scheduler runs a Work's task DAG: it launches a worker per task once
// that task's dependencies are complete, hands upstream results down, and
// advances when a task session finishes. Reuses the same launcher as single
// sessions — multi-agent is just "many ephemeral workers, ordered by a DAG".
package scheduler

import (
	"context"
	"encoding/json"
	"log"
	"strings"
	"sync"
	"time"

	"aapcp/internal/k8s"
	"aapcp/internal/provider"
	"aapcp/internal/store"
)

type Launcher interface {
	LaunchWorker(ctx context.Context, spec k8s.LaunchSpec) (string, error)
}

type Store interface {
	GetSettings(ctx context.Context, orgID string) (store.Settings, error)
	GetLoop(ctx context.Context, workID string) (*store.Loop, error)
	SetLoopStatus(ctx context.Context, workID, status string) error
	ReadyTasks(ctx context.Context, workID string) ([]store.Task, error)
	SetTaskStatus(ctx context.Context, taskID, status string) error
	SetTaskStatusIfRunning(ctx context.Context, taskID, status string) (bool, error)
	CreateTaskSession(ctx context.Context, orgID, workID, taskID, agentID, task string) (string, error)
	UpstreamSummaries(ctx context.Context, dependsOn []string) ([]string, error)
	TaskForSession(ctx context.Context, sessionID string) (taskID, workID string, err error)
	SessionStatus(ctx context.Context, id string) (string, error)
	LoopCounts(ctx context.Context, workID string) (pending, running, done, failed int, err error)
	IssueWorkerToken(ctx context.Context, loopID, podID, sessionID string) (string, error)
	OrgActiveSessions(ctx context.Context, orgID string) (int, error)
	ActiveSessions(ctx context.Context) (int, error)
	GetSystemLimits(ctx context.Context) (store.SystemLimits, error)
	RunningLoopIDs(ctx context.Context) ([]string, error)
	GetAgent(ctx context.Context, id string) (*store.Agent, error)
	OrgSecretValue(ctx context.Context, orgID, name string) (string, bool)
}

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
	if st, err := sc.store.SessionStatus(ctx, sessionID); err == nil && st == "cancelled" {
		return // rolled back — the rollback owns this task's state now
	}
	taskID, workID, err := sc.store.TaskForSession(ctx, sessionID)
	if err != nil || taskID == "" {
		return
	}
	ts := "completed"
	if status != "completed" {
		ts = "failed"
	}
	// Only transition from running: if a rollback concurrently reset this task to pending,
	// the update no-ops and we must NOT advance off its stale result (the rollback re-runs it).
	moved, err := sc.store.SetTaskStatusIfRunning(ctx, taskID, ts)
	if err != nil || !moved {
		return
	}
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
	settings, _ := sc.store.GetSettings(ctx, store.DefaultOrgID) // gate_all + loop prompt
	sysLim, _ := sc.store.GetSystemLimits(ctx)
	for _, t := range ready {
		if !sc.workerSlotFree(ctx, settings, sysLim) {
			// over the concurrent-worker cap: leave remaining tasks pending; the periodic
			// re-advance (or the next task's completion) launches them when a slot frees.
			log.Printf("scheduler %s: worker cap reached, deferring remaining ready tasks", workID)
			break
		}
		task := t.Title
		if sums, _ := sc.store.UpstreamSummaries(ctx, t.DependsOn); len(sums) > 0 {
			task += "\n\nContext from prior tasks:\n- " + strings.Join(sums, "\n- ")
		}
		scope, model := "", ""
		if t.AgentID != "" {
			ag, err := sc.store.GetAgent(ctx, t.AgentID)
			if err != nil || ag == nil { // can't confirm the agent's model -> fail closed, don't run on the default
				log.Printf("scheduler %s: get agent %s: %v", t.ID, t.AgentID, err)
				_ = sc.store.SetTaskStatus(ctx, t.ID, "failed")
				continue
			}
			scope, model = ag.OrgID, ag.Model // BYOK keys are tenant(org)-scoped
		}
		cred, err := provider.Resolve(ctx, model, scope, sc.store.OrgSecretValue)
		if err != nil { // BYOK model with no workspace key -> fail closed, no keyless run
			log.Printf("scheduler %s: %v", t.ID, err)
			_ = sc.store.SetTaskStatus(ctx, t.ID, "failed")
			continue
		}
		sid, err := sc.store.CreateTaskSession(ctx, store.DefaultOrgID, workID, t.ID, t.AgentID, task)
		if err != nil {
			log.Printf("scheduler session %s: %v", t.ID, err)
			continue
		}
		_ = sc.store.SetTaskStatus(ctx, t.ID, "running")
		token, _ := sc.store.IssueWorkerToken(ctx, workID, sid, sid)
		spec := k8s.LaunchSpec{
			SessionID: sid, WorkID: workID, Task: task, AgentID: t.AgentID,
			Gate: settings.GateAll, LoopPrompt: settings.EffectiveLoopPrompt(), Token: token,
			SecretEnv: map[string]string{}}
		credJSON, _ := json.Marshal(cred)
		spec.SecretEnv["MODEL_CRED"] = string(credJSON)
		if _, err := sc.launcher.LaunchWorker(ctx, spec); err != nil {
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

// workerSlotFree reports whether launching one more task stays within the org + system
// concurrent-session caps (0 = unlimited).
func (sc *Scheduler) workerSlotFree(ctx context.Context, s store.Settings, sys store.SystemLimits) bool {
	if s.MaxWorkers > 0 {
		if n, _ := sc.store.OrgActiveSessions(ctx, store.DefaultOrgID); n >= s.MaxWorkers {
			return false
		}
	}
	if sys.MaxWorkers > 0 {
		if n, _ := sc.store.ActiveSessions(ctx); n >= sys.MaxWorkers {
			return false
		}
	}
	return true
}

// StartReadvance re-advances every running loop on a timer so tasks deferred by the worker
// cap launch once a slot frees (a cross-loop slot free wouldn't otherwise re-trigger them).
func (sc *Scheduler) StartReadvance(ctx context.Context) {
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				ids, err := sc.store.RunningLoopIDs(ctx)
				if err != nil {
					continue
				}
				for _, id := range ids {
					sc.advance(ctx, id)
				}
			}
		}
	}()
}
