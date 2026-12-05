package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"aapcp/internal/api"
	"aapcp/internal/auth"
	"aapcp/internal/bus"
	"aapcp/internal/embed"
	"aapcp/internal/k8s"
	"aapcp/internal/obs"
	"aapcp/internal/pb"
	"aapcp/internal/pool"
	"aapcp/internal/runtimesvc"
	"aapcp/internal/scheduler"
	"aapcp/internal/triggers"
	"aapcp/internal/store"
	"aapcp/internal/ws"
	"aapcp/web"

	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/keepalive"
)

// recoverPanic turns a handler panic into a 500 instead of crashing the process.
func recoverPanic(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("panic %s %s: %v", r.Method, r.URL.Path, rec)
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// bodyLimit caps request bodies (memory-DoS guard); /upload manages its own larger limit.
func bodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/upload") {
			r.Body = http.MaxBytesReader(w, r.Body, 8<<20)
		}
		next.ServeHTTP(w, r)
	})
}

// serverTLS builds mTLS server credentials from dir (server.crt/key + ca.crt for
// client verification). Returns ok=false when certs are absent -> caller runs insecure.
func serverTLS(dir string) (credentials.TransportCredentials, bool) {
	cert, err := tls.LoadX509KeyPair(dir+"/server.crt", dir+"/server.key")
	if err != nil {
		return nil, false
	}
	ca, err := os.ReadFile(dir + "/ca.crt")
	if err != nil {
		return nil, false
	}
	cp := x509.NewCertPool()
	if !cp.AppendCertsFromPEM(ca) {
		return nil, false
	}
	return credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    cp,
		MinVersion:   tls.VersionTLS12,
	}), true
}

func must(fsys fs.FS, err error) fs.FS {
	if err != nil {
		log.Fatalf("embed fs: %v", err)
	}
	return fsys
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envDuration(k string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(k)); err == nil && d > 0 {
		return d
	}
	return def
}

