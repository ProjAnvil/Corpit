#!/usr/bin/env python3
# /// script
# requires-python = ">=3.10"
# dependencies = []
# ///
"""
hello_world — the minimal pre-registered Corpit Python script.

It exists for two reasons: as the smoke target of the TC-S1 end-to-end
scenario (new corp → hire agent → grant skill → set permission → room
instruction → corpit_run_python_script → "Hello, World!"), and as the
reference contract for every future pre-registered script.

I/O contract — identical to fetch_url_text (DSN_32 §4.2.3):

  Input:  a single JSON object delivered via --json-args (one argv
          element, never shell-interpolated).
          {"name": "World"}   (both keys optional; name defaults to "World")

  Output: a single JSON object on stdout, followed by a newline.
          {"message": "Hello, World!", "script": "hello_world", "error": null}

  Exit codes:
      0 — greeting emitted (payload carries the result)
      1 — invalid args or unexpected failure; the JSON payload is still
          emitted with a non-null "error" so the caller can inspect it.

The script deliberately depends on nothing beyond the standard library so
it executes under a bare python3 (the eval harness FakeUv) as well as under
`uv run --script` with the PEP 723 metadata above.
"""

from __future__ import annotations

import argparse
import json
import sys
from typing import Any


DEFAULT_NAME = "World"


def _emit(payload: dict[str, Any]) -> None:
    """Print a single JSON object on stdout and flush."""
    sys.stdout.write(json.dumps(payload, ensure_ascii=False))
    sys.stdout.write("\n")
    sys.stdout.flush()


def main() -> int:
    parser = argparse.ArgumentParser(description="Emit a greeting as JSON.")
    parser.add_argument(
        "--json-args",
        required=True,
        help="JSON-encoded arguments object, e.g. '{\"name\":\"World\"}'",
    )
    args = parser.parse_args()

    try:
        params = json.loads(args.json_args)
    except json.JSONDecodeError as exc:
        _emit({"message": None, "script": "hello_world", "error": f"invalid --json-args: {exc}"})
        return 1

    if not isinstance(params, dict):
        _emit({"message": None, "script": "hello_world", "error": "args must be a JSON object"})
        return 1

    name = params.get("name", DEFAULT_NAME)
    if not isinstance(name, str) or not name.strip():
        name = DEFAULT_NAME

    try:
        _emit({"message": f"Hello, {name}!", "script": "hello_world", "error": None})
        return 0
    except Exception as exc:  # noqa: BLE001 — last-resort guard so the caller always gets JSON
        _emit({"message": None, "script": "hello_world", "error": f"unexpected: {exc}"})
        return 1


if __name__ == "__main__":
    sys.exit(main())
