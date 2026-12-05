// Package k8s launches one ephemeral worker Job per session (the LoL/GameLift
// model: a pod spun up for the session that reports to the API and dies on finish).
package k8s

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

type Config struct {
	Namespace        string
	Image            string
	ControlPlaneAddr string // gRPC, reachable from the pod, e.g. host.docker.internal:9090
	LiteLLMURL       string // empty -> worker uses MockLLM
	StepDelay        string
	Gate             string
	RuntimeClassName string // empty -> default runtime; set (e.g. "gvisor") to sandbox worker pods
	WorkspacePVCSize string // e.g. "1Gi": /workspace on a per-session PVC that survives pod crashes; empty -> emptyDir
}

// runtimeClassPtr returns nil for the default runtime (no RuntimeClass) or a pointer to the
// named RuntimeClass (e.g. "gvisor"/runsc) for kernel-level sandboxing of untrusted workers.
func runtimeClassPtr(name string) *string {
	if name == "" {
		return nil
	}
	return &name
}

type Launcher struct {
	cs  kubernetes.Interface
	cfg Config
}

func NewLauncher(cfg Config) (*Launcher, error) {
	if cfg.Namespace == "" {
		cfg.Namespace = "default"
	}
	restCfg, err := loadConfig()
	if err != nil {
		return nil, err
	}
	cs, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return nil, err
	}
	return &Launcher{cs: cs, cfg: cfg}, nil
}

// loadConfig prefers in-cluster (when the CP itself runs in k8s) and falls back
// to the local kubeconfig (when the CP runs on the host against docker-desktop).
func loadConfig() (*rest.Config, error) {
	if c, err := rest.InClusterConfig(); err == nil {
		return c, nil
	}
	kubeconfig := os.Getenv("KUBECONFIG")
	if kubeconfig == "" {
		home, _ := os.UserHomeDir()
		kubeconfig = filepath.Join(home, ".kube", "config")
	}
	return clientcmd.BuildConfigFromFlags("", kubeconfig)
}

// workerPassthroughEnv: operator-set worker config the control plane forwards verbatim to
// every worker pod (same name on both sides). Secrets do NOT belong here, and neither does the
// web search backend (TAVILY_API_KEY / SEARXNG_URL): search runs CP-side (runtimesvc.Search).
var workerPassthroughEnv = []string{"MAX_TURNS", "STUCK_REPEAT", "TOKEN_BUDGET", "TOOL_OUTPUT_MAX_CHARS", "TOOL_SEARCH_THRESHOLD"}

func ptrBool(b bool) *bool    { return &b }
func ptrInt64(i int64) *int64 { return &i }

func jobName(sessionID string) string {
	short := strings.ReplaceAll(sessionID, "-", "")
	if len(short) > 12 {
		short = short[:12]
	}
	return "worker-" + short
}

func secretName(sessionID string) string { return jobName(sessionID) + "-env" }
func pvcName(sessionID string) string    { return jobName(sessionID) + "-ws" }

// workspaceVolume is the pod's /workspace: a per-session PVC when persistence is on (a Job
// retry or a resume gets a NEW pod but the SAME claim), else a pod-lifetime emptyDir. The claim
// is named after the session and mounted only by that session's pod -> no cross-session/tenant
// sharing.
func workspaceVolume(pvcSize, sessionID string) corev1.Volume {
	v := corev1.Volume{Name: "workspace"}
	if pvcSize == "" {
		v.VolumeSource = corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}
	} else {
		v.VolumeSource = corev1.VolumeSource{PersistentVolumeClaim: &corev1.PersistentVolumeClaimVolumeSource{ClaimName: pvcName(sessionID)}}
	}
	return v
}

// ensureWorkspacePVC creates the session's claim; it already exists on a resume (kept on purpose).
func (l *Launcher) ensureWorkspacePVC(ctx context.Context, sessionID string) error {
	size, err := resource.ParseQuantity(l.cfg.WorkspacePVCSize)
	if err != nil {
		return fmt.Errorf("WORKER_WORKSPACE_PVC %q: %w", l.cfg.WorkspacePVCSize, err)
	}
	pvc := &corev1.PersistentVolumeClaim{
		ObjectMeta: metav1.ObjectMeta{
			Name:   pvcName(sessionID),
			Labels: map[string]string{"app": "agent-worker", "session": jobName(sessionID)},
		},
		Spec: corev1.PersistentVolumeClaimSpec{
			AccessModes: []corev1.PersistentVolumeAccessMode{corev1.ReadWriteOnce},
			Resources:   corev1.VolumeResourceRequirements{Requests: corev1.ResourceList{corev1.ResourceStorage: size}},
		},
	}
	_, err = l.cs.CoreV1().PersistentVolumeClaims(l.cfg.Namespace).Create(ctx, pvc, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create workspace pvc: %w", err)
	}
	return nil
}

