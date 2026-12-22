#!/usr/bin/env python3
"""The --ui-server of the fake Copilot under FAKE_UI_SERVER=protocol: argv is the port, the recording directory and the shell's pid."""
import json, os, signal, socket, sys, threading, time

port, d, parent = int(sys.argv[1]), sys.argv[2], int(sys.argv[3])
log = threading.Lock()
resumed = {}  # connection -> (its write lock, its session id), for the connections that did session.resume
pending = {}  # requestId -> the elicitation.requested or permission.requested event still unanswered
settled = set()  # permission requestIds already answered
holding = threading.Lock()  # an answer checks and takes a pending request in one step


def read_frame(f):
    n = None
    while True:
        line = f.readline()
        if not line:
            raise EOFError
        if line == b"\r\n":
            break
        name, _, value = line.partition(b":")
        if name.lower() == b"content-length":
            n = int(value)
    data = f.read(n)
    if len(data) < n:
        raise EOFError
    return json.loads(data)


def send(conn, lock, msg):
    body = json.dumps({"jsonrpc": "2.0", **msg}).encode()
    with lock:
        conn.sendall(b"Content-Length: %d\r\n\r\n%s" % (len(body), body))


def session_event(sid, event):
    return {"method": "session.event", "params": {"sessionId": sid, "event": event}}


def push(event):
    for conn, (lock, sid) in list(resumed.items()):
        try:
            send(conn, lock, session_event(sid, event))
        except OSError:
            pass


def event(kind, data):
    return {"type": kind, "data": data, "ephemeral": True, "id": "fake-ui-" + kind + "-" + data["requestId"],
            "timestamp": time.strftime("%Y-%m-%dT%H:%M:%S.000Z", time.gmtime()), "parentId": None}


def held(kind):
    return [e for e in list(pending.values()) if e["type"] == kind]


def take(kind, request):
    """Removes and returns the pending request only if it is of this kind; call with holding."""
    if request in pending and pending[request]["type"] == kind:
        return pending.pop(request)
    return None


def record(name, line):
    with log, open(os.path.join(d, name), "a") as out:
        out.write(line + "\n")


def complete(sid, asked, answer):
    data = {"requestId": asked["data"]["requestId"], "toolCallId": asked["data"]["permissionRequest"]["toolCallId"]}
    if answer["kind"] == "reject":
        data["result"] = {**answer, "kind": "denied-interactively-by-user"}
    else:
        data["result"] = {"kind": "approved"}
    done = {"type": "permission.completed", "id": "fake-perm-permission.completed", "parentId": asked["id"],
            "timestamp": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()), "data": data}
    with open(os.path.join(os.environ["COPILOT_HOME"], "session-state", sid, "events.jsonl"), "a") as out:
        out.write(json.dumps(done) + "\n")
    push(done)


def answer_permission(conn, params):
    """The reply to a permission answer, and the prompt it settled, if any."""
    request, kind = params["requestId"], params["result"].get("kind")
    if conn not in resumed or resumed[conn][1] != params["sessionId"]:
        return {"error": {"code": -32602, "message": "Session not resumed"}}, None
    if kind not in ("approve-once", "reject"):
        return {"error": {"code": -32602, "message": "Unsupported result kind"}}, None
    with holding:
        if request in settled:
            return {"result": {"success": False}}, None
        asked = take("permission.requested", request)
        if not asked:
            return {"error": {"code": -32603, "message": "Request not found"}}, None
        settled.add(request)
    return {"result": {"success": True}}, asked


def serve(conn):
    lock = threading.Lock()
    attached = False  # outlives session.detach, so the close is still recorded
    try:
        f = conn.makefile("rb")
        while True:
            msg = read_frame(f)
            if "id" not in msg or "method" not in msg:
                continue
            method, params, line = msg["method"], msg.get("params", {}), msg["method"]
            reply, asked, form = {"result": {}}, None, None
            if method == "connect":
                reply["result"] = {"ok": True, "protocolVersion": 3, "version": "1.0.109", "taskKinds": ["agent", "shell"]}
            elif method == "session.resume":
                reply["result"] = {"sessionId": params["sessionId"]}
                line += " " + params["sessionId"]
            elif method == "session.ui.snapshot":
                reply["result"] = {"pendingElicitationRequests": [
                    {"requestId": e["data"]["requestId"], "request": {k: v for k, v in e["data"].items() if k != "requestId"}}
                    for e in held("elicitation.requested")], "pendingUserInputRequests": []}
            elif method == "session.ui.handlePendingElicitation":
                record("ui-server-answers.jsonl", json.dumps({"requestId": params["requestId"], "result": params["result"]}))
                # Only a pending id is answered, and the check and the removal are one step: the real server answers a lost race with success false.
                with holding:
                    form = take("elicitation.requested", params["requestId"])
                reply["result"] = {"success": form is not None}
            elif method == "session.permissions.pendingRequests":
                reply["result"] = {"items": [{"requestId": e["data"]["requestId"], "request": e["data"]["promptRequest"]}
                                             for e in held("permission.requested")]}
            elif method == "session.permissions.handlePendingPermissionRequest":
                # Logged whatever the reply, so a test sees a second or a refused answer.
                line = json.dumps({"method": method, "requestId": params["requestId"], "result": params["result"]})
                reply, asked = answer_permission(conn, params)
            record("ui-server-calls", line)
            send(conn, lock, {"id": msg["id"], **reply})
            if method == "session.resume":
                resumed[conn] = (lock, params["sessionId"])
                attached = True
            elif method == "session.detach":
                resumed.pop(conn, None)
            if form:
                push(event("elicitation.completed", {"requestId": params["requestId"], "action": params["result"]["action"],
                                                     "content": params["result"].get("content")}))
            if asked:
                complete(params["sessionId"], asked, params["result"])
    except (EOFError, OSError):
        pass
    finally:
        resumed.pop(conn, None)
        if attached:
            record("ui-server-calls", "disconnect")
        conn.close()


def load(name):
    """A cue's request file, consumed; None until the cue renames it into place."""
    path = os.path.join(d, name)
    try:
        with open(path) as f:
            request = json.load(f)
    except FileNotFoundError:
        return None
    os.remove(path)
    return request


def hold(event):
    # Held before it is pushed, so a client attaching in between finds it in the pending lists.
    with holding:
        pending[event["data"]["requestId"]] = event


def raise_form():
    form = load("form.json")
    if form:
        asked = event("elicitation.requested", {"requestId": "fake-form-req", "toolCallId": form["toolCallId"],
                                                "message": form["message"], "requestedSchema": form["requestedSchema"]})
        hold(asked)
        open(os.path.join(d, "form-pending"), "w").close()
        push(asked)


def raise_prompt():
    asked = load("permission.json")
    if asked:
        hold(asked)
        push(asked)


def accept_all(server):
    while True:
        threading.Thread(target=serve, args=(server.accept()[0],), daemon=True).start()


signal.signal(signal.SIGHUP, lambda *_: sys.exit(0))
server = socket.create_server(("127.0.0.1", port))
threading.Thread(target=accept_all, args=(server,), daemon=True).start()
open(os.path.join(d, "ui-server-listening"), "w").close()
# The pid is passed in: a shell killed during startup has already reparented this process.
while os.getppid() == parent:
    raise_form()
    raise_prompt()
    time.sleep(0.05)
