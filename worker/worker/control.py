"""Human-in-the-loop control channel.

Control plane -> worker commands flow through here. Faz 1 uses in-memory
implementations; Faz 3 swaps in a gRPC-stream-backed channel without the
loop changing (same poll()/wait_tool_decision() surface).
"""

from __future__ import annotations

import threading
import time
from collections import deque
from dataclasses import dataclass, field
from enum import Enum
from typing import Any, Protocol


class CommandType(str, Enum):
    PAUSE = "pause"
    RESUME = "resume"
    CANCEL = "cancel"
    INJECT_MESSAGE = "inject_message"
    APPROVE_TOOL = "approve_tool"
    REJECT_TOOL = "reject_tool"
    ANSWER = "answer"  # response to an ask_user question
    SUSPEND = "suspend"  # pause the session resumably (e.g. credit limit) and let the pod die


@dataclass
class Command:
    type: CommandType
    payload: dict[str, Any] = field(default_factory=dict)


class ControlChannel(Protocol):
    def poll(self) -> list[Command]: ...


class NullChannel:
    """No interventions ever — default for an unattended run."""

    def poll(self) -> list[Command]:
        return []


class QueueChannel:
    """Thread-safe command queue. Tests/Faz1 push; the loop polls."""

    def __init__(self) -> None:
        self._q: deque[Command] = deque()
        self._lock = threading.Lock()

    def push(self, cmd: Command) -> None:
        with self._lock:
            self._q.append(cmd)

    def poll(self) -> list[Command]:
        with self._lock:
            out = list(self._q)
            self._q.clear()
        return out


class CancelledError(Exception):
    """Raised inside the loop when a cancel command is honoured."""


class SuspendRequested(Exception):
    """Raised inside the loop when a suspend command is honoured (resumable pause)."""
