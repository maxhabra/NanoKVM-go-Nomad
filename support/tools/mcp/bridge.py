#!/usr/bin/env python3
"""Stdio adapter for a pinned NanoKVM Streamable HTTP endpoint."""
from collections import deque
from concurrent.futures import ThreadPoolExecutor
import copy
import http.client
import json
import os
import pathlib
import select
import ssl
import sys
import threading
import urllib.parse


SOCKET_TIMEOUT = 90
MAX_PENDING = 32

# Do not use remote annotations to decide whether to repeat a request.
READS = frozenset({
    "screenshot", "input_status", "preflight_text", "type_text_status", "media_session_help", "media_session_status",
    "list_memories", "read_memory", "search", "recent_activity",
    "read_recent_capture", "search_captures", "current_context", "get_schema",
})


class SessionExpired(Exception):
    pass


class BridgeError(Exception):
    """Messages are safe to return to the client."""


def safe_read(message, expired):
    method = message.get("method")
    if method in ("ping", "tools/list"):
        return True
    if method != "tools/call":
        return False
    name = message["params"]["name"]
    # HTTP 404 means the session rejected the call. After an ambiguous
    # disconnect a restarted wait could lose its original baseline.
    return name in READS or (expired and name == "wait_for_screen")


def tool_name(message):
    if message.get("method") == "tools/call":
        return message["params"]["name"]


def response_timeout(message):
    # Allow for eight Microsoft Pinyin strokes (down + up) per code point,
    # plus one 10 ms Go+ timer tick per report and the normal I/O budget.
    if tool_name(message) != "type_text":
        return SOCKET_TIMEOUT
    args = message["params"].get("arguments") or {}
    text = args.get("text", "")
    delay = args.get("delayMs", 30)
    if not isinstance(text, str) or not isinstance(delay, int):
        return SOCKET_TIMEOUT
    delay = min(delay, 1000) if delay > 0 else 30
    return SOCKET_TIMEOUT + min(len(text), 1024) * 16 * (delay + 10) / 1000


class Client:
    """One pinned connection and MCP session."""

    def __init__(self, endpoint, directory):
        self.url = urllib.parse.urlsplit(endpoint)
        if (self.url.scheme != "https" or not self.url.hostname or
                self.url.username is not None or self.url.fragment):
            raise BridgeError("Expected an HTTPS MCP endpoint")
        self.path = self.url.path or "/"
        if self.url.query:
            self.path += "?" + self.url.query
        root = pathlib.Path(directory)
        self.key = (root / "mcp-token").read_text().strip()
        self.cert = ssl.PEM_cert_to_DER_cert((root / "device.pem").read_text())
        self.context = ssl.create_default_context(cafile=str(root / "local-ca" / "ca.pem"))
        self.conn = None
        self.session = None
        self.protocol = None
        self.initialization = None
        self.tools = None

    def disconnect(self):
        if self.conn:
            self.conn.close()
            self.conn = None

    def connection(self):
        if self.conn:
            sock = self.conn.sock
            # No outstanding responses. A peer may have closed an idle socket.
            if sock is None or select.select([sock], [], [], 0)[0]:
                self.disconnect()
        if self.conn is None:
            conn = http.client.HTTPSConnection(self.url.hostname, self.url.port or 443,
                                               context=self.context, timeout=SOCKET_TIMEOUT)
            conn.auto_open = False  # No implicit reconnect bypassing the pin.
            try:
                conn.connect()
                if conn.sock.getpeercert(binary_form=True) != self.cert:
                    raise BridgeError("NanoKVM certificate changed. Connection refused.")
            except Exception:
                conn.close()
                raise
            self.conn = conn
        return self.conn

    def headers(self):
        headers = {"Content-Type": "application/json",
                   "Accept": "application/json, text/event-stream",
                   "Authorization": "Bearer " + self.key}
        if self.session:
            headers["Mcp-Session-Id"] = self.session
        if self.protocol:
            headers["MCP-Protocol-Version"] = self.protocol
        return headers

    @staticmethod
    def response(data, mime, message):
        if "id" not in message:
            return None
        if "text/event-stream" in mime:
            # Split only on actual SSE newlines. Unicode separators can be
            # legitimate characters in JSON strings.
            lines = data.decode("utf-8").replace("\r\n", "\n").split("\n")
            event = []
            for line in lines + [""]:
                if line.startswith("data:"):
                    event.append(line[5:].lstrip())
                elif not line and event:
                    item = json.loads("\n".join(event))
                    if item.get("id") == message["id"]:
                        return item
                    event.clear()
        elif data:
            item = json.loads(data)
            if item.get("id") == message["id"]:
                return item
        raise BridgeError("Missing MCP response. Check state before repeating input.")

    def exchange(self, message):
        try:
            timeout = response_timeout(message)
            conn = self.connection()
            conn.request("POST", self.path, json.dumps(message), self.headers())
            conn.sock.settimeout(timeout)
            res = conn.getresponse()
            # NanoKVM ends the POST stream with the matching result. Drain
            # the entire body, including the terminating chunk, before reuse.
            data = res.read()
            if conn.sock:
                conn.sock.settimeout(SOCKET_TIMEOUT)
            if res.status == 404 and self.session:
                raise SessionExpired()
            if res.status not in (200, 202, 204):
                raise BridgeError("NanoKVM returned HTTP %d" % res.status)
            item = self.response(data, res.getheader("Content-Type", ""), message)
            if message.get("method") == "initialize" and item and "result" in item:
                self.session = res.getheader("Mcp-Session-Id")
                self.protocol = item["result"]["protocolVersion"]
                self.initialization = message
            return item
        except Exception:
            self.disconnect()
            raise

    def recover(self, *, discover=True):
        # Use the original client's protocol and capabilities. Never cache
        # tool arguments or past action responses.
        self.session = self.tools = None
        old_protocol, self.protocol = self.protocol, None
        try:
            init = self.exchange(self.initialization)
            if "result" not in init or not self.session or self.protocol != old_protocol:
                raise BridgeError("MCP negotiation changed. Reconnect the client.")
            self.exchange({"jsonrpc": "2.0", "method": "notifications/initialized"})
            if not discover:
                return
            listed = self.exchange({"jsonrpc": "2.0", "id": "bridge-discovery",
                                    "method": "tools/list", "params": {}})
            self.tools = {tool["name"] for tool in listed["result"]["tools"]}
        except Exception:
            self.disconnect()
            self.session = self.protocol = self.initialization = None
            raise BridgeError("MCP session recovery failed. Reconnect and inspect before retrying input.") from None

    def _exchange_with_reconnect(self, message):
        try:
            return self.exchange(message)
        except ssl.SSLError:
            raise
        except (ConnectionError, http.client.IncompleteRead):
            if not safe_read(message, expired=False):
                raise BridgeError("MCP reply lost. Request not replayed. Check typing status or screenshot first.")
        return self.exchange(message)

    def send(self, message):
        if message.get("method") == "initialize":
            self.close()
            return self.exchange(message)
        if not self.initialization:
            raise BridgeError("Initialize this MCP client first.")
        try:
            # A reconnect may be the first time we learn the session expired.
            return self._exchange_with_reconnect(message)
        except SessionExpired:
            self.recover()
            if not safe_read(message, expired=True):
                raise BridgeError("MCP session refreshed. Request not replayed. Check typing status or screenshot first.")
            if message["method"] == "tools/call" and message["params"]["name"] not in self.tools:
                raise BridgeError("Tool unavailable after refresh. Call tools/list.")
        # The 404 rejected the call before dispatch. Only one refresh, even
        # if the new session expires or disconnects immediately.
        try:
            return self.exchange(message)
        except SessionExpired:
            raise BridgeError("Refreshed MCP session expired. Reconnect the client.") from None

    def close(self):
        try:
            if self.session and self.conn and self.conn.sock:
                self.conn.sock.settimeout(3)
                self.conn.request("DELETE", self.path, headers=self.headers())
                self.conn.getresponse().read()
        except (OSError, http.client.HTTPException):
            pass
        finally:
            self.disconnect()
            self.session = self.protocol = self.initialization = self.tools = None


