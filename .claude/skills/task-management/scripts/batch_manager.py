#!/usr/bin/env python3
"""
Task Batch Manager - Persistent state machine for agent task orchestration.

Solves the fundamental limitation of pure-prompt batch execution: the LLM
loses track of batch state mid-execution as context grows. This script acts
as a persistent state machine stored on disk (keyed by session_id), so the
orchestrating agent never has to rely on in-context memory for batch state.

Usage:
  python batch_manager.py plan     --session <id> --tasks <json_or_path>
  python batch_manager.py next     --session <id>
  python batch_manager.py complete --session <id> --task <name>
  python batch_manager.py fail     --session <id> --task <name> [--error <msg>]
  python batch_manager.py status   --session <id>
  python batch_manager.py done     --session <id>
  python batch_manager.py resume   --session <id>
  python batch_manager.py list
  python batch_manager.py cleanup  [--older-than <days>]

State file location: <project_root>/.claude/workflow/{session_id}.json
"""

import argparse
import json
import math
import sys
from datetime import datetime, timezone
from pathlib import Path

DEFAULT_BATCH_SIZE = 5
PROJECT_MARKERS = ("CLAUDE.md", ".git", "Cargo.toml")


def _find_project_root() -> Path:
    """Walk up from this script until a directory containing a project marker."""
    p = Path(__file__).resolve()
    for parent in p.parents:
        if any((parent / m).exists() for m in PROJECT_MARKERS):
            return parent
    raise FileNotFoundError("Cannot locate project root (no marker found)")


SESSIONS_DIR = _find_project_root() / ".claude" / "workflow"


def session_path(session_id: str) -> Path:
    return SESSIONS_DIR / f"{session_id}.json"


def load_state(session_id: str) -> dict:
    path = session_path(session_id)
    if not path.exists():
        _die(f"Session not found: {session_id}\n  Expected: {path}")
    with open(path, "r", encoding="utf-8") as f:
        return json.load(f)


def save_state(state: dict) -> None:
    path = session_path(state["session_id"])
    SESSIONS_DIR.mkdir(parents=True, exist_ok=True)
    state["updated_at"] = _now()
    with open(path, "w", encoding="utf-8") as f:
        json.dump(state, f, indent=2, ensure_ascii=False)


def _now() -> str:
    return datetime.now(timezone.utc).isoformat()


def _die(msg: str, code: int = 1) -> None:
    print(json.dumps({"error": msg}))
    sys.exit(code)


def _ok(data: dict) -> None:
    print(json.dumps(data, ensure_ascii=False, indent=2))


def _find_task(state: dict, identifier: str):
    identifier_lower = identifier.lower()
    for t in state["tasks"]:
        if (
            t["name"].lower() == identifier_lower
            or str(t["id"]).lower() == identifier_lower
        ):
            return t
    return None


def _maybe_close_batch(state: dict) -> None:
    current_batch = next(
        (b for b in state["batches"] if b["status"] == "in_progress"), None
    )
    if current_batch is None:
        return
    tasks_by_id = {t["id"]: t for t in state["tasks"]}
    settled = {"done", "failed", "skipped"}
    all_settled = all(
        tasks_by_id[tid]["status"] in settled for tid in current_batch["task_ids"]
    )
    if all_settled:
        current_batch["status"] = "done"


def _summary(state: dict) -> dict:
    tasks = state["tasks"]
    total = len(tasks)
    done = sum(1 for t in tasks if t["status"] == "done")
    failed = sum(1 for t in tasks if t["status"] == "failed")
    skipped = sum(1 for t in tasks if t["status"] == "skipped")
    pending = sum(1 for t in tasks if t["status"] == "pending")
    return {
        "total": total,
        "done": done,
        "failed": failed,
        "skipped": skipped,
        "pending": pending,
    }


def _parse_tasks_input(tasks_input: str) -> list[dict]:
    """Parse tasks from a JSON string or a file path."""
    path = Path(tasks_input).expanduser()
    if path.exists():
        with open(path, "r", encoding="utf-8") as f:
            data = json.load(f)
    else:
        data = json.loads(tasks_input)

    if isinstance(data, list):
        return data
    elif isinstance(data, dict) and "tasks" in data:
        return data["tasks"]
    else:
        raise ValueError("Tasks must be a JSON array or an object with a 'tasks' key")


