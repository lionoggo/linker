"""A stand-in for an OpenAI-compatible model service, for the AI assistant
checks: no internet, no key. The first answer reads (explain_route), the
second proposes a rule (add_rule), the third says what the card does: the
same script as ui-smoke's fakeModel (scripts/ui-smoke/smoke.cjs).

    python3 fakemodel.py PORT
"""
import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

HOST = "assist-e2e.example"


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.0"

    def do_POST(self):
        n = int(self.headers.get("Content-Length") or 0)
        try:
            msgs = json.loads(self.rfile.read(n) or b"{}").get("messages") or []
        except ValueError:
            msgs = []
        last = msgs[-1] if msgs else {}
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()

        def send(v):
            self.wfile.write(b"data: " + json.dumps(v).encode() + b"\n\n")

        def call(name, args):
            send({"choices": [{"index": 0, "delta": {"tool_calls": [{"index": 0, "id": "call_%d" % time.time_ns(), "type": "function",
                                                                     "function": {"name": name, "arguments": json.dumps(args)}}]}}]})

        content = str(last.get("content", ""))
        if last.get("role") == "user":
            send({"choices": [{"index": 0, "delta": {"content": "Let me check where it goes."}}]})
            call("explain_route", {"host": HOST})
        elif last.get("role") == "tool" and '"proposal"' in content:
            send({"choices": [{"index": 0, "delta": {"content": "**Checked.** Apply the card to send `%s` direct:\n\n- it adds one rule\n- Undo puts it back" % HOST}}]})
        else:
            call("add_rule", {"rule": "DOMAIN-SUFFIX,%s,DIRECT" % HOST})
        send({"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}]})
        send({"choices": [], "usage": {"prompt_tokens": 1200, "completion_tokens": 40}})
        self.wfile.write(b"data: [DONE]\n\n")

    def log_message(self, fmt, *args):
        sys.stderr.write("fakemodel: " + fmt % args + "\n")


if __name__ == "__main__":
    ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
