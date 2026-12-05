#!/usr/bin/env python3
"""Eval regression gate: run the workspace's eval cases and fail when quality drops.

Uses the platform's own eval feature (cases = task + rubric per agent, judged 0-100 by the
ops model): POST /api/evals/run launches one session per case, GET /api/evals judges the
finished runs. This script waits for the new runs, compares each case's score with a
committed baseline and exits non-zero on a regression — so any CI runner (or `task eval-gate`
before a merge) can block on it. Stdlib only.

  exit 0  no regression
  exit 1  regression (a case dropped more than --tolerance, scored under --min-score,
          or its session failed)
  exit 2  could not evaluate (API unreachable, nothing launched, timeout)

Needs a running control plane with workers + an LLM behind LiteLLM (real model calls: this
costs tokens). Auth: set EVAL_EMAIL / EVAL_PASSWORD, or run the API with AUTH_DISABLED=1.

  python scripts/eval_gate.py                      # gate against evals/baseline.json
  python scripts/eval_gate.py --update-baseline    # record the current scores as the baseline
  python scripts/eval_gate.py --self-test          # check the gate logic offline
"""

from __future__ import annotations

import argparse
import http.cookiejar
import json
import os
import sys
import time
import urllib.error
import urllib.request

DONE = {"completed", "failed", "cancelled", "suspended"}


def evaluate(runs: list[dict], baseline: dict, tolerance: int, min_score: int) -> list[str]:
    """Return the list of regressions (empty = gate passes). runs: [{key, status, score}];
    baseline: {key: score}. key = "<agent>: <task>", so a baseline survives a re-seeded DB."""
    problems = []
    for r in runs:
        label = f"case {r['key'][:70]!r}"
        if r.get("status") != "completed":
            problems.append(f"{label}: session {r.get('status')}")
            continue
        score = r.get("score")
        if score is None:
            problems.append(f"{label}: not scored (judge unavailable)")
            continue
        base = baseline.get(r["key"])
        if score < min_score:
            problems.append(f"{label}: score {score} < minimum {min_score}")
        elif base is not None and score < base - tolerance:
            problems.append(f"{label}: score {score} dropped from baseline {base} (tolerance {tolerance})")
    for key in sorted(set(baseline) - {r["key"] for r in runs}):
        problems.append(f"case {key[:70]!r}: in the baseline but did not run (deleted or launch failed)")
    return problems


def _self_test() -> None:
    run = lambda key, score, status="completed": {"key": key, "status": status, "score": score}  # noqa: E731
    base = {"a": 90, "b": 80}
    assert evaluate([run("a", 85), run("b", 80)], base, 10, 60) == []                 # within tolerance
    assert len(evaluate([run("a", 70), run("b", 80)], base, 10, 60)) == 1             # dropped 20
    assert len(evaluate([run("a", 90), run("b", 55)], {}, 10, 60)) == 1               # under the floor
    assert len(evaluate([run("a", None), run("b", 80)], base, 10, 60)) == 1           # unscored
    assert len(evaluate([run("a", 95, "failed"), run("b", 80)], base, 10, 60)) == 1   # session failed
    assert len(evaluate([run("a", 95)], base, 10, 60)) == 1                           # baseline case missing
    assert evaluate([run("a", 95), run("b", 80), run("new", 75)], base, 10, 60) == [] # new case: floor only
    print("eval_gate self-test passed")


class Api:
    def __init__(self, base: str) -> None:
        self.base = base.rstrip("/")
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))

    def call(self, method: str, path: str, body: dict | None = None):
        req = urllib.request.Request(self.base + path, method=method,
                                     data=json.dumps(body).encode() if body is not None else None,
                                     headers={"Content-Type": "application/json"})
        with self.opener.open(req, timeout=120) as resp:
            raw = resp.read()
        return json.loads(raw) if raw.strip() else None


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--base-url", default=os.environ.get("BASE_URL", "http://localhost:8080"))
    ap.add_argument("--baseline", default=os.path.join(os.path.dirname(__file__), "..", "evals", "baseline.json"))
    ap.add_argument("--agent", default="", help="only run this agent id's cases")
    ap.add_argument("--tolerance", type=int, default=10, help="allowed score drop per case (judge noise)")
    ap.add_argument("--min-score", type=int, default=60, help="absolute floor for every case")
    ap.add_argument("--timeout", type=int, default=900, help="seconds to wait for the runs")
    ap.add_argument("--update-baseline", action="store_true")
    ap.add_argument("--self-test", action="store_true")
    args = ap.parse_args()
    if args.self_test:
        _self_test()
        return 0

    api = Api(args.base_url)
    try:
        if os.environ.get("EVAL_EMAIL"):
            api.call("POST", "/api/auth/login",
                     {"email": os.environ["EVAL_EMAIL"], "password": os.environ.get("EVAL_PASSWORD", "")})
        before = {r["id"] for r in (api.call("GET", "/api/evals") or {}).get("runs") or []}
        launched = (api.call("POST", "/api/evals/run" + (f"?agent={args.agent}" if args.agent else "")) or {}).get("launched", 0)
        if not launched:
            print("eval gate: no eval run was launched (no cases, or launches failed)", file=sys.stderr)
            return 2
        print(f"eval gate: launched {launched} run(s), waiting up to {args.timeout}s ...")
        deadline = time.time() + args.timeout
        while True:
            # GET /evals also judges finished-but-unscored runs, so polling it drives scoring
            data = api.call("GET", "/api/evals") or {}
            cases = data.get("cases") or []
            runs = [r for r in data.get("runs") or [] if r["id"] not in before]
            pending = [r for r in runs if r.get("status") not in DONE
                       or (r.get("status") == "completed" and r.get("score") is None)]
            if len(runs) >= launched and not pending:
                break
            if time.time() > deadline:
                print(f"eval gate: timed out with {len(pending)} run(s) unfinished/unscored", file=sys.stderr)
                return 2
            time.sleep(5)
    except (urllib.error.URLError, OSError, ValueError) as e:
        print(f"eval gate: cannot evaluate against {args.base_url}: {e}", file=sys.stderr)
        return 2

    agents = {c["id"]: c.get("agent_name", "") for c in cases}
    for r in runs:
        r["key"] = f"{agents.get(r['case_id'], '')}: {r.get('task', '')}"
        print(f"  {r.get('score')!s:>4}  {r.get('status'):<10} {r['key'][:80]}")
    if args.update_baseline:
        scored = {r["key"]: r["score"] for r in runs if r.get("score") is not None}
        os.makedirs(os.path.dirname(os.path.abspath(args.baseline)), exist_ok=True)
        with open(args.baseline, "w", encoding="utf-8") as f:
            json.dump(scored, f, indent=2, sort_keys=True)
            f.write("\n")
        print(f"eval gate: baseline written ({len(scored)} case(s)) -> {args.baseline}")
        return 0
    baseline = {}
    if os.path.exists(args.baseline):
        with open(args.baseline, encoding="utf-8") as f:
            baseline = json.load(f)
    else:
        print(f"eval gate: no baseline at {args.baseline} — only the --min-score floor applies")
    problems = evaluate(runs, baseline, args.tolerance, args.min_score)
    for p in problems:
        print("REGRESSION: " + p, file=sys.stderr)
    print(f"eval gate: {'FAILED' if problems else 'passed'} ({len(runs)} run(s), {len(problems)} regression(s))")
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main())
