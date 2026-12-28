"""Loopback-only MCP tests with a disposable CA, leaf pin and stub device."""
import contextlib
import http.server
import io
import json
import os
import pathlib
import ssl
import statistics
import subprocess
import tempfile
import threading
import time
import unittest
from unittest import mock

import bridge


def request(name="screenshot", ident=2):
    args = {"text": "C’est déjà l’été… 🙂"} if name == "preflight_text" else {}
    return {"jsonrpc": "2.0", "id": ident, "method": "tools/call",
            "params": {"name": name, "arguments": args}}


INIT = {"jsonrpc": "2.0", "id": 1, "method": "initialize",
        "params": {"protocolVersion": "2025-06-18", "capabilities": {},
                   "clientInfo": {"name": "test", "version": "1"}}}
READY = {"jsonrpc": "2.0", "method": "notifications/initialized"}


class Endpoint(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *args):
        pass

    def setup(self):
        super().setup()
        self.server.connections += 1

    def reply(self, status, body=b"", mime="application/json", session=None):
        self.send_response(status)
        self.send_header("Content-Type", mime)
        self.send_header("Content-Length", str(len(body)))
        if session:
            self.send_header("Mcp-Session-Id", session)
        self.end_headers()
        self.wfile.write(body)

    def do_DELETE(self):
        self.server.deleted.append(self.headers["Mcp-Session-Id"])
        self.reply(204)

    def do_POST(self):
        s = self.server
        msg = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        method = msg["method"]
        name = msg.get("params", {}).get("name", method)
        s.calls.append(name)
        if self.headers.get("Authorization") != "Bearer local-test":
            return self.reply(401)
        session = None
        if method == "initialize":
            s.generation += 1
            session = str(s.generation)
            result = {"protocolVersion": s.protocol}
        elif self.headers.get("Mcp-Session-Id") != str(s.generation) and not (
                s.paste and self.headers.get("Mcp-Session-Id") == "1"):
            return self.reply(404)
        elif method == "notifications/initialized":
            return self.reply(202)
        elif method == "tools/list":
            result = {"tools": [{"name": n} for n in sorted(s.tools)]}
        else:
            # Only calls admitted by the session reach the simulated device.
            s.dispatched.append((name, msg["params"]["arguments"]))
            if s.paste:
                if name == "type_text":
                    s.started.set()
                    if not s.cancelled.wait(3):
                        return self.reply(408)
                elif name == "cancel_type_text":
                    s.cancelled.set()
            if s.failure:
                reason, s.failure = s.failure, None
                if reason in ("lost", "lost-expired"):
                    if reason == "lost-expired":
                        s.generation += 1
                    self.close_connection = True
                    return
                if reason == "wrong-id":
                    msg["id"] = "wrong"
                elif reason == "malformed":
                    return self.reply(200, b"private invalid payload")
                else:
                    return self.reply(reason)
            result = {"ok": True, "value": "a\u2028b"}
        body = json.dumps({"jsonrpc": "2.0", "id": msg["id"],
                           "result": result}, ensure_ascii=False).encode()
        if method == "tools/call":
            body = b': heartbeat\r\n\r\ndata: {"method":"progress"}\r\n\r\ndata: ' + body + b"\r\n\r\n"
            return self.reply(200, body, "text/event-stream")
        self.reply(200, body, session=session)


class BridgeTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(tmp.cleanup)
        root = cls.root = pathlib.Path(tmp.name)
        (root / "mcp-token").write_text("local-test")
        (root / "local-ca").mkdir()
        (root / "test.cnf").write_text(
            "[req]\ndistinguished_name=dn\nx509_extensions=ext\n[dn]\n[ext]\n"
            "subjectAltName=IP:127.0.0.1\nbasicConstraints=critical,CA:TRUE\n"
            "subjectKeyIdentifier=hash\nauthorityKeyIdentifier=keyid:always\n")
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048",
                        "-config", "test.cnf", "-nodes", "-days", "1",
                        "-subj", "/CN=localhost", "-keyout", "key.pem",
                        "-out", "device.pem"], cwd=root, check=True, capture_output=True)
        (root / "local-ca/ca.pem").write_bytes((root / "device.pem").read_bytes())
        server = cls.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Endpoint)
        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.load_cert_chain(str(root / "device.pem"), str(root / "key.pem"))
        server.socket = ctx.wrap_socket(server.socket, server_side=True)
        cls.addClassCleanup(server.server_close)
        threading.Thread(target=server.serve_forever, daemon=True).start()
        cls.addClassCleanup(server.shutdown)
        cls.url = "https://127.0.0.1:%s/api/mcp" % server.server_port

    def setUp(self):
        s = self.server
        s.calls, s.deleted, s.dispatched = [], [], []
        s.connections = s.generation = 0
        s.failure = s.paste = None
        s.protocol = "2025-06-18"
        s.tools = {"screenshot", "input_status", "preflight_text", "type_text_status", "wait_for_screen"}
        self.client = bridge.Client(self.url, self.root)
        self.addCleanup(self.client.close)
        self.client.send(INIT)
        self.client.send(READY)

    def test_reuse_sse_and_close(self):
        for i in range(6):
            result = self.client.send(request(ident=i))
            self.assertEqual((result["id"], result["result"]["value"]), (i, "a\u2028b"))
        self.assertEqual(self.server.connections, 1)
        self.client.close()
        self.assertEqual(self.server.deleted, ["1"])

    def test_pin_checked_again_before_sending(self):
        self.client.disconnect()
        self.client.cert = b"incorrect"
        with self.assertRaisesRegex(bridge.BridgeError, "certificate"):
            self.client.send(request("press_keys"))
        self.assertNotIn("press_keys", self.server.calls)

    def test_refuse_cleartext(self):
        with self.assertRaises(bridge.BridgeError):
            bridge.Client(self.url.replace("https", "http"), self.root)

    def test_404_recovers_and_lists(self):
        for name in ("screenshot", "wait_for_screen", "input_status", "preflight_text", "type_text_status"):
            self.server.generation += 1
            result = self.client.send(request(name))
            self.assertTrue(result["result"]["ok"])
            self.assertEqual(self.server.calls[-5:], [name, "initialize",
                             "notifications/initialized", "tools/list", name])

    def test_expired_action_never_repeated(self):
        for name in ("press_keys", "click_mouse", "move_mouse", "scroll_mouse",
                     "type_text", "cancel_type_text", "media_session_create", "unknown"):
            self.server.generation += 1
            with self.assertRaisesRegex(bridge.BridgeError, "not replayed"):
                self.client.send(request(name))
            self.assertEqual(self.server.calls.count(name), 1)
            self.assertTrue(self.client.send(request())["result"]["ok"])

    def test_lost_response(self):
        for name in ("press_keys", "type_text", "click_mouse", "wait_for_screen"):
            self.server.failure = "lost"
            with self.assertRaisesRegex(bridge.BridgeError, "not replayed"):
                self.client.send(request(name))
            self.assertEqual(self.server.calls.count(name), 1)
        self.server.failure = "lost"
        self.assertTrue(self.client.send(request())["result"]["ok"])
        self.assertEqual(self.server.calls.count("screenshot"), 2)

    def test_missing_tool_after_reconnect(self):
        self.server.tools.clear()
        self.server.generation += 1
        with self.assertRaisesRegex(bridge.BridgeError, "unavailable"):
            self.client.send(request())
        self.assertEqual(self.server.calls.count("screenshot"), 1)

    def test_lost_read_then_404(self):
        for name in ("screenshot", "input_status", "preflight_text", "type_text_status"):
            with self.subTest(name=name):
                self.server.failure = "lost-expired"
                result = self.client.send(request(name))
                self.assertTrue(result["result"]["ok"])
                self.assertEqual(self.server.dispatched[-2:],
                                 [(name, request(name)["params"]["arguments"])] * 2)
                self.assertEqual(self.server.calls[-6:], [name, name, "initialize",
                                 "notifications/initialized", "tools/list", name])
                self.assertEqual(self.client.session, str(self.server.generation))

    def test_lost_read_then_404_checks_refreshed_tools(self):
        self.server.tools.clear()
        self.server.failure = "lost-expired"
        with self.assertRaisesRegex(bridge.BridgeError, "unavailable"):
            self.client.send(request())
        self.assertEqual(self.server.calls[-1], "tools/list")
        self.assertEqual(self.server.dispatched, [("screenshot", {})])

    def test_second_expiry_stops_recovery(self):
        self.server.generation += 1
        self.server.failure = 404
        with self.assertRaisesRegex(bridge.BridgeError, "session expired"):
            self.client.send(request())
        self.assertEqual(self.server.calls[2:], ["screenshot", "initialize",
                         "notifications/initialized", "tools/list", "screenshot"])

    def test_lost_action_after_dispatch(self):
        for name, args, read, query in (
            ("click_mouse", {"button": "left"}, "screenshot", {}),
            ("press_keys", {"keys": ["ControlLeft", "KeyO"]}, "screenshot", {}),
            ("type_text", {"text": "test", "operationId": "op1"},
             "type_text_status", {"operationId": "op1"}),
        ):
            with self.subTest(name=name):
                action, inspect = request(name), request(read, 3)
                action["params"]["arguments"] = args
                inspect["params"]["arguments"] = query
                self.server.dispatched.clear()
                self.server.failure = "lost-expired"
                with self.assertRaisesRegex(bridge.BridgeError, "not replayed.*status.*screenshot"):
                    self.client.send(action)
                self.assertEqual(self.server.dispatched, [(name, args)])
                self.assertTrue(self.client.send(inspect)["result"]["ok"])
                self.assertEqual(self.server.dispatched, [(name, args), (read, query)])
                self.assertEqual(self.server.calls.count(name), 1)

    def test_negotiation_change_fails_closed(self):
        self.server.protocol = "different"
        self.server.generation += 1
        with self.assertRaisesRegex(bridge.BridgeError, "recovery failed"):
            self.client.send(request())
        with self.assertRaisesRegex(bridge.BridgeError, "Initialize"):
            self.client.send(request("press_keys"))
        self.assertNotIn("press_keys", self.server.calls)

    def test_auth_and_server_errors_are_not_retried(self):
        for code in (401, 403, 429, 500, "wrong-id"):
            self.server.failure = code
            with self.assertRaises(bridge.BridgeError):
                self.client.send(request())
        self.assertEqual(self.server.calls.count("screenshot"), 5)

    def test_stdio_interrupts_tracked_paste(self):
        s = self.server
        s.paste, s.started, s.cancelled = True, threading.Event(), threading.Event()
        paste = request("type_text", 10)
        paste["params"]["arguments"] = {"text": "test", "operationId": "op1"}
        status = request("type_text_status", 11)
        cancel = request("cancel_type_text", 12)
        for req in (status, cancel):
            req["params"]["arguments"] = {"operationId": "op1"}

        def lines():
            yield json.dumps(paste)
            self.assertTrue(s.started.wait(2))
            # An intervening ordinary call must stay behind the paste,
            # without preventing the following controls from reaching it.
            yield json.dumps(request("input_status", 13))
            yield json.dumps(status)
            yield json.dumps(cancel)

        stdout = io.StringIO()
        with mock.patch("sys.stdin", lines()), contextlib.redirect_stdout(stdout):
            bridge.main(self.client)
        replies = [json.loads(line) for line in stdout.getvalue().splitlines()]
        self.assertEqual(sorted(r["id"] for r in replies), [10, 11, 12, 13])
        self.assertTrue(all("result" in r for r in replies))
        self.assertEqual(replies[0]["id"], 11)
        self.assertEqual([name for name, _ in s.dispatched],
                         ["type_text", "type_text_status", "cancel_type_text", "input_status"])
        self.assertNotIn("tools/list", s.calls)
        self.assertEqual(s.connections, 2)
        self.assertCountEqual(s.deleted, ["1", "2"])

    def test_typing_timeout_is_per_response(self):
        paste = request("type_text")
        args = paste["params"]["arguments"] = {"text": "a" * 200}
        self.assertEqual(bridge.response_timeout(paste), 218)
        args["delayMs"] = 0
        self.assertEqual(bridge.response_timeout(paste), 218)
        args["delayMs"] = 2000
        self.assertEqual(bridge.response_timeout(paste), 3322)
        sock = self.client.conn.sock
        with mock.patch.object(sock, "settimeout", wraps=sock.settimeout) as timeout:
            self.client.send(paste)
            timeout.assert_any_call(3322)
        self.assertEqual(sock.gettimeout(), 90)
        self.assertEqual(bridge.response_timeout(request()), 90)

    def test_stdio_redacts_failures(self):
        self.server.failure = "malformed"
        bad = request("type_text")
        bad["params"]["arguments"]["text"] = "private text"
        stdout, stderr = io.StringIO(), io.StringIO()
        with mock.patch("sys.stdin", [json.dumps(bad)]), contextlib.redirect_stdout(stdout), \
                contextlib.redirect_stderr(stderr):
            bridge.main(self.client)
        self.assertIn("error", json.loads(stdout.getvalue()))
        self.assertNotIn("private", stdout.getvalue() + stderr.getvalue())
        self.assertEqual(self.server.calls.count("type_text"), 1)

    @unittest.skipUnless(os.getenv("MCP_BRIDGE_BENCH"), "opt-in timing")
    def test_loopback_benchmark(self):
        samples = {"fresh": [], "reuse": []}
        for i in range(30):
            for mode in (["fresh", "reuse"] if i % 2 else ["reuse", "fresh"]):
                if mode == "fresh":
                    self.client.disconnect()
                start = time.perf_counter()
                self.assertTrue(self.client.send(request())["result"]["ok"])
                samples[mode].append((time.perf_counter() - start)*1000)
        self.assertEqual(self.server.connections, 31)
        for mode, data in samples.items():
            print(mode, "median %.3f ms p95 %.3f ms" % (statistics.median(data), sorted(data)[28]))


if __name__ == "__main__":
    unittest.main()
