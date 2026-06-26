"""The kagent agent loop: plan -> step -> (tool) -> events, with intervention points.

Runs once per session. Emits the kagent event stream and reacts to control
commands between steps (pause/resume/cancel/inject) and at tool calls (gate).
On completion it ships a memory record up for central pgvector write (Faz 6).
"""

from __future__ import annotations

import time
import traceback
from typing import Any

from . import otel, tools
from .control import CommandType, ControlChannel, NullChannel, CancelledError
from .events import Emitter, EventSink, EventType, StdoutSink
from .llm import LLM, default_llm


def _drain(emitter: Emitter, control: ControlChannel, injected: list[str], poll_interval: float) -> None:
    """Apply pending commands at a step boundary. Blocks while paused."""
    paused = False
    while True:
        for cmd in control.poll():
            if cmd.type == CommandType.CANCEL:
                raise CancelledError()
            if cmd.type == CommandType.INJECT_MESSAGE:
                msg = cmd.payload.get("message", "")
                injected.append(msg)
                emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "inject_message", "message": msg})
            elif cmd.type == CommandType.PAUSE:
                paused = True
                emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "pause"})
            elif cmd.type == CommandType.RESUME:
                paused = False
                emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "resume"})
        if not paused:
            return
        time.sleep(poll_interval)


def run(
    task: str,
    *,
    session_id: str,
    work_id: str,
    sink: EventSink | None = None,
    control: ControlChannel | None = None,
    llm: LLM | None = None,
    gate: bool = False,
    poll_interval: float = 0.05,
    step_delay: float = 0.0,
) -> str:
    """Execute one session. Returns final status: completed | cancelled | failed.

    step_delay slows each step so a human has time to intervene during the demo.
    """
    sink = sink or StdoutSink()
    control = control or NullChannel()
    llm = llm or default_llm()
    emitter = Emitter(session_id, work_id, sink)
    injected: list[str] = []

    otel.setup(session_id=session_id)
    session_span = otel.span("agent.session", **{"session.id": session_id, "task": task})
    session_span.__enter__()
    emitter.emit(EventType.TASK_STARTED, {"task": task})
    try:  # noqa: PLR1702
        with otel.span("llm.make_plan"):
            plan = llm.make_plan(task)
        emitter.emit(EventType.PLAN_CREATED, {"steps": [s.description for s in plan.steps]})

        results: list[Any] = []
        for i, step in enumerate(plan.steps):
            _drain(emitter, control, injected, poll_interval)
            if step_delay:
                time.sleep(step_delay)
                _drain(emitter, control, injected, poll_interval)  # catch commands that arrived during the wait
            result: Any = None
            with otel.span(f"step.{i}", **{"step.index": i, "step.tool": step.tool or ""}):
                if step.tool:
                    result = tools.dispatch(emitter, control, step.tool, step.args, gate=gate, poll_interval=poll_interval)
                    results.append(result)
            emitter.emit(EventType.STEP_COMPLETED, {"step": i, "description": step.description, "result": result})

        summary = f"task={task!r} steps={len(plan.steps)} injected={injected} results={results}"
        with otel.span("llm.embed"):
            embedding = llm.embed(summary)
        emitter.emit(EventType.STORE_MEMORY, {"content": summary, "embedding": embedding})
        emitter.emit(EventType.TASK_COMPLETED, {"summary": summary})
        return "completed"
    except CancelledError:
        emitter.emit(EventType.TASK_FAILED, {"error": "cancelled by human", "step": "interrupt"})
        return "cancelled"
    except Exception as exc:  # noqa: BLE001 — runtime must report, not crash silently
        emitter.emit(EventType.TASK_FAILED, {"error": str(exc), "trace": traceback.format_exc()})
        return "failed"
    finally:
        session_span.__exit__(None, None, None)
        otel.flush()
