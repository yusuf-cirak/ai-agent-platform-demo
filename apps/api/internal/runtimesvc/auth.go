package runtimesvc

import (
	"context"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// TokenValidator checks a per-pod worker token (exists + not revoked).
type TokenValidator interface {
	ValidWorkerToken(ctx context.Context, token string) bool
}

// Auth gates worker requests behind their per-pod token. Register is exempt (an idle
// pool worker has no token until it's assigned). Disabled -> open (keyless dev/tests).
type Auth struct {
	v       TokenValidator
	enabled bool
}

func NewAuth(v TokenValidator, enabled bool) *Auth { return &Auth{v: v, enabled: enabled} }

func (a *Auth) check(ctx context.Context, method string) error {
	if !a.enabled || method == "/runtime.Runtime/Register" {
		return nil
	}
	md, _ := metadata.FromIncomingContext(ctx)
	t := md.Get("x-worker-token")
	if len(t) == 0 || !a.v.ValidWorkerToken(ctx, t[0]) {
		return status.Error(codes.Unauthenticated, "invalid or revoked worker token")
	}
	return nil
}

func (a *Auth) Unary(ctx context.Context, req any, info *grpc.UnaryServerInfo, h grpc.UnaryHandler) (any, error) {
	if err := a.check(ctx, info.FullMethod); err != nil {
		return nil, err
	}
	return h(ctx, req)
}

func (a *Auth) Stream(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, h grpc.StreamHandler) error {
	if err := a.check(ss.Context(), info.FullMethod); err != nil {
		return err
	}
	return h(srv, ss)
}
