"""Headless chat client for e2e verification: watch a chat session, read the first
answer, send a follow-up, read the second answer. Mirrors what chat.html does.

Usage: py scripts/chat_client.py <session_id> [ws_base]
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
        answers, sent_followup = [], False
        while True:
            m = json.loads(await asyncio.wait_for(ws.recv(), timeout=20))
            if m.get("type") == "control":
                continue
            if m["type"] == "StepCompleted" and m["payload"].get("answer"):
                ans = m["payload"]["assistant"]
                answers.append(ans)
                print(f"answer {len(answers)}: {ans[:70]}", flush=True)
                if len(answers) == 1 and not sent_followup:
                    await ws.send(json.dumps({"action": "intervene", "cmd": "inject_message",
                                              "payload": {"message": "and what about shipping?"}}))
                    sent_followup = True
                elif len(answers) >= 2:
                    print("CHAT_OK two turns", flush=True)
                    return 0
            if m["type"] in ("TaskCompleted", "TaskFailed"):
                print("ended:", m["type"], flush=True)
                return 0 if len(answers) >= 2 else 1


if __name__ == "__main__":
    sid = sys.argv[1]
    base = sys.argv[2] if len(sys.argv) > 2 else "ws://localhost:8080"
    sys.exit(asyncio.run(main(sid, base)))
