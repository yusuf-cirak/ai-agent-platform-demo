// Package triggers runs cron schedules that launch agent sessions. A trigger is just a
// launch source into the existing session runtime — the engine only decides WHEN to fire.
package triggers

import (
	"context"
	"log"
	"time"

	"aapcp/internal/store"

	"github.com/robfig/cron/v3"
)

type Store interface {
	DueCronTriggers(ctx context.Context, now time.Time) ([]store.DueCron, error)
	AdvanceTrigger(ctx context.Context, id string, lastRun, nextRun time.Time) error
}

// LaunchFunc launches a session for an agent with a task (returns the session id).
type LaunchFunc func(ctx context.Context, agentID, task string) (string, error)

// PollFunc polls a due connector trigger and returns the task(s) to launch (one per new item),
// after advancing + persisting the trigger's dedupe cursor. nil-safe (connector triggers are
// skipped when no poller is wired).
type PollFunc func(ctx context.Context, d store.DueCron) ([]string, error)

// NextRun parses a standard cron expr ("*/5 * * * *") or "@every 1m" and returns the next
// fire time after `from`; zero time if the spec is invalid.
func NextRun(spec string, from time.Time) time.Time {
	sched, err := cron.ParseStandard(spec)
	if err != nil {
		return time.Time{}
	}
	return sched.Next(from)
}

// Start launches the cron loop (ticks every 15s) until ctx is cancelled.
func Start(ctx context.Context, st Store, launch LaunchFunc, poll PollFunc) {
	go func() {
		t := time.NewTicker(15 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				due, err := st.DueCronTriggers(ctx, now)
				if err != nil {
					continue
				}
				for _, d := range due {
					var tasks []string
					if d.Kind == "connector" { // poll the connector -> one task per new item
						if poll != nil {
							got, err := poll(ctx, d)
							if err != nil {
								log.Printf("connector trigger %s poll: %v", d.ID, err)
							} else {
								tasks = got // may be empty (no new items)
							}
						}
					} else {
						tasks = []string{d.TaskTemplate}
					}
					for _, task := range tasks {
						if _, err := launch(ctx, d.AgentID, task); err != nil {
							log.Printf("trigger %s launch: %v", d.ID, err)
						}
					}
					next := NextRun(d.Spec, now)
					if next.IsZero() {
						next = now.Add(time.Hour) // bad spec -> back off, don't hot-loop
					}
					_ = st.AdvanceTrigger(ctx, d.ID, now, next)
				}
			}
		}
	}()
}
