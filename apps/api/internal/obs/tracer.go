// Package obs is the control plane's tracing seam: OTLP distributed tracing when
// OTEL_EXPORTER_OTLP_ENDPOINT is set, a no-op otherwise (dev/tests run unchanged).
package obs

import (
	"context"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// Init configures the global tracer + W3C propagator. Returns a shutdown func (flushes
// the batch exporter). No endpoint -> no-op provider so spans cost nothing in dev/tests.
func Init(ctx context.Context, service string) func(context.Context) error {
	otel.SetTextMapPropagator(propagation.TraceContext{})
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") == "" {
		return func(context.Context) error { return nil }
	}
	exp, err := otlptracehttp.New(ctx) // reads OTEL_EXPORTER_OTLP_ENDPOINT
	if err != nil {
		return func(context.Context) error { return nil }
	}
	res, _ := resource.New(ctx, resource.WithAttributes(attribute.String("service.name", service)))
	tp := sdktrace.NewTracerProvider(sdktrace.WithBatcher(exp), sdktrace.WithResource(res))
	otel.SetTracerProvider(tp)
	return tp.Shutdown
}

// Tracer is the control plane's tracer (no-op when Init found no endpoint).
func Tracer() oteltrace.Tracer { return otel.Tracer("control-plane") }
