"""gRPC channel that attaches the per-pod WORKER_TOKEN to every call, so the control
plane can authenticate the worker. Token is read at call time (it may be set after
Register, in warm-pool mode). No token -> a plain channel (keyless dev)."""

from __future__ import annotations

import collections
import os

import grpc

# Keepalive (detect dead control-plane connections) + bounded message sizes.
_CHAN_OPTS = [
    ("grpc.keepalive_time_ms", 60000),
    ("grpc.keepalive_timeout_ms", 20000),
    ("grpc.keepalive_permit_without_calls", 1),
    ("grpc.max_receive_message_length", 16 * 1024 * 1024),
    ("grpc.max_send_message_length", 16 * 1024 * 1024),
]


class _CCD(
    collections.namedtuple("_CCD", ("method", "timeout", "metadata", "credentials", "wait_for_ready", "compression")),
    grpc.ClientCallDetails,
):
    pass


class _TokenInterceptor(
    grpc.UnaryUnaryClientInterceptor,
    grpc.UnaryStreamClientInterceptor,
    grpc.StreamUnaryClientInterceptor,
    grpc.StreamStreamClientInterceptor,
):
    def __init__(self, token: str) -> None:
        self._t = token

    def _ccd(self, c):
        md = list(c.metadata or [])
        if self._t:
            md.append(("x-worker-token", self._t))
        from . import otel  # inject W3C trace context so CP RPCs join the worker's trace
        md.extend(otel.inject_metadata())
        return _CCD(c.method, c.timeout, md, c.credentials, c.wait_for_ready, c.compression)

    def intercept_unary_unary(self, cont, c, req):
        return cont(self._ccd(c), req)

    def intercept_unary_stream(self, cont, c, req):
        return cont(self._ccd(c), req)

    def intercept_stream_unary(self, cont, c, it):
        return cont(self._ccd(c), it)

    def intercept_stream_stream(self, cont, c, it):
        return cont(self._ccd(c), it)


def channel(addr: str) -> grpc.Channel:
    """mTLS channel when client certs are present (automatic), else insecure (dev).
    Token (when set) is attached on top via the interceptor."""
    certs = os.environ.get("CERTS_DIR", "/certs")
    ca, crt, key = (os.path.join(certs, f) for f in ("ca.crt", "client.crt", "client.key"))
    if os.path.exists(ca) and os.path.exists(crt) and os.path.exists(key):
        with open(ca, "rb") as f:
            ca_b = f.read()
        with open(crt, "rb") as f:
            crt_b = f.read()
        with open(key, "rb") as f:
            key_b = f.read()
        creds = grpc.ssl_channel_credentials(root_certificates=ca_b, private_key=key_b, certificate_chain=crt_b)
        ch = grpc.secure_channel(addr, creds, options=_CHAN_OPTS)
    else:
        ch = grpc.insecure_channel(addr, options=_CHAN_OPTS)
    # always intercept (inject trace context; add the token when present)
    return grpc.intercept_channel(ch, _TokenInterceptor(os.environ.get("WORKER_TOKEN", "")))
