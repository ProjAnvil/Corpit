---
name: python-bridge
description: |
  Python script execution capability via the uv runtime. Activated when an
  agent needs to fetch external URL content, run a pre-registered Python
  helper script, or otherwise leverage Python ecosystem libraries without
  the user having to pre-install Python.
version: 1.0.0
---

# Python Bridge Skill

You have access to a Python execution bridge through the
`corpit_run_python_script` MCP tool. This lets you leverage the Python
ecosystem's libraries (HTTP fetching, parsing, data analysis) on the user's
behalf without requiring them to pre-install Python or any packages — `uv`
auto-provisions an isolated environment per call.

## How It Works

- **Runtime**: scripts are executed via `uv` — a Rust-based Python package
  manager that auto-downloads Python and dependencies on demand.
- **Isolation**: each invocation runs in an isolated, ephemeral environment
  declared by the script's PEP 723 inline metadata. Packages installed for
  one call do NOT leak into subsequent calls or the user's system Python.
- **Dependencies**: declared inline at the top of each script
  (`# /// script` block). `uv` installs them on first use, then caches.

## Available Scripts

### `fetch_url_text`

Fetch a URL and return its response body as text.

**When to use**: retrieving documentation, API specs, JSON endpoints, or
any plain-text HTTP resource that does not need browser-style rendering.

**Input**:
```json
{
    "script_name": "fetch_url_text",
    "args": {
        "url": "https://example.com",
        "timeout": 30.0
    }
}
```

`url` is required (string). `timeout` is optional (float seconds, default
30.0).

**Output**:
```json
{
    "stdout": "...",
    "stderr": "...",
    "exit_code": 0,
    "result": {
        "content": "<full response body as text>",
        "status_code": 200,
        "error": null
    }
}
```

**Exit codes**:
- `0` — HTTP round-trip succeeded (the response itself may still be a 4xx
  or 5xx; check `result.status_code`).
- `1` — transport failure (DNS error, timeout, malformed args). See
  `result.error` for the cause.

**Limits**:
- Response bodies larger than 1 MiB are truncated (a marker is appended).
- Redirects are followed automatically.

## Security Boundaries (Important)

You CANNOT run arbitrary Python code. The bridge only accepts a fixed set
of pre-registered script names enumerated in the tool's `script_name`
schema field. Any other name is rejected by the server — there is no way
to pass a file path, a code string, or a script name outside the
whitelist.

This is intentional: it keeps the Python bridge inside Corpit's review
boundary. New scripts are added by Corpit maintainers modifying Go source
code and shipping a new release — not by you at runtime.

## Usage Etiquette

- Prefer this bridge over asking the user to run `curl` or `wget` for
  simple URL fetches; it keeps the request within the audit trail and
  respects the agent sandbox policy.
- For paginated or rate-limited APIs, throttle your calls (one request per
  tool invocation; do not loop inside a single script).
- If a fetch fails with a transport error, surface the error message to
  the user rather than retrying blindly — the failure is often a DNS /
  network / proxy issue only they can resolve.

## Error Handling

If `corpit_run_python_script` returns an error:
- `script not whitelisted` — you asked for a name that isn't registered.
  Check the schema's `enum` for the allowed list.
- `script execution failed` — the script ran but `uv` could not start,
  the script raised an unhandled exception, or the context timed out.
  Inspect the error chain and `stderr` for diagnostics.
- `uv manager not initialized` — server-side wiring bug; report to the
  operator.

## Limitations

- **No arbitrary code execution**: only whitelisted scripts listed in the
  tool schema's `script_name` enum are available.
- **Timeout**: scripts have a server-side context timeout (60s default
  for the MCP tool path). Long-running fetches will be killed.
- **Network access**: subject to the agent's sandbox policy. In
  `restricted` mode the sandbox may deny the call entirely; in `open`
  mode it is allowed but logged.
- **Output size**: large responses (>1 MiB) are truncated by the script.

---

## Mounting This Skill (Operator Notes)

This file is a reference template. To make it active for a Corpit agent,
copy it to the agent's workspace skills directory following the DSN_6
convention:

```
~/.corpit/corps/{corp}/agents/{agent}/skills/python-bridge.md
```

`WorkspaceManager.LoadSkills` reads every `*.md` file in that directory,
parses the YAML frontmatter, and injects the body into the agent's system
prompt at boot time. Reboot the agent (or restart the engine) after
dropping the file in place.
