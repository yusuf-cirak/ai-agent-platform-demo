"""Container entrypoint. Reads the task from env, runs one session, exits.

Faz 1: emits to stdout with the mock LLM. Faz 3 swaps the sink/control for the
gRPC stream to the control plane (env CONTROL_PLANE_ADDR).
"""

from __future__ import annotations

import os
import sys

from .control import NullChannel
from .events import StdoutSink
from .loop import run
from .store import LocalFirstSink, LocalStore


def main() -> int:
    session_id = os.environ.get("SESSION_ID", "local-session")
    work_id = os.environ.get("WORK_ID", "local-work")
    # local-first: every event hits Limbo before going downstream
    store = LocalStore(os.environ.get("LOCAL_DB", f"/tmp/{session_id}.db"))

    addr = os.environ.get("CONTROL_PLANE_ADDR")
    session = None
    if addr:
        from .grpc_client import GrpcSession  # lazy: stdout path needs no grpc
        session = GrpcSession(addr, session_id, work_id, store)
        session.start()
        sink = LocalFirstSink(store, session)
        control = session  # poll() commands down the same stream
    else:
        sink = LocalFirstSink(store, StdoutSink())
        control = NullChannel()

    try:
        status = run(
            os.environ.get("TASK", "demo task"),
            session_id=session_id,
            work_id=work_id,
            sink=sink,
            control=control,
            gate=os.environ.get("GATE", "").lower() in ("1", "true", "yes"),
            step_delay=float(os.environ.get("STEP_DELAY", "0") or "0"),
        )
    finally:
        if session:
            session.close()
        store.close()
    return 0 if status == "completed" else 1


if __name__ == "__main__":
    sys.exit(main())
