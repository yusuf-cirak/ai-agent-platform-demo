"""Worker-local event log on Limbo (Turso DB — SQLite rewritten in Rust).

Local-first: every event is written here BEFORE shipping upstream. If the
control-plane link drops, nothing is lost; on reconnect the worker resyncs
unshipped rows by seq. This is the game-server local replay-file pattern.
"""

from __future__ import annotations

import json
from typing import Any, Iterable

import limbo

from .events import Event, EventSink

_SCHEMA = """
CREATE TABLE IF NOT EXISTS local_events (
    seq     INTEGER PRIMARY KEY,
    type    TEXT NOT NULL,
    payload TEXT NOT NULL,
    ts      REAL NOT NULL,
    shipped INTEGER NOT NULL DEFAULT 0
)
"""


class LocalStore:
    def __init__(self, path: str) -> None:
        self._con = limbo.connect(path)
        self._cur = self._con.cursor()
        self._cur.execute(_SCHEMA)
        self._con.commit()

    def append(self, event: Event) -> None:
        self._cur.execute(
            "INSERT INTO local_events (seq, type, payload, ts, shipped) VALUES (?, ?, ?, ?, 0)",
            (event.seq, event.type.value, json.dumps(event.payload, ensure_ascii=False), event.ts),
        )
        self._con.commit()

    def mark_shipped(self, seqs: Iterable[int]) -> None:
        # ponytail: limbo 0.0.22 has no executemany; loop. Fine for our event volumes.
        for s in seqs:
            self._cur.execute("UPDATE local_events SET shipped = 1 WHERE seq = ?", (s,))
        self._con.commit()

    def unshipped(self) -> list[dict[str, Any]]:
        return self._rows("SELECT seq, type, payload, ts FROM local_events WHERE shipped = 0 ORDER BY seq")

    def all(self) -> list[dict[str, Any]]:
        return self._rows("SELECT seq, type, payload, ts FROM local_events ORDER BY seq")

    def _rows(self, sql: str) -> list[dict[str, Any]]:
        self._cur.execute(sql)
        return [
            {"seq": seq, "type": typ, "payload": json.loads(payload), "ts": ts}
            for (seq, typ, payload, ts) in self._cur.fetchall()
        ]

    def close(self) -> None:
        self._con.close()


class LocalFirstSink:
    """Write to LocalStore first, then forward downstream (gRPC/stdout)."""

    def __init__(self, store: LocalStore, downstream: EventSink) -> None:
        self._store = store
        self._downstream = downstream

    def emit(self, event: Event) -> None:
        self._store.append(event)
        self._downstream.emit(event)