def main(client=None):
    if client is None:
        client = Client(os.environ["NANOKVM_MCP_URL"], os.environ["NANOKVM_MCP_DIR"])
    output = threading.Lock()

    def respond(target, message):
        try:
            reply = target.send(message)
        except Exception as exc:
            failure(message, exc)
            return
        if reply is not None:
            with output:
                print(json.dumps(reply), flush=True)

    def failure(message, exc):
        print("NanoKVM adapter error: " + type(exc).__name__, file=sys.stderr, flush=True)
        if isinstance(message, dict) and "id" in message:
            reason = str(exc) if isinstance(exc, BridgeError) else (
                "MCP transport failed. Check status or screenshot before retrying input.")
            with output:
                print(json.dumps({"jsonrpc": "2.0", "id": message["id"],
                                  "error": {"code": -32603, "message": reason}}), flush=True)

    # Only typing controls can overtake a tracked paste. Keep all ordinary
    # calls in order on the original connection, including any queued input.
    pending = deque()
    profile = control = None
    try:
        with ThreadPoolExecutor(max_workers=1) as worker:
            for line in sys.stdin:
                message = None
                try:
                    message = json.loads(line)
                    name = tool_name(message)
                    while pending and (pending[0].done() or message.get("method") == "initialize"):
                        pending.popleft().result()
                    if not pending and control:
                        control.close()
                        control = None

                    if pending and name in ("type_text_status", "cancel_type_text"):
                        if not control:
                            # Negotiate lazily from the original client capabilities.
                            peer = copy.copy(profile)
                            # Fresh paste controls are permanent. Listing tools here
                            # would wait for Memory Fabric before the first stop.
                            peer.recover(discover=False)
                            control = peer
                        respond(control, message)
                    elif pending or (name == "type_text" and
                                     (message["params"].get("arguments") or {}).get("operationId")):
                        if not pending:
                            # Snapshot before the worker can refresh the session.
                            profile = copy.copy(client)
                            profile.conn = profile.session = None
                        if len(pending) >= MAX_PENDING:
                            raise BridgeError("Paste queue full. Request not sent.")
                        pending.append(worker.submit(respond, client, message))
                    else:
                        respond(client, message)
                except Exception as exc:
                    failure(message, exc)
    finally:
        if control:
            control.close()
        client.close()


if __name__ == "__main__":
    main()
