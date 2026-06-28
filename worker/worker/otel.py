"""OpenTelemetry tracing for the worker — the app-level observability seam.

Every tool call, LLM call, and step becomes a span, so "what is the agent doing"
is answerable per session. Soft dependency: if opentelemetry isn't installed the
helpers degrade to no-ops, so tests and the stdout path run unchanged.

Exporter: OTLP when OTEL_EXPORTER_OTLP_ENDPOINT is set, else console.
"""

from __future__ import annotations

import os
from contextlib import contextmanager
from typing import Any

try:
    from opentelemetry import trace
    from opentelemetry.sdk.resources import Resource
    from opentelemetry.sdk.trace import TracerProvider
    from opentelemetry.sdk.trace.export import BatchSpanProcessor, ConsoleSpanExporter
    _HAVE_OTEL = True
except ImportError:  # otel not installed -> no-op
    _HAVE_OTEL = False

_tracer = None


def setup(service_name: str = "agent-worker", session_id: str = "") -> None:
    """Configure the global tracer once. Safe to call when otel is absent."""
    global _tracer
    if not _HAVE_OTEL or _tracer is not None:
        return
    resource = Resource.create({"service.name": service_name, "session.id": session_id})
    provider = TracerProvider(resource=resource)
    endpoint = os.getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
    if endpoint:
        from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
        provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter(endpoint=endpoint + "/v1/traces")))
    else:
        provider.add_span_processor(BatchSpanProcessor(ConsoleSpanExporter()))
    trace.set_tracer_provider(provider)
    _tracer = trace.get_tracer("worker")
    # join the control-plane trace if a parent was propagated via env (one trace per session)
    tp = os.environ.get("TRACEPARENT")
    if tp:
        from opentelemetry import context as _ctx
        from opentelemetry.propagate import extract
        _ctx.attach(extract({"traceparent": tp}))


def inject_metadata() -> list[tuple[str, str]]:
    """W3C trace headers for outgoing gRPC metadata, so control-plane RPCs join this trace."""
    if not _HAVE_OTEL:
        return []
    from opentelemetry.propagate import inject
    carrier: dict[str, str] = {}
    inject(carrier)
    return list(carrier.items())


@contextmanager
def span(name: str, **attrs: Any):
    """Span context manager. Yields the span (or None when otel is absent)."""
    if not _HAVE_OTEL or _tracer is None:
        yield None
        return
    with _tracer.start_as_current_span(name) as s:
        for k, v in attrs.items():
            s.set_attribute(k, v)
        yield s


def flush() -> None:
    """Force-export spans before the process exits (Batch processor is async)."""
    if not _HAVE_OTEL or _tracer is None:
        return
    trace.get_tracer_provider().force_flush()
