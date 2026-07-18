# Worker pod hardening

Every ephemeral worker pod (one per session) runs untrusted, LLM-driven code (a sandbox
terminal + tools). The launcher (`apps/api/internal/k8s/launcher.go`) applies these by
default:

## securityContext (applied automatically, works on any cluster)

- `runAsNonRoot: true`, `runAsUser: 1000`
- `readOnlyRootFilesystem: true` (writable `emptyDir` only for `/tmp` + `/workspace`)
- `allowPrivilegeEscalation: false`
- `capabilities.drop: ["ALL"]`
- `seccompProfile: RuntimeDefault`
- CPU/memory requests + limits (runaway protection)
- Secrets (per-pod worker token, CP-resolved credentials incl. `MODEL_CRED`) delivered via a
  per-session JIT k8s Secret + `secretKeyRef`, never plaintext in the pod spec.

## NetworkPolicy (requires a policy-enforcing CNI)

`infra/deploy/worker-networkpolicy.yaml` is a default-deny-egress policy selecting worker pods by
`app: agent-worker` (the label the launcher sets), allowing egress only to DNS, the control
plane, and the LiteLLM proxy. **Apply it in-cluster:**

```bash
kubectl apply -f infra/deploy/worker-networkpolicy.yaml
```

It only takes effect on a CNI that enforces NetworkPolicy (Calico, Cilium, …). Docker
Desktop / plain kind do NOT enforce it — the policy is inert there (documented; no error).

## gVisor / runsc sandbox (opt-in, kernel-level isolation)

Off by default. To run worker pods under a sandboxed runtime, set on the control plane:

```
WORKER_RUNTIME_CLASS=gvisor
```

The launcher then sets `spec.runtimeClassName` on each worker Job pod. Requirements on the
cluster:

1. A container runtime with gVisor installed on the nodes (`runsc` via containerd
   `runtimeclasses`), e.g. the `gvisor` RuntimeClass on GKE Sandbox, or a self-managed
   containerd config.
2. A matching `RuntimeClass` object, e.g.:

```yaml
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata:
  name: gvisor
handler: runsc
```

Empty `WORKER_RUNTIME_CLASS` (the default) leaves `runtimeClassName` unset → the node's
default runtime, i.e. current behavior. This makes gVisor a prod opt-in without breaking
dev/Docker-Desktop (which has no runsc).
