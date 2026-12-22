#!/usr/bin/env python3
"""The --ui-server of the fake Copilot under FAKE_UI_SERVER=protocol: argv is the port, the recording directory and the shell's pid."""
import json, os, signal, socket, sys, threading, time

port, d, parent = int(sys.argv[1]), sys.argv[2], int(sys.argv[3])
log = threading.Lock()
resumed = {}  # connection -> (its write lock, its session id), for the connections that did session.resume
pending = []  # forms the pane has raised and nobody has answered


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
    body = json.dumps(msg).encode()
    with lock:
        conn.sendall(b"Content-Length: %d\r\n\r\n%s" % (len(body), body))


def push(event):
    for conn, (lock, sid) in list(resumed.items()):
        try:
            send(conn, lock, {"jsonrpc": "2.0", "method": "session.event", "params": {"sessionId": sid, "event": event}})
        except OSError:
            pass


def event(kind, data):
    return {"type": kind, "data": data, "ephemeral": True, "id": "fake-ui-" + kind + "-" + data["requestId"],
            "timestamp": time.strftime("%Y-%m-%dT%H:%M:%S.000Z", time.gmtime()), "parentId": None}


def serve(conn):
    lock = threading.Lock()
    try:
        f = conn.makefile("rb")
        while True:
            msg = read_frame(f)
            if "id" not in msg or "method" not in msg:
                continue
            method, result, line = msg["method"], {}, msg["method"]
            if method == "connect":
                result = {"ok": True, "protocolVersion": 3, "version": "1.0.109", "taskKinds": ["agent", "shell"]}
            elif method == "session.resume":
                result = {"sessionId": msg["params"]["sessionId"]}
                line += " " + result["sessionId"]
                resumed[conn] = (lock, result["sessionId"])
            elif method == "session.ui.snapshot":
                result = {"pendingElicitationRequests": [{"requestId": p["requestId"], "request": p["request"]} for p in pending],
                          "pendingUserInputRequests": []}
            elif method == "session.ui.handlePendingElicitation":
                params = msg["params"]
                with log:
                    with open(os.path.join(d, "ui-server-answers.jsonl"), "a") as out:
                        out.write(json.dumps({"requestId": params["requestId"], "result": params["result"]}) + "\n")
                    # Only a pending id is answered, and the check and the removal are one step: the real server answers a lost race with success false.
                    known = any(p["requestId"] == params["requestId"] for p in pending)
                    pending[:] = [p for p in pending if p["requestId"] != params["requestId"]]
                result = {"success": known}
            with log, open(os.path.join(d, "ui-server-calls"), "a") as out:
                out.write(line + "\n")
            send(conn, lock, {"jsonrpc": "2.0", "id": msg["id"], "result": result})
            if method == "session.ui.handlePendingElicitation" and known:
                push(event("elicitation.completed", {"requestId": params["requestId"], "action": params["result"]["action"],
                                                     "content": params["result"].get("content")}))
    except (EOFError, OSError):
        pass
    finally:
        if resumed.pop(conn, None):
            with log, open(os.path.join(d, "ui-server-calls"), "a") as out:
                out.write("disconnect\n")
        conn.close()


def watch_form():
    """The form cue renames form.json into the recording directory; the fake then holds it until answered."""
    path = os.path.join(d, "form.json")
    while not os.path.exists(path):
        time.sleep(0.05)
    with open(path) as f:
        form = json.load(f)
    req = {"requestId": "fake-form-req", "request": {"toolCallId": form["toolCallId"], "message": form["message"],
                                                      "requestedSchema": form["requestedSchema"]}}
    pending.append(req)
    open(os.path.join(d, "form-pending"), "w").close()
    push(event("elicitation.requested", dict(req["request"], requestId=req["requestId"])))


def accept_all(server):
    while True:
        threading.Thread(target=serve, args=(server.accept()[0],), daemon=True).start()


signal.signal(signal.SIGHUP, lambda *_: sys.exit(0))
server = socket.create_server(("127.0.0.1", port))
threading.Thread(target=accept_all, args=(server,), daemon=True).start()
threading.Thread(target=watch_form, daemon=True).start()
open(os.path.join(d, "ui-server-listening"), "w").close()
# The pid is passed in: a shell killed during startup has already reparented this process.
while os.getppid() == parent:
    time.sleep(0.05)
