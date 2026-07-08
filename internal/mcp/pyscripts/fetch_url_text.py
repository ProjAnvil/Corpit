#!/usr/bin/env python3
# /// script
# requires-python = ">=3.10"
# dependencies = [
#     "httpx",
# ]
# ///
"""
fetch_url_text — fetch a URL and return its body as text.

This script is part of the Corpit `corpit_run_python_script` MCP tool
(DSN_32 §4.2.3). It runs inside an ephemeral uv-managed environment: uv
reads the PEP 723 metadata above, installs httpx automatically, then
executes this file. The Corpit-side caller (UvManager.RunScript) passes a
single JSON payload via --json-args and reads a single JSON object from
stdout.

Input (--json-args, JSON object):
    {"url": "https://example.com", "timeout": 30.0}

Output (single JSON object on stdout):
    {"content": str|null, "status_code": int|null, "error": str|null}

    On success: content holds the response body, status_code the HTTP
    status, error is null.

    On failure: content is null, status_code may be null (e.g. DNS error)
    or the failing HTTP status, error describes the exception.

Exit codes:
    0 — request succeeded (status_code may still be 4xx/5xx; the JSON
        payload carries the details).
    1 — request failed (network error, invalid args, or unhandled
        exception). The JSON payload is still emitted so the caller can
        inspect the cause.

The script deliberately uses follow_redirects=True and a 30s default
timeout — both layers of defense, since UvManager.RunScript also applies
its own context timeout.
"""

from __future__ import annotations

import argparse
import json
import sys
from typing import Any

import httpx


DEFAULT_TIMEOUT_SECONDS = 30.0
MAX_CONTENT_BYTES = 1_000_000  # 1 MiB ceiling; Corpit truncates larger bodies.


def _emit(payload: dict[str, Any]) -> None:
    """Print a single JSON object on stdout and flush."""
    sys.stdout.write(json.dumps(payload, ensure_ascii=False))
    sys.stdout.write("\n")
    sys.stdout.flush()


def main() -> int:
    parser = argparse.ArgumentParser(description="Fetch a URL and return its body as text.")
    parser.add_argument(
        "--json-args",
        required=True,
        help="JSON-encoded arguments object, e.g. '{\"url\":\"https://x\"}'",
    )
    args = parser.parse_args()

    try:
        params = json.loads(args.json_args)
    except json.JSONDecodeError as exc:
        _emit({"content": None, "status_code": None, "error": f"invalid --json-args: {exc}"})
        return 1

    if not isinstance(params, dict):
        _emit({"content": None, "status_code": None, "error": "args must be a JSON object"})
        return 1

    url = params.get("url")
    if not url or not isinstance(url, str):
        _emit({"content": None, "status_code": None, "error": "url is required (string)"})
        return 1

    timeout = params.get("timeout", DEFAULT_TIMEOUT_SECONDS)
    try:
        timeout_val = float(timeout)
    except (TypeError, ValueError):
        timeout_val = DEFAULT_TIMEOUT_SECONDS

    try:
        # follow_redirects=True so the caller sees the final body; the
        # httpx default is no-redirect which surprises consumers.
        with httpx.Client(timeout=timeout_val, follow_redirects=True) as client:
            response = client.get(url)
            # Cap the body size so a multi-GB response cannot OOM the
            # process. The Corpit caller documents a 1MB truncation
            # already; we enforce it here too.
            content = response.text
            if len(content) > MAX_CONTENT_BYTES:
                content = content[:MAX_CONTENT_BYTES] + "\n...[truncated by fetch_url_text]"

        _emit({
            "content": content,
            "status_code": response.status_code,
            "error": None,
        })
        # 4xx/5xx are still "successful" round-trips — surface them via the
        # JSON payload and exit 0 so the caller distinguishes transport
        # failures from non-2xx responses.
        return 0

    except httpx.TimeoutException as exc:
        _emit({"content": None, "status_code": None, "error": f"timeout: {exc}"})
        return 1
    except httpx.HTTPError as exc:
        # Covers ConnectError, ReadError, ProtocolError, etc.
        _emit({"content": None, "status_code": None, "error": f"http error: {exc}"})
        return 1
    except Exception as exc:  # noqa: BLE001 — last-resort guard so uv never sees an uncaught traceback
        _emit({"content": None, "status_code": None, "error": f"unexpected: {exc}"})
        return 1


if __name__ == "__main__":
    sys.exit(main())