def cmd_plan(args):
    """
    Parse task list, build batch plan, persist to session file.

    Each task in the input should have:
      - name (required): unique task identifier
      - description (optional): what this task does
      - metadata (optional): arbitrary key-value pairs for the agent

    The LLM only calls `next` to get each batch after planning.
    """
    try:
        tasks_raw = _parse_tasks_input(args.tasks)
    except Exception as e:
        _die(f"Failed to parse tasks: {e}")
        return

    if not tasks_raw:
        _die("No tasks provided.")
        return

    batch_size = args.batch_size or DEFAULT_BATCH_SIZE

    tasks = []
    for i, t in enumerate(tasks_raw):
        if not isinstance(t, dict) or "name" not in t:
            _die(f"Task at index {i} must be a dict with a 'name' field")
            return

        dependencies = t.get("depends_on", [])
        dep_names = dependencies if isinstance(dependencies, list) else [dependencies]

        entry = {
            "id": i,
            "name": t["name"],
            "description": t.get("description", ""),
            "status": "pending",
            "error": None,
            "completed_at": None,
            "depends_on": dep_names,
            "assignee": t.get("assignee"),
            "metadata": t.get("metadata", {}),
        }
        tasks.append(entry)

    # Topological sort respecting dependencies
    pending_tasks = _topo_sort(tasks)
    pending_ids = [t["id"] for t in pending_tasks]

    batches = []
    for batch_idx in range(math.ceil(len(pending_ids) / batch_size)):
        start = batch_idx * batch_size
        end = min(start + batch_size, len(pending_ids))
        batches.append(
            {
                "batch_num": batch_idx + 1,
                "task_ids": pending_ids[start:end],
                "status": "pending",
            }
        )

    state = {
        "session_id": args.session,
        "created_at": _now(),
        "updated_at": _now(),
        "batch_size": batch_size,
        "parallel": args.parallel,
        "fail_fast": args.fail_fast,
        "tasks": tasks,
        "batches": batches,
        "current_batch_num": 0,
    }

    save_state(state)

    _ok(
        {
            "status": "planned",
            "session_id": args.session,
            "total_tasks": len(tasks),
            "ready_tasks": len(pending_tasks),
            "total_batches": len(batches),
            "batch_size": batch_size,
            "state_file": str(session_path(args.session)),
        }
    )


def _topo_sort(tasks: list[dict]) -> list[dict]:
    """Sort tasks respecting depends_on. Tasks with unresolvable deps go last."""
    name_to_task = {t["name"]: t for t in tasks}
    visited = set()
    result = []
    visiting = set()

    def visit(name: str):
        if name in visited:
            return
        if name in visiting:
            return  # cycle detected, skip
        visiting.add(name)
        task = name_to_task.get(name)
        if task:
            for dep in task.get("depends_on", []):
                visit(dep)
            visited.add(name)
            result.append(task)
        visiting.discard(name)

    for t in tasks:
        visit(t["name"])

    # Add any tasks not yet visited (orphan deps etc.)
    for t in tasks:
        if t["name"] not in visited:
            result.append(t)

    return result


def _tasks_ready(state: dict) -> list[dict]:
    """Return pending tasks whose dependencies are all settled (done/skipped)."""
    settled = {"done", "skipped"}
    task_status = {t["name"]: t["status"] for t in state["tasks"]}
    ready = []
    for t in state["tasks"]:
        if t["status"] != "pending":
            continue
        deps = t.get("depends_on", [])
        if all(task_status.get(d) in settled for d in deps):
            ready.append(t)
    return ready


