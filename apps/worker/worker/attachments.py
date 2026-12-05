"""Image / PDF input: files a human attaches to a chat message.

The control plane has already validated type + size; the worker re-checks (never trust the
wire), saves each file under WORKSPACE/uploads/ and builds an OpenAI-style multimodal user
message from the saved copies. Only the paths go into the event log, so a resumed session
rebuilds the same message from the workspace (and the agent's tools can open the files too).
"""

from __future__ import annotations

import base64
import os
import re
from typing import Any

from . import exectools

MIMES = {"image/png": ".png", "image/jpeg": ".jpg", "image/gif": ".gif", "image/webp": ".webp",
         "application/pdf": ".pdf"}
MAX_BYTES = 5 * 1024 * 1024  # all attachments of one message together
MAX_FILES = 4


def save(attachments: list[dict] | None) -> list[dict]:
    """Validate + store attachments; returns refs [{path, mime}] (workspace-relative paths).
    Anything invalid is skipped — a bad attachment must not take the session down."""
    refs: list[dict] = []
    total = 0
    for a in (attachments or [])[:MAX_FILES]:
        mime = str(a.get("mime", ""))
        if mime not in MIMES:
            continue
        try:
            raw = base64.b64decode(str(a.get("data", "")), validate=True)
        except Exception:  # noqa: BLE001
            continue
        total += len(raw)
        if not raw or total > MAX_BYTES:
            continue
        stem = re.sub(r"[^A-Za-z0-9_-]", "_", os.path.splitext(os.path.basename(str(a.get("name") or "file")))[0])[:60]
        rel = f"uploads/{stem or 'file'}{MIMES[mime]}"  # extension from the validated type, not the client
        n = 1
        while os.path.exists(exectools._path(rel)):  # never overwrite an earlier upload
            n += 1
            rel = f"uploads/{stem or 'file'}-{n}{MIMES[mime]}"
        p = exectools._path(rel)
        os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, "wb") as f:
            f.write(raw)
        refs.append({"path": rel, "mime": mime})
    return refs


def content(text: str, refs: list[dict] | None) -> Any:
    """The user message content: plain text, or text + image/file parts when files are attached."""
    if not refs:
        return text
    parts: list[dict] = []
    notes: list[str] = []
    for r in refs:
        rel, mime = str(r.get("path", "")), str(r.get("mime", ""))
        try:
            if mime not in MIMES:
                raise ValueError(mime)
            with open(exectools._path(rel), "rb") as f:
                url = f"data:{mime};base64," + base64.b64encode(f.read(MAX_BYTES + 1)).decode()
        except Exception:  # noqa: BLE001 — e.g. resumed without a persistent workspace
            notes.append(f"[attachment {rel} is no longer available]")
            continue
        notes.append(f"[attached file saved in the workspace: {rel}]")
        if mime == "application/pdf":
            parts.append({"type": "file", "file": {"filename": os.path.basename(rel), "file_data": url}})
        else:
            parts.append({"type": "image_url", "image_url": {"url": url}})
    return [{"type": "text", "text": "\n".join([text, *notes]).strip()}, *parts]


def from_payload(payload: dict) -> tuple[Any, list[dict]]:
    """(message content, attachment refs) for an inject_message command payload."""
    refs = save(payload.get("attachments"))
    return content(str(payload.get("message", "")), refs), refs
