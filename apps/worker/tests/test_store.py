"""Self-check for LocalStore (Limbo) + LocalFirstSink. Run: py worker/tests/test_store.py"""

from __future__ import annotations

import os
import sys
import tempfile

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker.events import CallbackSink, Event  # noqa: E402
from worker.loop import run  # noqa: E402
from worker.store import LocalFirstSink, LocalStore  # noqa: E402


def test_local_first_records_full_stream():
    with tempfile.TemporaryDirectory() as d:
        path = os.path.join(d, "events.db")
        store = LocalStore(path)
        downstream: list[Event] = []
        sink = LocalFirstSink(store, CallbackSink(downstream.append))

        status = run("2+2", session_id="s1", work_id="w1", sink=sink)
        assert status == "completed"

        rows = store.all()
        # local log mirrors the live stream exactly, in order
        assert [r["seq"] for r in rows] == [e.seq for e in downstream]
        assert [r["type"] for r in rows] == [e.type.value for e in downstream]
        # everything starts unshipped; resync would pick all of them up
        assert len(store.unshipped()) == len(rows)

        # simulate CP acking the first 3
        store.mark_shipped([1, 2, 3])
        assert [r["seq"] for r in store.unshipped()] == [r["seq"] for r in rows[3:]]

        # durability: reopen the file, data still there
        store.close()
        reopened = LocalStore(path)
        assert len(reopened.all()) == len(rows)
        reopened.close()


if __name__ == "__main__":
    test_local_first_records_full_stream()
    print("ok  test_local_first_records_full_stream\n\n1 passed")