def cmd_next(args):
    """
    Return the next batch of ready tasks and mark it in_progress.
    Respects task dependencies - only returns tasks whose deps are done.

    Exit code:
      0  - returned a batch (check 'tasks' in JSON output)
      2  - no more batches (all done or fail_fast triggered)
    """
    state = load_state(args.session)
    batches = state["batches"]
    tasks_by_id = {t["id"]: t for t in state["tasks"]}

    # Check for an in-progress batch first (idempotent after crash)
    in_progress = next((b for b in batches if b["status"] == "in_progress"), None)
    if in_progress:
        batch = in_progress
    else:
        # Find next pending batch
        batch = next((b for b in batches if b["status"] == "pending"), None)
        if batch is None:
            _ok({"status": "no_more_batches", "all_done": True})
            sys.exit(2)
        batch["status"] = "in_progress"
        state["current_batch_num"] = batch["batch_num"]
        save_state(state)

    batch_tasks = [tasks_by_id[tid] for tid in batch["task_ids"]]
    ready_tasks = _tasks_ready(state)
    ready_names = {t["name"] for t in ready_tasks}

    # Filter to only ready tasks within the batch
    executable = [t for t in batch_tasks if t["name"] in ready_names]

    _ok(
        {
            "status": "batch_ready",
            "batch_num": batch["batch_num"],
            "total_batches": len(batches),
            "batch_size": state["batch_size"],
            "executable_tasks": executable,
            "blocked_in_batch": [
                t for t in batch_tasks if t["name"] not in ready_names
            ],
        }
    )


def cmd_complete(args):
    """Mark a single task as done."""
    state = load_state(args.session)
    task = _find_task(state, args.task)
    if task is None:
        _die(f"Task not found: {args.task}")
        return

    task["status"] = "done"
    task["completed_at"] = _now()

    _maybe_close_batch(state)
    save_state(state)
    _ok({"status": "task_marked_done", "task": args.task, **_summary(state)})


def cmd_fail(args):
    """Mark a single task as failed."""
    state = load_state(args.session)
    task = _find_task(state, args.task)
    if task is None:
        _die(f"Task not found: {args.task}")
        return

    task["status"] = "failed"
    task["error"] = args.error or "unknown error"
    task["completed_at"] = _now()

    _maybe_close_batch(state)

    if state.get("fail_fast"):
        for t in state["tasks"]:
            if t["status"] == "pending":
                t["status"] = "skipped"
        for b in state["batches"]:
            if b["status"] == "pending":
                b["status"] = "skipped"

    save_state(state)
    _ok({"status": "task_marked_failed", "task": args.task, **_summary(state)})


def cmd_status(args):
    """Print a progress summary."""
    state = load_state(args.session)
    summary = _summary(state)
    current_batch = next(
        (b for b in state["batches"] if b["status"] == "in_progress"), None
    )

    failed_tasks = [
        {"name": t["name"], "error": t["error"]}
        for t in state["tasks"]
        if t["status"] == "failed"
    ]

    _ok(
        {
            "session_id": args.session,
            "state_file": str(session_path(args.session)),
            "current_batch": current_batch["batch_num"] if current_batch else None,
            "total_batches": len(state["batches"]),
            "batch_size": state["batch_size"],
            "failed_tasks": failed_tasks,
            **summary,
        }
    )


def cmd_done(args):
    """
    Check whether all tasks have been processed.
    Exit 0 = all done (or fail_fast triggered).
    Exit 1 = still work remaining.
    """
    state = load_state(args.session)
    pending = [t for t in state["tasks"] if t["status"] == "pending"]
    in_progress_batch = next(
        (b for b in state["batches"] if b["status"] == "in_progress"), None
    )

    if not pending and in_progress_batch is None:
        _ok({"done": True, **_summary(state)})
        sys.exit(0)
    else:
        _ok({"done": False, "pending_tasks": len(pending), **_summary(state)})
        sys.exit(1)


def cmd_resume(args):
    """
    Show what is still pending / in-progress after a crash.
    Does NOT modify state - purely read.
    """
    state = load_state(args.session)
    in_progress_batch = next(
        (b for b in state["batches"] if b["status"] == "in_progress"), None
    )
    pending_tasks = [t for t in state["tasks"] if t["status"] == "pending"]
    failed_tasks = [t for t in state["tasks"] if t["status"] == "failed"]

    tasks_by_id = {t["id"]: t for t in state["tasks"]}
    in_progress_tasks = []
    if in_progress_batch:
        in_progress_tasks = [
            tasks_by_id[tid]
            for tid in in_progress_batch["task_ids"]
            if tasks_by_id[tid]["status"] == "pending"
        ]

    ready_tasks = _tasks_ready(state)

    _ok(
        {
            "session_id": args.session,
            "in_progress_batch": in_progress_batch,
            "tasks_still_running": in_progress_tasks,
            "ready_to_execute": ready_tasks,
            "pending_tasks": pending_tasks,
            "failed_tasks": failed_tasks,
            **_summary(state),
        }
    )


