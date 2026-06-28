// Package k8s launches one ephemeral worker Job per session (the LoL/GameLift
// model: a pod spun up for the session that reports to the API and dies on finish).
package k8s

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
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
}

type Launcher struct {
	cs  *kubernetes.Clientset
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

func ptrBool(b bool) *bool    { return &b }
func ptrInt64(i int64) *int64 { return &i }

func jobName(sessionID string) string {
	short := strings.ReplaceAll(sessionID, "-", "")
	if len(short) > 12 {
		short = short[:12]
	}
	return "worker-" + short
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
	Token      string // per-pod auth token, injected as WORKER_TOKEN env
	Traceparent string // W3C traceparent so the worker's session span joins the CP trace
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
	if spec.LoopPrompt != "" {
		env = append(env, corev1.EnvVar{Name: "LOOP_PROMPT", Value: spec.LoopPrompt})
	}
	if spec.Token != "" {
		env = append(env, corev1.EnvVar{Name: "WORKER_TOKEN", Value: spec.Token})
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
					RestartPolicy: corev1.RestartPolicyNever,
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot:   ptrBool(true),
						RunAsUser:      ptrInt64(1000),
						FSGroup:        ptrInt64(1000),
						SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
					},
					Volumes: []corev1.Volume{
						{Name: "tmp", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
						{Name: "workspace", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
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

// ReapWorker deletes the session's Job and its pods. Called by the control plane
// only after the session's data is confirmed persisted — never automatically.
// Foreground propagation so the pods go with the Job.
func (l *Launcher) ReapWorker(ctx context.Context, sessionID string) error {
	policy := metav1.DeletePropagationForeground
	err := l.cs.BatchV1().Jobs(l.cfg.Namespace).Delete(ctx, jobName(sessionID), metav1.DeleteOptions{
		PropagationPolicy: &policy,
	})
	if err != nil {
		return fmt.Errorf("delete job: %w", err)
	}
	return nil
}
