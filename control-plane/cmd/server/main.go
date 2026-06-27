package main

import (
	"context"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"aapcp/internal/api"
	"aapcp/internal/bus"
	"aapcp/internal/embed"
	"aapcp/internal/k8s"
	"aapcp/internal/pb"
	"aapcp/internal/pool"
	"aapcp/internal/runtimesvc"
	"aapcp/internal/scheduler"
	"aapcp/internal/store"
	"aapcp/internal/ws"
	"aapcp/web"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// workerAuthInterceptor gates Register (which hands out session assignments) behind a
// shared secret when WORKER_TOKEN is set. Empty token = open (keyless dev). Other RPCs
// are unaffected. NOTE: plaintext transport — pair with TLS/mTLS for real deployments.
func workerAuthInterceptor(token string) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		if token != "" && info.FullMethod == "/runtime.Runtime/Register" {
			md, _ := metadata.FromIncomingContext(ctx)
			if t := md.Get("x-worker-token"); len(t) == 0 || t[0] != token {
				return nil, status.Error(codes.Unauthenticated, "invalid worker token")
			}
		}
		return handler(ctx, req)
	}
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

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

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
	var sched *scheduler.Scheduler
	if os.Getenv("LAUNCH_K8S") != "" {
		launcher, err := k8s.NewLauncher(k8s.Config{
			Namespace:        env("K8S_NAMESPACE", "default"),
			Image:            env("WORKER_IMAGE", "aap-worker:latest"),
			ControlPlaneAddr: env("WORKER_CP_ADDR", "host.docker.internal:9090"),
			LiteLLMURL:       os.Getenv("LITELLM_URL"),
			StepDelay:        env("WORKER_STEP_DELAY", "0.3"),
			Gate:             os.Getenv("WORKER_GATE"),
		})
		if err != nil {
			log.Fatalf("k8s launcher: %v", err)
		}
		reaper = launcher
		apiLauncher = launcher
		sched = scheduler.New(st, launcher)
		log.Printf("k8s worker launch enabled (image=%s)", env("WORKER_IMAGE", "aap-worker:latest"))
	}

	// gRPC server for workers
	grpcAddr := env("GRPC_ADDR", ":9090")
	lis, err := net.Listen("tcp", grpcAddr)
	if err != nil {
		log.Fatalf("listen grpc: %v", err)
	}
	gs := grpc.NewServer(grpc.UnaryInterceptor(workerAuthInterceptor(env("WORKER_TOKEN", ""))))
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
	apiSrv := api.New(st).WithEmbedder(embed.Default()).WithPool(warmPool)
	if apiLauncher != nil {
		apiSrv = apiSrv.WithLauncher(apiLauncher)
	}
	if sched != nil {
		apiSrv = apiSrv.WithScheduler(sched)
	}
	mux := apiSrv.Routes()
	hub := ws.NewHub(st, broker, router)
	mux.HandleFunc("GET /sessions/{id}/watch", hub.Watch)
	mux.Handle("/", http.FileServerFS(must(fs.Sub(web.FS, "."))))
	hs := &http.Server{Addr: httpAddr, Handler: mux}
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