def cmd_list(args):
    """List all sessions."""
    SESSIONS_DIR.mkdir(parents=True, exist_ok=True)
    sessions = []
    for path in sorted(SESSIONS_DIR.glob("*.json")):
        try:
            with open(path, "r", encoding="utf-8") as f:
                s = json.load(f)
            sessions.append(
                {
                    "session_id": s["session_id"],
                    "created_at": s.get("created_at"),
                    "updated_at": s.get("updated_at"),
                    "state_file": str(path),
                    **_summary(s),
                }
            )
        except Exception as e:
            sessions.append({"state_file": str(path), "error": str(e)})

    _ok({"sessions": sessions})


def cmd_cleanup(args):
    """Remove session files older than N days (default 7)."""
    from datetime import timedelta

    max_age_days = args.older_than or 7
    cutoff = datetime.now(timezone.utc) - timedelta(days=max_age_days)
    removed = []

    SESSIONS_DIR.mkdir(parents=True, exist_ok=True)
    for path in SESSIONS_DIR.glob("*.json"):
        try:
            with open(path, "r", encoding="utf-8") as f:
                s = json.load(f)
            updated_raw = s.get("updated_at") or s.get("created_at")
            if updated_raw:
                updated = datetime.fromisoformat(updated_raw)
                if updated < cutoff:
                    path.unlink()
                    removed.append(str(path))
        except Exception:
            pass

    _ok({"removed": removed, "count": len(removed)})


def main():
    parser = argparse.ArgumentParser(
        description="Task Batch Manager - persistent state for agent task orchestration"
    )
    sub = parser.add_subparsers(dest="command", required=True)

    p_plan = sub.add_parser(
        "plan", help="Parse task list and build batch plan"
    )
    p_plan.add_argument("--session", required=True, help="Session ID")
    p_plan.add_argument(
        "--tasks",
        required=True,
        help="JSON array of tasks, or path to a JSON file",
    )
    p_plan.add_argument(
        "--batch-size", type=int, default=None, help=f"Tasks per batch (default {DEFAULT_BATCH_SIZE})"
    )
    p_plan.add_argument(
        "--parallel", action="store_true", default=True, help="Enable parallel execution (default)"
    )
    p_plan.add_argument(
        "--fail-fast", action="store_true", default=False, help="Stop all on first failure"
    )

    p_next = sub.add_parser("next", help="Get the next batch of tasks")
    p_next.add_argument("--session", required=True)

    p_complete = sub.add_parser(
        "complete", help="Mark a task as successfully completed"
    )
    p_complete.add_argument("--session", required=True)
    p_complete.add_argument("--task", required=True, help="Task name or ID")

    p_fail = sub.add_parser("fail", help="Mark a task as failed")
    p_fail.add_argument("--session", required=True)
    p_fail.add_argument("--task", required=True)
    p_fail.add_argument("--error", default=None, help="Error message")

    p_status = sub.add_parser("status", help="Show current progress")
    p_status.add_argument("--session", required=True)

    p_done = sub.add_parser(
        "done", help="Check if all tasks are processed (exit 0=done, 1=pending)"
    )
    p_done.add_argument("--session", required=True)

    p_resume = sub.add_parser(
        "resume", help="Show what is still in-progress/pending (read-only)"
    )
    p_resume.add_argument("--session", required=True)

    sub.add_parser("list", help="List all sessions")

    p_cleanup = sub.add_parser("cleanup", help="Remove old session files")
    p_cleanup.add_argument(
        "--older-than", type=int, default=7, help="Remove sessions older than N days"
    )

    args = parser.parse_args()

    commands = {
        "plan": cmd_plan,
        "next": cmd_next,
        "complete": cmd_complete,
        "fail": cmd_fail,
        "status": cmd_status,
        "done": cmd_done,
        "resume": cmd_resume,
        "list": cmd_list,
        "cleanup": cmd_cleanup,
    }

    commands[args.command](args)


if __name__ == "__main__":
    main()
