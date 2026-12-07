"""Bridge Hermes's scoped model and tool callbacks to this container's adapter."""

import hashlib
import hmac
import json
import os
import urllib.error
import urllib.request
from contextvars import ContextVar
from functools import partial
from http.server import BaseHTTPRequestHandler, HTTPServer
from threading import Thread

from hermes_scope import current_scope
from toolsets import create_custom_toolset

call_key = ContextVar("hhub_call_key", default="")


def admission_headers():
    scope = current_scope()
    turn = getattr(scope, "turn", "")
    if not turn:
        raise RuntimeError("No active Hermes admission")
    proof = hmac.new(os.environ["API_SERVER_KEY"].encode(), turn.encode(), hashlib.sha256)
    return {"X-HHub-Admission": turn, "X-HHub-Proof": proof.hexdigest()}


def model_request(catalog, request, **_):
    headers = admission_headers()
    query = urllib.request.Request("http://127.0.0.1:8643/tools", headers=headers)
    with urllib.request.urlopen(query, timeout=5) as response:
        allowed = json.load(response)
    body = {**request, "extra_headers": headers}
    if "tools" in body:
        body["tools"] = [tool for tool in body["tools"] if tool["function"]["name"] in allowed
                         or (tool["function"]["name"] not in catalog
                             and not tool["function"]["name"].startswith("conn_"))]
        if not body["tools"]:
            body.pop("tools")
            body.pop("tool_choice", None)
    return {"request": body}


def tool_call_identity(tool_name, next_call, tool_call_id="", **_):
    token = call_key.set(tool_call_id)
    try:
        return next_call()
    finally:
        call_key.reset(token)


def invoke(name, args, **_):
    request = urllib.request.Request(
        "http://127.0.0.1:8643/tool",
        data=json.dumps({"name": name, "arguments": args, "key": call_key.get()}).encode(),
        headers={**admission_headers(), "Content-Type": "application/json"},
    )
    try:
        response = urllib.request.urlopen(request, timeout=300)
    except urllib.error.HTTPError as refusal:
        with refusal:
            if refusal.headers.get_content_type() == "application/json":
                return refusal.read().decode()
        raise
    with response:
        return response.read().decode()


def tool_registration(ctx, tool):
    name = tool["name"]
    schema = {key: tool[key] for key in ("name", "description", "parameters")}
    handle = ctx.register_tool(name, "hhub", schema, partial(invoke, name))
    if handle is None:
        raise RuntimeError(f"Hermes refused to register projected tool {name}")
    return handle


def update_connectors(ctx, registered, tools):
    desired = {tool["name"]: tool for tool in tools or []}
    if any(not name.startswith("conn_") for name in desired):
        raise ValueError("Expected connector tools")
    for name, (tool, lease) in list(registered.items()):
        if desired.get(name) != tool:
            lease.dispose()
            del registered[name]
    for name, tool in desired.items():
        if name not in registered:
            registered[name] = (tool, tool_registration(ctx, tool))


def serve_catalog(ctx, registered):
    token = f"Bearer {os.environ['API_SERVER_KEY']}"

    class CatalogHandler(BaseHTTPRequestHandler):
        def do_POST(self):
            if self.path != "/catalog" or not hmac.compare_digest(
                self.headers.get("Authorization", "").encode(), token.encode()
            ):
                self.send_error(403)
                return
            try:
                self.connection.settimeout(5)
                size = int(self.headers.get("Content-Length", "0"))
                if not 0 < size <= 4 * 1024 * 1024:
                    raise ValueError("Invalid catalog size")
                update_connectors(ctx, registered, json.loads(self.rfile.read(size)))
            except (KeyError, TypeError, ValueError, RuntimeError, OSError):
                self.send_error(503)
                return
            self.send_response(204)
            self.end_headers()

        def log_message(self, *_):
            pass

    server = HTTPServer(("127.0.0.1", 8644), CatalogHandler)
    Thread(target=server.serve_forever, daemon=True).start()


def register(ctx):
    with open("/var/tmp/tools.json", encoding="utf-8") as source:
        projection = json.load(source)
    tools = projection.get("catalog") or []
    native = projection.get("native") or []
    create_custom_toolset("hhub_native", "Passport native tools", tools=native)
    create_custom_toolset("hhub_disabled", "Disabled native tools", tools=projection["denied_native"])
    managed = set(native).union(tool["name"] for tool in tools)
    ctx.register_middleware("llm_request", partial(model_request, managed))
    ctx.register_middleware("tool_execution", tool_call_identity)
    connectors = {}
    for tool in tools:
        name = tool["name"]
        handle = tool_registration(ctx, tool)
        if name.startswith("conn_"):
            connectors[name] = (tool, handle)
    serve_catalog(ctx, connectors)
