package scripts

// terntermPySource is written to <UserConfigDir>/Ternterm/scripts/ternterm.py
// so Python scripts have a zero-dependency stdlib client for Ternterm's local RPC.
const terntermPySource = `"""Ternterm zero-dependency script automation helper (Python stdlib only).

Usage:
    import ternterm as tt

    tt.send("ifconfig eth0\\r")
    m = tt.expect(r"inet (\\d+\\.\\d+\\.\\d+\\.\\d+)", timeout=5)
    tt.notify(f"Device IP: {m.group(1)}")

    for line in tt.lines():
        if "Kernel panic" in line:
            tt.highlight("#f85149")
            tt.notify("Kernel panic detected!")
"""

import json
import os
import re
import sys
import urllib.error
import urllib.request


# The line the script last read or matched: what highlight() marks by default.
_last_line = ""


class TerntermError(Exception):
    pass


class DisconnectedError(TerntermError):
    """Raised when the bound terminal session is disconnected (HTTP 410)."""


class TimeoutError(TerntermError):
    """Raised when expect / wait_disconnect / wait_reconnect times out (HTTP 408)."""


class Match:
    def __init__(self, matched: str, line: str, groups=None):
        self.matched = matched
        self.line = line
        self.groups = list(groups or [])

    def group(self, idx: int = 0) -> str:
        if idx == 0:
            return self.matched
        if 0 <= idx < len(self.groups):
            return self.groups[idx]
        raise IndexError(f"no such group {idx}")

    def __repr__(self) -> str:
        return f"Match(matched={self.matched!r}, line={self.line!r}, groups={self.groups!r})"


def _api_base() -> str:
    base = os.environ.get("TERNTERM_API", "").rstrip("/")
    if not base:
        raise TerntermError("TERNTERM_API is not set; run this script from Ternterm.")
    return base


def _headers() -> dict:
    tok = os.environ.get("TERNTERM_TOKEN", "")
    h = {"Content-Type": "application/json"}
    if tok:
        h["Authorization"] = f"Bearer {tok}"
    return h


def _post(path: str, payload: dict, timeout: float = 30.0) -> dict:
    data = json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(_api_base() + path, data=data, headers=_headers(), method="POST")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            body = resp.read().decode("utf-8")
            return json.loads(body) if body else {}
    except urllib.error.HTTPError as e:
        body = e.read().decode("utf-8", errors="replace")
        if e.code == 410:
            raise DisconnectedError(body or "session disconnected") from None
        if e.code == 408:
            raise TimeoutError(body or "timeout") from None
        raise TerntermError(f"HTTP {e.code}: {body}") from None


def _get(path: str, timeout: float = 30.0) -> dict:
    req = urllib.request.Request(_api_base() + path, headers=_headers(), method="GET")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            body = resp.read().decode("utf-8")
            return json.loads(body) if body else {}
    except urllib.error.HTTPError as e:
        body = e.read().decode("utf-8", errors="replace")
        if e.code == 410:
            raise DisconnectedError(body or "session disconnected") from None
        raise TerntermError(f"HTTP {e.code}: {body}") from None


def send(text: str) -> None:
    """Write text to the bound terminal session."""
    _post("/send", {"text": text})


def send_hex(hex_bytes: str) -> None:
    """Write raw hex bytes (e.g. 'AA 55 01 0D') to the bound terminal session."""
    _post("/send_hex", {"hex": hex_bytes})


def expect(pattern: str, timeout: float = 10.0, regex: bool = True) -> Match:
    """Block until terminal output matches pattern (regex by default) or timeout."""
    res = _post(
        "/expect",
        {"pattern": pattern, "regex": regex, "timeout_ms": int(timeout * 1000)},
        timeout=max(timeout + 5.0, 10.0),
    )
    global _last_line
    _last_line = res.get("line", "")
    return Match(res.get("matched", ""), res.get("line", ""), res.get("groups"))


def tail(lines: int = 50) -> list:
    """Return the last N ANSI-stripped lines from the bound terminal session."""
    res = _get(f"/tail?lines={int(lines)}")
    return res.get("lines", [])


def notify(message: str) -> None:
    """Show a toast notification in Ternterm."""
    _post("/notify", {"message": str(message)})


def highlight(color: str = "#f0b429", line: str = "") -> None:
    """Highlight a line in the bound terminal tab.

    By default this is the line last returned by lines(), events() or
    expect(); pass line to mark another one.
    """
    _post("/highlight", {"color": color, "line": line or _last_line})


def log(message: str) -> None:
    """Write a message to the Ternterm script run log."""
    sys.stderr.write(str(message) + "\n")
    sys.stderr.flush()


def wait_disconnect(timeout: float = 15.0) -> dict:
    """Wait for the bound terminal session to disconnect."""
    return _post("/wait_disconnect", {"timeout_ms": int(timeout * 1000)}, timeout=max(timeout + 5.0, 10.0))


def wait_reconnect(timeout: float = 60.0) -> dict:
    """Wait for the same machine to reconnect; subsequent RPC calls auto-rebind."""
    return _post("/wait_reconnect", {"timeout_ms": int(timeout * 1000)}, timeout=max(timeout + 5.0, 10.0))


def events():
    """Yield NDJSON events (line, data, disconnected, reconnected, stopping)."""
    req = urllib.request.Request(_api_base() + "/stream", headers=_headers(), method="GET")
    with urllib.request.urlopen(req, timeout=None) as resp:
        for raw in resp:
            line = raw.decode("utf-8", errors="replace").strip()
            if not line:
                continue
            ev = json.loads(line)
            if ev.get("type") == "line":
                global _last_line
                _last_line = ev.get("text", "")
            yield ev
            if ev.get("type") == "stopping":
                return


def lines():
    """Yield ANSI-stripped terminal output lines until the script is stopped."""
    for ev in events():
        if ev.get("type") == "line":
            yield ev.get("text", "")
`

const samplePythonScript = `import ternterm as tt

# Example: send a command, wait for output, and notify.
tt.log("Script started on session " + (tt.os.environ.get("TERNTERM_SESSION") or ""))
tt.send("echo hello-from-ternterm\r")
m = tt.expect(r"hello-from-ternterm", timeout=5)
tt.highlight("#3fb950")
tt.notify("Matched: " + m.line)
`