// ReapWorkspace deletes the session's workspace claim. Called only when the session is
// terminal (never on suspend: a resumed session must find its files). pvc-protection defers
// the actual delete until the pod is gone.
func (l *Launcher) ReapWorkspace(ctx context.Context, sessionID string) error {
	if l.cfg.WorkspacePVCSize == "" {
		return nil
	}
	err := l.cs.CoreV1().PersistentVolumeClaims(l.cfg.Namespace).Delete(ctx, pvcName(sessionID), metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete workspace pvc: %w", err)
	}
	return nil
}

// SessionState is what the workspace GC needs to know about the session behind a claim.
type SessionState struct {
	Found      bool      // false: this control plane's database has no such session
	Status     string    // sessions.status
	LastActive time.Time // last event (or creation / end) of the session
}

// workspaceExpired decides whether a session's workspace claim may be deleted.
//   - terminal session: yes — it is never resumed (the reap at the terminal event missed it),
//   - a Job that is running or will still retry (crash-resume): no,
//   - otherwise (suspended and never resumed; "running" but the Job gave up or is gone; a claim
//     whose session this database does not know): only once BOTH the claim and the session's
//     last activity are older than ttl — inside the ttl it may still be resumed.
func workspaceExpired(st SessionState, jobActive bool, created, now time.Time, ttl time.Duration) bool {
	if st.Found {
		switch st.Status {
		case "completed", "failed", "cancelled":
			return true
		}
	}
	if jobActive || now.Sub(created) <= ttl {
		return false
	}
	return !st.Found || now.Sub(st.LastActive) > ttl
}

// sessionLabelRe: the "session" label this launcher writes, jobName(sessionID).
var sessionLabelRe = regexp.MustCompile(`^worker-([0-9a-f]{12})$`)

// GCWorkspaces deletes workspace claims that no session will use again (see workspaceExpired)
// and returns their names. Only claims this platform created are considered: label
// app=agent-worker, a well-formed session label, and the claim name derived from it. lookup
// resolves that label's 12-hex session-id prefix; a claim whose lookup fails is kept.
func (l *Launcher) GCWorkspaces(ctx context.Context, ttl time.Duration, now time.Time,
	lookup func(ctx context.Context, sessionPrefix string) (SessionState, error)) ([]string, error) {
	pvcs, err := l.cs.CoreV1().PersistentVolumeClaims(l.cfg.Namespace).List(ctx, metav1.ListOptions{LabelSelector: "app=agent-worker"})
	if err != nil {
		return nil, fmt.Errorf("list workspace pvcs: %w", err)
	}
	var deleted []string
	for _, p := range pvcs.Items {
		m := sessionLabelRe.FindStringSubmatch(p.Labels["session"])
		if m == nil || p.Name != p.Labels["session"]+"-ws" || p.DeletionTimestamp != nil {
			continue
		}
		st, err := lookup(ctx, m[1])
		if err != nil {
			continue
		}
		if !workspaceExpired(st, l.jobActive(ctx, p.Labels["session"]), p.CreationTimestamp.Time, now, ttl) {
			continue
		}
		uid := p.UID // delete exactly the claim we inspected, not a same-named successor
		err = l.cs.CoreV1().PersistentVolumeClaims(l.cfg.Namespace).Delete(ctx, p.Name,
			metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}})
		if err == nil {
			deleted = append(deleted, p.Name)
		}
	}
	return deleted, nil
}

// jobActive reports whether the session's Job may still run a pod. Unknown (API error) counts
// as active, so the claim is kept.
func (l *Launcher) jobActive(ctx context.Context, name string) bool {
	job, err := l.cs.BatchV1().Jobs(l.cfg.Namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false
	}
	if err != nil {
		return true
	}
	for _, c := range job.Status.Conditions {
		if (c.Type == batchv1.JobComplete || c.Type == batchv1.JobFailed) && c.Status == corev1.ConditionTrue {
			return false
		}
	}
	return true
}