// janitor periodically removes what ended sessions leave behind:
//   - workspace PVCs of sessions that will not run again (terminal; or suspended / crashed and
//     idle for WORKSPACE_PVC_TTL, default 7 days) — only claims the launcher created,
//   - hidden per-chat agents no session needs any more (CHAT_AGENT_TTL, default 7 days).
func janitor(ctx context.Context, st *store.Store, launcher *k8s.Launcher) {
	pvcTTL := envDuration("WORKSPACE_PVC_TTL", 7*24*time.Hour)
	chatTTL := envDuration("CHAT_AGENT_TTL", 7*24*time.Hour)
	sweep := func() {
		if launcher != nil {
			gone, err := launcher.GCWorkspaces(ctx, pvcTTL, time.Now(), func(ctx context.Context, prefix string) (k8s.SessionState, error) {
				found, status, last, err := st.WorkspaceSessionState(ctx, prefix)
				return k8s.SessionState{Found: found, Status: status, LastActive: last}, err
			})
			if err != nil {
				log.Printf("janitor: workspace gc: %v", err)
			} else if len(gone) > 0 {
				log.Printf("janitor: deleted %d unused workspace claim(s): %v", len(gone), gone)
			}
		}
		if n, err := st.DeleteStaleChatAgents(ctx, chatTTL); err != nil {
			log.Printf("janitor: chat agents: %v", err)
		} else if n > 0 {
			log.Printf("janitor: deleted %d stale chat agent(s)", n)
		}
	}
	t := time.NewTicker(envDuration("JANITOR_INTERVAL", time.Hour))
	defer t.Stop()
	for {
		sweep() // first sweep at startup
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	shutdownTracing := obs.Init(ctx, "control-plane") // distributed tracing (OTLP); no-op without an endpoint
	defer func() { _ = shutdownTracing(context.Background()) }()

	dsn := env("DATABASE_URL", "postgres://aap:aap@localhost:5432/aap?sslmode=disable")
	st, err := store.New(ctx, dsn)
	if err != nil {
		log.Fatalf("store: %v", err)
	}
	defer st.Close()

	router := runtimesvc.NewCommandRouter()
	broker := bus.NewBroker(env("REDIS_ADDR", "localhost:6379"))
	defer broker.Close()

	// Worker launcher (optional). When enabled it is BOTH the Job launcher (api)
	// and the Reaper (runtime svc reaps the pod after data is persisted).
	var reaper runtimesvc.Reaper
	var apiLauncher api.Launcher
	var k8sLauncher *k8s.Launcher // nil without LAUNCH_K8S
	var sched *scheduler.Scheduler
	if os.Getenv("LAUNCH_K8S") != "" {
		launcher, err := k8s.NewLauncher(k8s.Config{
			Namespace:        env("K8S_NAMESPACE", "default"),
			Image:            env("WORKER_IMAGE", "aap-worker:latest"),
			ControlPlaneAddr: env("WORKER_CP_ADDR", "host.docker.internal:9090"),
			LiteLLMURL:       os.Getenv("LITELLM_URL"),
			StepDelay:        env("WORKER_STEP_DELAY", "0.3"),
			Gate:             os.Getenv("WORKER_GATE"),
			RuntimeClassName: os.Getenv("WORKER_RUNTIME_CLASS"), // e.g. "gvisor" to sandbox worker pods (needs runsc on nodes)
			WorkspacePVCSize: os.Getenv("WORKER_WORKSPACE_PVC"), // e.g. "1Gi": workspace survives pod crash / suspend-resume
		})
		if err != nil {
			log.Fatalf("k8s launcher: %v", err)
		}
		reaper = launcher
		apiLauncher = launcher
		k8sLauncher = launcher
		sched = scheduler.New(st, launcher)
		sched.StartReadvance(ctx) // re-advance running loops so worker-cap-deferred tasks resume
		log.Printf("k8s worker launch enabled (image=%s)", env("WORKER_IMAGE", "aap-worker:latest"))
	}

	// gRPC server for workers
	grpcAddr := env("GRPC_ADDR", ":9090")
	lis, err := net.Listen("tcp", grpcAddr)
	if err != nil {
		log.Fatalf("listen grpc: %v", err)
	}
	// Secure mode = mTLS certs present -> require client certs AND enforce per-pod tokens.
	// No certs -> insecure + no enforcement (keyless dev/tests). Automatic, not a flag.
	opts := []grpc.ServerOption{}
	secure := false
	if creds, ok := serverTLS(env("CERTS_DIR", "apps/worker/certs")); ok {
		opts = append(opts, grpc.Creds(creds))
		secure = true
		log.Printf("gRPC mTLS enabled (client cert required + token auth)")
	} else {
		log.Printf("gRPC insecure (no certs found — dev mode)")
	}
	authmw := runtimesvc.NewAuth(st, secure)
	opts = append(opts,
		grpc.StatsHandler(otelgrpc.NewServerHandler()), // trace each RPC + extract worker->CP context
		grpc.UnaryInterceptor(authmw.Unary), grpc.StreamInterceptor(authmw.Stream),
		grpc.MaxRecvMsgSize(16<<20), // bound inbound messages (event payloads, history)
		grpc.KeepaliveEnforcementPolicy(keepalive.EnforcementPolicy{MinTime: 15 * time.Second, PermitWithoutStream: true}),
		grpc.KeepaliveParams(keepalive.ServerParameters{Time: 60 * time.Second, Timeout: 20 * time.Second}),
	)
	gs := grpc.NewServer(opts...)
	rtServer := runtimesvc.NewServer(st, router, broker, reaper, embed.Default()) // events→Redis; agent/kb over gRPC
	warmPool := pool.New() // pre-warmed workers Register here; empty pool -> sessions fall back to Jobs
	rtServer.SetPool(warmPool)
	if sched != nil {
		rtServer.SetAdvancer(sched) // advance the work DAG when a task session ends
	}
	pb.RegisterRuntimeServer(gs, rtServer)
	go func() {
		log.Printf("gRPC on %s", grpcAddr)
		if err := gs.Serve(lis); err != nil {
			log.Fatalf("grpc serve: %v", err)
		}
	}()

	// HTTP server: REST + WebSocket viewer hub
	httpAddr := env("HTTP_ADDR", ":8080")
	apiSrv := api.New(st).WithEmbedder(embed.Default()).WithPool(warmPool).WithCommands(router)
	go janitor(ctx, st, k8sLauncher)
	if apiLauncher != nil {
		apiSrv = apiSrv.WithLauncher(apiLauncher)
	}
	if sched != nil {
		apiSrv = apiSrv.WithScheduler(sched)
	}
	rtServer.SetDelegator(apiSrv) // delegate tool: subagents launch through the same path as sessions
	mux := apiSrv.Routes()
	triggers.Start(ctx, st, apiSrv.LaunchTriggerSession, apiSrv.PollConnectorTrigger) // cron: cron + connector-poll triggers
	hub := ws.NewHub(st, broker, router)
	mux.HandleFunc("GET /api/sessions/{id}/watch", hub.Watch) // product: cockpit live viewer
	mux.HandleFunc("GET /api/sessions/{id}/stream", hub.Stream) // SSE live view (replaces /watch on the web)
	mux.HandleFunc("POST /api/sessions/{id}/control", hub.Control) // SSE screen's control channel
	mux.Handle("/cockpit/", web.Cockpit()) // embedded Vite/React SPA; index.html fallback
	mux.Handle("/", http.FileServerFS(must(fs.Sub(web.FS, "."))))

	// Auth: resolve the logged-in user + active workspace into the request context. Disabled
	// (default-admin bypass) for keyless dev/tests unless a real admin is seeded.
	// Auth is ON by default; disable ONLY on an explicit AUTH_DISABLED opt-out. Previously a
	// missing AAP_ADMIN_EMAIL silently disabled auth — a prod footgun (forget the env → open
	// server). Signup is a public path, so the first tenant can still be created when authed.
	authDisabled := env("AUTH_DISABLED", "") != ""
	if e, p := env("AAP_ADMIN_EMAIL", ""), env("AAP_ADMIN_PASSWORD", ""); e != "" && p != "" {
		if err := st.SeedAdmin(ctx, e, p); err != nil {
			log.Printf("seed admin: %v", err)
		}
	}
	if authDisabled {
		log.Printf("!! AUTH_DISABLED is set — all requests run as default-workspace owner (DEV ONLY; never in prod).")
	}
	// Clerk session-JWT verification is additive: enabled only when CLERK_SECRET_KEY is set.
	// No key + not disabled → legacy cookie/session path still works.
	clerkVerifier := auth.NewClerkVerifier()
	if clerkVerifier.Enabled() {
		log.Printf("Clerk auth enabled (session-JWT verification; Clerk org = tenant).")
	}
	requireAuth := auth.Require(st, authDisabled, clerkVerifier)
	hs := &http.Server{
		Addr:              httpAddr,
		Handler:           recoverPanic(bodyLimit(requireAuth(auth.EnforceWrite(otelhttp.NewHandler(mux, "http"))))),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      120 * time.Second, // WS hijacks the conn, so streaming viewers are unaffected
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	go func() {
		log.Printf("HTTP on %s", httpAddr)
		if err := hs.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http serve: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down")
	gs.GracefulStop()
	_ = hs.Shutdown(context.Background())
}
