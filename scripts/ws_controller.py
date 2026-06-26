"""Headless WS controller for the e2e demo: watch a session, take the controller
lock, inject a message, and approve every gated tool until the task completes.

Usage: py scripts/ws_controller.py <session_id> [ws_base]
Mirrors what the web UI does by hand.
"""

from __future__ import annotations

import asyncio
import json
import sys

import websockets


async def main(session_id: str, base: str) -> int:
    uri = f"{base}/sessions/{session_id}/watch?last_seq=0"
    async with websockets.connect(uri) as ws:
        await ws.send(json.dumps({"action": "acquire"}))
        injected = False
        while True:
            msg = json.loads(await asyncio.wait_for(ws.recv(), timeout=20))
            if msg.get("type") == "control":
                print("control:", msg, flush=True)
                continue

            print("event:", msg["seq"], msg["type"], msg.get("payload"), flush=True)
            t = msg["type"]
            if t == "PlanCreated" and not injected:
                await ws.send(json.dumps({"action": "intervene", "cmd": "inject_message",
                                          "payload": {"message": "stay concise"}}))
                injected = True
            elif t == "ToolRequested":
                rid = msg["payload"]["request_id"]
                await ws.send(json.dumps({"action": "intervene", "cmd": "approve_tool",
                                          "payload": {"request_id": rid}}))
            elif t in ("TaskCompleted", "TaskFailed"):
                print("DONE", t, flush=True)
                return 0 if t == "TaskCompleted" else 1


if __name__ == "__main__":
    sid = sys.argv[1]
    base = sys.argv[2] if len(sys.argv) > 2 else "ws://localhost:8080"
    sys.exit(asyncio.run(main(sid, base)))