// LaunchWorker creates the Job. backoffLimit 0 = no retries (one shot).
// NO ttlSecondsAfterFinished: the pod is NOT auto-cleaned. It lingers in
// Completed state until ReapWorker deletes it — and the control plane only
// reaps AFTER the session's data is durably persisted. (GameLift/Agones model:
// the platform reaps the server once it confirms the session ended cleanly.)
// LaunchSpec is everything a worker Job needs (struct to avoid positional creep).
type LaunchSpec struct {
	SessionID  string
	WorkID     string
	Task       string
	AgentID    string
	Chat       bool
	Gate       bool
	LoopPrompt string // base loop system prompt, injected as LOOP_PROMPT env
	Token      string // per-pod auth token, injected as WORKER_TOKEN (via the JIT k8s Secret)
	Traceparent string // W3C traceparent so the worker's session span joins the CP trace
	SecretEnv  map[string]string // extra sensitive env (already CP-resolved) -> the JIT Secret
	Rubric     string // outcome mode: grade the answer against this rubric + iterate
	MaxIter    int    // outcome mode: max iterate-until-satisfied rounds
	AwaitAttachments bool // the first message has files: the worker waits for them before turn 1
}

func (l *Launcher) LaunchWorker(ctx context.Context, spec LaunchSpec) (string, error) {
	sessionID, workID, task, agentID, chat, gate := spec.SessionID, spec.WorkID, spec.Task, spec.AgentID, spec.Chat, spec.Gate
	name := jobName(sessionID)
	// backoffLimit > 0: on a TRUE crash (non-zero exit / OOM / node death) k8s relaunches
	// a pod with the same SESSION_ID; the worker resumes from the event log. Graceful
	// terminals exit 0, so they don't retry.
	var backoff int32 = 3
	gateVal := l.cfg.Gate
	if gate { // policy (gate_all) forces approval for this launch
		gateVal = "1"
	}
	env := []corev1.EnvVar{
		{Name: "SESSION_ID", Value: sessionID},
		{Name: "WORK_ID", Value: workID},
		{Name: "TASK", Value: task},
		{Name: "CONTROL_PLANE_ADDR", Value: l.cfg.ControlPlaneAddr},
		{Name: "STEP_DELAY", Value: l.cfg.StepDelay},
		{Name: "GATE", Value: gateVal},
	}
	if agentID != "" {
		env = append(env, corev1.EnvVar{Name: "AGENT_ID", Value: agentID})
	}
	if chat {
		env = append(env, corev1.EnvVar{Name: "CHAT", Value: "1"})
	}
	if spec.Rubric != "" { // outcome mode
		env = append(env, corev1.EnvVar{Name: "OUTCOME_RUBRIC", Value: spec.Rubric})
		mi := spec.MaxIter
		if mi <= 0 {
			mi = 3
		}
		env = append(env, corev1.EnvVar{Name: "OUTCOME_MAX_ITER", Value: fmt.Sprintf("%d", mi)})
	}
	if spec.LoopPrompt != "" {
		env = append(env, corev1.EnvVar{Name: "LOOP_PROMPT", Value: spec.LoopPrompt})
	}
	if spec.AwaitAttachments {
		env = append(env, corev1.EnvVar{Name: "AWAIT_ATTACHMENTS", Value: "1"})
	}
	// JIT k8s Secret: sensitive env (the per-pod auth token + any CP-resolved agent secrets)
	// never sits as plaintext in the Job spec — it goes into a per-session Secret referenced by
	// secretKeyRef, and is deleted when the session is reaped (lifetime = session lifetime).
	secretEnv := map[string]string{}
	for k, v := range spec.SecretEnv {
		if v != "" {
			secretEnv[k] = v
		}
	}
	if spec.Token != "" {
		secretEnv["WORKER_TOKEN"] = spec.Token
	}
	if len(secretEnv) > 0 {
		if err := l.upsertSecret(ctx, sessionID, secretEnv); err != nil {
			return "", err
		}
		for k := range secretEnv {
			env = append(env, corev1.EnvVar{Name: k, ValueFrom: &corev1.EnvVarSource{
				SecretKeyRef: &corev1.SecretKeySelector{
					LocalObjectReference: corev1.LocalObjectReference{Name: secretName(sessionID)},
					Key:                  k,
				}}})
		}
	}
	if l.cfg.WorkspacePVCSize != "" {
		if err := l.ensureWorkspacePVC(ctx, sessionID); err != nil {
			return "", err
		}
	}
	if spec.Traceparent != "" {
		env = append(env, corev1.EnvVar{Name: "TRACEPARENT", Value: spec.Traceparent})
	}
	if v := os.Getenv("WORKER_OTEL_ENDPOINT"); v != "" { // OTLP endpoint reachable from the pod
		env = append(env, corev1.EnvVar{Name: "OTEL_EXPORTER_OTLP_ENDPOINT", Value: v})
	}
	if l.cfg.LiteLLMURL != "" {
		env = append(env, corev1.EnvVar{Name: "LITELLM_URL", Value: l.cfg.LiteLLMURL})
	}
	for _, k := range workerPassthroughEnv {
		if v := os.Getenv(k); v != "" {
			env = append(env, corev1.EnvVar{Name: k, Value: v})
		}
	}

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:   name,
			Labels: map[string]string{"app": "agent-worker", "session": jobName(sessionID)},
		},
		Spec: batchv1.JobSpec{
			BackoffLimit: &backoff,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{"app": "agent-worker"}},
				Spec: corev1.PodSpec{
					RestartPolicy:    corev1.RestartPolicyNever,
					RuntimeClassName: runtimeClassPtr(l.cfg.RuntimeClassName), // opt-in gVisor/runsc sandbox
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot:   ptrBool(true),
						RunAsUser:      ptrInt64(1000),
						FSGroup:        ptrInt64(1000),
						SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
					},
					Volumes: []corev1.Volume{
						{Name: "tmp", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
						workspaceVolume(l.cfg.WorkspacePVCSize, sessionID),
					},
					Containers: []corev1.Container{{
						Name:  "worker",
						Image: l.cfg.Image,
						// Never: image is pre-loaded into the node containerd via scripts/load_image.sh.
						ImagePullPolicy: corev1.PullNever,
						Env:             env,
						SecurityContext: &corev1.SecurityContext{
							AllowPrivilegeEscalation: ptrBool(false),
							ReadOnlyRootFilesystem:   ptrBool(true),
							RunAsNonRoot:             ptrBool(true),
							Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
						},
						Resources: corev1.ResourceRequirements{
							Requests: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("100m"),
								corev1.ResourceMemory: resource.MustParse("128Mi"),
							},
							Limits: corev1.ResourceList{
								corev1.ResourceCPU:    resource.MustParse("1"),
								corev1.ResourceMemory: resource.MustParse("512Mi"),
							},
						},
						VolumeMounts: []corev1.VolumeMount{
							{Name: "tmp", MountPath: "/tmp"},
							{Name: "workspace", MountPath: "/workspace"},
						},
					}},
				},
			},
		},
	}
	_, err := l.cs.BatchV1().Jobs(l.cfg.Namespace).Create(ctx, job, metav1.CreateOptions{})
	if err != nil {
		return "", fmt.Errorf("create job: %w", err)
	}
	return name, nil
}

