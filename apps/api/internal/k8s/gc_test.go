package k8s

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/fake"
)

func TestWorkspaceExpired(t *testing.T) {
	now := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	ttl := 24 * time.Hour
	old, fresh := now.Add(-48*time.Hour), now.Add(-time.Hour)
	cases := []struct {
		name       string
		st         SessionState
		jobActive  bool
		created    time.Time
		wantDelete bool
	}{
		{"terminal session", SessionState{Found: true, Status: "completed", LastActive: fresh}, false, fresh, true},
		{"suspended, inside ttl", SessionState{Found: true, Status: "suspended", LastActive: fresh}, false, old, false},
		{"suspended, never resumed", SessionState{Found: true, Status: "suspended", LastActive: old}, false, old, true},
		{"running, pod alive", SessionState{Found: true, Status: "running", LastActive: old}, true, old, false},
		{"running, job gave up, recent", SessionState{Found: true, Status: "running", LastActive: fresh}, false, old, false},
		{"crashed: running, job gone, stale", SessionState{Found: true, Status: "running", LastActive: old}, false, old, true},
		{"unknown session, new claim", SessionState{}, false, fresh, false},
		{"unknown session, old claim", SessionState{}, false, old, true},
		{"unknown session, job still active", SessionState{}, true, old, false},
	}
	for _, c := range cases {
		if got := workspaceExpired(c.st, c.jobActive, c.created, now, ttl); got != c.wantDelete {
			t.Errorf("%s: delete=%v, want %v", c.name, got, c.wantDelete)
		}
	}
}

func TestGCWorkspacesOnlyTouchesOwnExpiredClaims(t *testing.T) {
	now := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	old := metav1.NewTime(now.Add(-48 * time.Hour))
	claim := func(name string, labels map[string]string) *corev1.PersistentVolumeClaim {
		return &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: "ns", Labels: labels, CreationTimestamp: old, UID: types.UID("uid-" + name)}}
	}
	own := func(hex string) *corev1.PersistentVolumeClaim {
		return claim("worker-"+hex+"-ws", map[string]string{"app": "agent-worker", "session": "worker-" + hex})
	}
	states := map[string]SessionState{
		"aaaaaaaaaaaa": {Found: true, Status: "failed"},                                          // terminal -> delete
		"bbbbbbbbbbbb": {Found: true, Status: "suspended", LastActive: now.Add(-time.Hour)},      // resumable -> keep
		"cccccccccccc": {Found: true, Status: "suspended", LastActive: now.Add(-72 * time.Hour)}, // never resumed -> delete
		"dddddddddddd": {Found: true, Status: "running", LastActive: now.Add(-72 * time.Hour)},   // job still active -> keep
		"eeeeeeeeeeee": {Found: true, Status: "running", LastActive: now.Add(-72 * time.Hour)},   // job failed -> delete
	}
	objs := []runtime.Object{
		own("aaaaaaaaaaaa"), own("bbbbbbbbbbbb"), own("cccccccccccc"), own("dddddddddddd"), own("eeeeeeeeeeee"),
		own("ffffffffffff"),         // lookup fails -> keep
		claim("postgres-data", nil), // someone else's
		claim("looks-like-ours-ws", map[string]string{"app": "agent-worker", "session": "looks-like-ours"}),    // malformed session label
		claim("other-name", map[string]string{"app": "agent-worker", "session": "worker-aaaaaaaaaaaa"}),        // name not derived from the label
		claim("worker-aaaaaaaaaaaa-ws-x", map[string]string{"app": "other", "session": "worker-aaaaaaaaaaaa"}), // wrong app label
		&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "worker-dddddddddddd", Namespace: "ns"}},
		&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "worker-eeeeeeeeeeee", Namespace: "ns"},
			Status: batchv1.JobStatus{Conditions: []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}}},
	}
	l := &Launcher{cs: fake.NewSimpleClientset(objs...), cfg: Config{Namespace: "ns"}}
	deleted, err := l.GCWorkspaces(context.Background(), 24*time.Hour, now, func(_ context.Context, prefix string) (SessionState, error) {
		st, ok := states[prefix]
		if !ok {
			return SessionState{}, errors.New("db down")
		}
		return st, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(deleted)
	want := []string{"worker-aaaaaaaaaaaa-ws", "worker-cccccccccccc-ws", "worker-eeeeeeeeeeee-ws"}
	if !slices.Equal(deleted, want) {
		t.Fatalf("deleted %v, want %v", deleted, want)
	}
	left, _ := l.cs.CoreV1().PersistentVolumeClaims("ns").List(context.Background(), metav1.ListOptions{})
	if len(left.Items) != len(objs)-2-len(want) {
		t.Fatalf("%d claims left, want %d", len(left.Items), len(objs)-2-len(want))
	}
}
