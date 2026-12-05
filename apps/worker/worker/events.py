"""kagent event schema + pluggable sink.

Source of truth for an agent run is the ordered stream of these events
(event sourcing — a run can be fully replayed from them). The worker only
*emits*; where they go (stdout now, gRPC stream in Faz 3) is the sink's job.
"""

from __future__ import annotations

import json
import sys
import threading
import time
from dataclasses import dataclass, field
from enum import Enum
from typing import Any, Callable, Protocol


class EventType(str, Enum):
    TASK_STARTED = "TaskStarted"
    PLAN_CREATED = "PlanCreated"
    STEP_COMPLETED = "StepCompleted"
    STREAM_DELTA = "StreamDelta"  # incremental assistant tokens (throttled) for the live view
    TOOL_REQUESTED = "ToolRequested"
    TOOL_EXECUTED = "ToolExecuted"
    HUMAN_INTERVENTION = "HumanIntervention"
    TASK_COMPLETED = "TaskCompleted"
    TASK_FAILED = "TaskFailed"
    TASK_SUSPENDED = "TaskSuspended"  # resumable pause (error/limit/human) — node dies, replay continues
    OUTCOME_EVALUATION = "OutcomeEvaluation"  # rubric-graded iteration verdict (score/satisfied/feedback)
    # internal: ship content+vector up for central pgvector write (Faz 6)
    STORE_MEMORY = "StoreMemory"


@dataclass
class Event:
    session_id: str
    work_id: str
    seq: int
    type: EventType
    payload: dict[str, Any] = field(default_factory=dict)
    ts: float = 0.0

    def to_dict(self) -> dict[str, Any]:
        return {
            "session_id": self.session_id,
            "work_id": self.work_id,
            "seq": self.seq,
            "type": self.type.value,
            "payload": self.payload,
            "ts": self.ts,
        }


class EventSink(Protocol):
    def emit(self, event: Event) -> None: ...


class StdoutSink:
    """Faz 1 sink — one JSON object per line (replayable log)."""

    def __init__(self, stream=sys.stdout) -> None:
        self._stream = stream

    def emit(self, event: Event) -> None:
        self._stream.write(json.dumps(event.to_dict(), ensure_ascii=False) + "\n")
        self._stream.flush()


class CallbackSink:
    """Collect events in-memory via a callback — used by the self-check."""

    def __init__(self, cb: Callable[[Event], None]) -> None:
        self._cb = cb

    def emit(self, event: Event) -> None:
        self._cb(event)


class Emitter:
    """Stamps monotonically increasing seq + ts and forwards to a sink."""

    def __init__(self, session_id: str, work_id: str, sink: EventSink, *,
                 clock: Callable[[], float] = time.time, seq_start: int = 0) -> None:
        self.session_id = session_id
        self.work_id = work_id
        self._sink = sink
        self._clock = clock
        self._seq = seq_start  # on resume, continue numbering past the recorded history
        self._lock = threading.Lock()

    def emit(self, type: EventType, payload: dict[str, Any] | None = None) -> Event:
        # seq assignment + sink write are one critical section: events reach the sink in seq
        # order even if a tool thread emits concurrently.
        with self._lock:
            self._seq += 1
            ev = Event(
                session_id=self.session_id,
                work_id=self.work_id,
                seq=self._seq,
                type=type,
                payload=payload or {},
                ts=self._clock(),
            )
            self._sink.emit(ev)
        return ev