// upsertSecret creates (or replaces, on a resume/relaunch of the same session) the per-session
// Secret holding the sensitive env. Must exist before the pod starts (secretKeyRef).
func (l *Launcher) upsertSecret(ctx context.Context, sessionID string, data map[string]string) error {
	sec := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:   secretName(sessionID),
			Labels: map[string]string{"app": "agent-worker", "session": jobName(sessionID)},
		},
		Type:       corev1.SecretTypeOpaque,
		StringData: data,
	}
	_, err := l.cs.CoreV1().Secrets(l.cfg.Namespace).Create(ctx, sec, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		_, err = l.cs.CoreV1().Secrets(l.cfg.Namespace).Update(ctx, sec, metav1.UpdateOptions{})
	}
	if err != nil {
		return fmt.Errorf("upsert session secret: %w", err)
	}
	return nil
}

// ReapWorker deletes the session's Job and its pods. Called by the control plane
// only after the session's data is confirmed persisted — never automatically.
// Foreground propagation so the pods go with the Job.
func (l *Launcher) ReapWorker(ctx context.Context, sessionID string) error {
	policy := metav1.DeletePropagationForeground
	// delete the JIT secret first (best-effort) — its lifetime is the session's.
	if err := l.cs.CoreV1().Secrets(l.cfg.Namespace).Delete(ctx, secretName(sessionID), metav1.DeleteOptions{}); err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("delete session secret: %w", err)
	}
	err := l.cs.BatchV1().Jobs(l.cfg.Namespace).Delete(ctx, jobName(sessionID), metav1.DeleteOptions{
		PropagationPolicy: &policy,
	})
	if err != nil {
		return fmt.Errorf("delete job: %w", err)
	}
	return nil
}
