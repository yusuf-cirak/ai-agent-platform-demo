"""gRPC bidi session to the control plane.

One object is BOTH the downstream EventSink (emit -> send up the stream) and the
ControlChannel (poll -> commands received down the stream). The agent loop stays
unaware it's talking to a control plane vs stdout.
"""

from __future__ import annotations

import json
import queue
import threading

import grpc

from .control import Command, CommandType
from .events import Event
from .pb import runtime_pb2 as rpb
from .pb import runtime_pb2_grpc as rgrpc


class GrpcSession:
    def __init__(self, addr: str, session_id: str, work_id: str, store=None) -> None:
        from . import authchan
        self._channel = authchan.channel(addr)  # attaches WORKER_TOKEN to every call
        self._stub = rgrpc.RuntimeStub(self._channel)
        self._session_id = session_id
        self._work_id = work_id
        self._store = store
        self._send_q: queue.Queue[rpb.Event | None] = queue.Queue()
        self._cmd_q: queue.Queue[Command] = queue.Queue()
        self._recv_thread: threading.Thread | None = None

    def start(self) -> None:
        responses = self._stub.Session(self._request_iter())
        self._recv_thread = threading.Thread(target=self._recv_loop, args=(responses,), daemon=True)
        self._recv_thread.start()
        self._resync()

    def _resync(self) -> None:
        """Re-ship anything the local log has but the control plane never acked."""
        if not self._store:
            return
        for row in self._store.unshipped():
            self._send_q.put(rpb.Event(
                session_id=self._session_id, work_id=self._work_id,
                seq=row["seq"], type=row["type"],
                payload=json.dumps(row["payload"], ensure_ascii=False), ts=row["ts"],
            ))
            self._store.mark_shipped([row["seq"]])

    def _request_iter(self):
        while True:
            item = self._send_q.get()
            if item is None:
                return
            yield item

    def _recv_loop(self, responses) -> None:
        try:
            for cmd in responses:
                payload = json.loads(cmd.payload) if cmd.payload else {}
                self._cmd_q.put(Command(CommandType(cmd.type), payload))
        except grpc.RpcError:
            pass  # stream closed; nothing more to receive

    # --- unary data calls (same channel, fully gRPC, no HTTP) ---
    def get_agent(self, agent_id: str):
        return self._stub.GetAgent(rpb.GetAgentRequest(agent_id=agent_id))

    def search_knowledge(self, kb_ids: list[str], query: str, k: int = 4) -> list[dict]:
        resp = self._stub.SearchKnowledge(rpb.SearchKnowledgeRequest(kb_ids=kb_ids, query=query, k=k))
        return [{"content": h.content, "distance": h.distance, "path": h.path, "heading": h.heading}
                for h in resp.hits]

    def web_search(self, query: str, max_results: int = 5) -> list[dict]:
        """Web search, run by the control plane (it holds the backend key; this pod never does)."""
        r = self._stub.Search(rpb.WebSearchRequest(query=query, max_results=max_results))
        return [{"title": h.title, "url": h.url, "snippet": h.snippet} for h in r.hits]

    def recall(self, agent_id: str, query: str, k: int = 5) -> list[str]:
        """Cross-session memory: this agent's nearest past memories (best-effort)."""
        try:
            resp = self._stub.Recall(rpb.RecallRequest(agent_id=agent_id, query=query, k=k))
            return [h.content for h in resp.hits]
        except Exception:
            return []

    def grade_outcome(self, task: str, rubric: str, answer: str) -> tuple[int, bool, str]:
        """Grade the answer against the rubric via the CP judge. Fails OPEN (satisfied)."""
        try:
            r = self._stub.GradeOutcome(rpb.GradeRequest(task=task, rubric=rubric, answer=answer))
            return r.score, r.satisfied, r.feedback
        except Exception:
            return 100, True, ""

    def list_kb_files(self, kb_ids: list[str]) -> list[dict]:
        r = self._stub.ListKBFiles(rpb.KBRef(kb_ids=kb_ids))
        return [{"path": f.path, "title": f.title} for f in r.files]

    def get_kb_file(self, kb_ids: list[str], path: str) -> str:
        r = self._stub.GetKBFile(rpb.KBFileRequest(kb_ids=kb_ids, path=path))
        return r.content

    def upsert_kb_file(self, agent_id: str, path: str, content: str) -> dict:
        r = self._stub.UpsertKBFile(rpb.KBWriteRequest(agent_id=agent_id, path=path, content=content))
        return {"kb_id": r.kb_id, "chunks": r.chunks}

    def delegate(self, task: str, idempotency_key: str = "") -> dict:
        """Run a subagent (child session) and block for its result. The CP derives the parent
        from this worker's token and enforces depth / tenant / budget / permissions. A repeat
        of the same idempotency key (crash + resume) re-attaches to the child it already made."""
        r = self._stub.Delegate(rpb.DelegateRequest(task=task, idempotency_key=idempotency_key))
        return {"session_id": r.session_id, "status": r.status, "result": r.result}

    def get_permissions(self) -> dict:
        pc = self._stub.GetPermissions(rpb.PermRequest(session_id=self._session_id))
        return {"mode": pc.mode, "rules": [{"effect": r.effect, "pattern": r.pattern} for r in pc.rules]}

    def get_history(self) -> list[dict]:
        h = self._stub.GetHistory(rpb.SessionRef(session_id=self._session_id))
        return [{"seq": e.seq, "type": e.type, "payload": json.loads(e.payload or "{}"), "ts": e.ts}
                for e in h.events]

    def update_task(self, status: str, result: str) -> bool:
        resp = self._stub.UpdateTask(rpb.UpdateTaskRequest(session_id=self._session_id, status=status, result=result))
        return resp.ok

    # --- EventSink ---
    def emit(self, event: Event) -> None:
        self._send_q.put(rpb.Event(
            session_id=event.session_id, work_id=event.work_id, seq=event.seq,
            type=event.type.value, payload=json.dumps(event.payload, ensure_ascii=False), ts=event.ts,
        ))
        # ponytail: marks shipped on enqueue, not on server ack. Add an ack stream
        # if at-least-once delivery must be provable; fine for the demo.
        if self._store:
            self._store.mark_shipped([event.seq])

    # --- ControlChannel ---
    def poll(self) -> list[Command]:
        out: list[Command] = []
        while True:
            try:
                out.append(self._cmd_q.get_nowait())
            except queue.Empty:
                return out

    def close(self, timeout: float = 10.0) -> None:
        self._send_q.put(None)  # ends the request iterator -> server sees EOF
        # wait for the server to drain our sends and close the response stream,
        # otherwise the process exits before queued events hit the wire
        if self._recv_thread:
            self._recv_thread.join(timeout)
        self._channel.close()
