#!/usr/bin/env python3
"""The --ui-server of the fake Copilot under FAKE_UI_SERVER=protocol: argv is the port, the recording directory and the shell's pid."""
import json, os, signal, socket, sys, threading, time

port, d, parent = int(sys.argv[1]), sys.argv[2], int(sys.argv[3])
log = threading.Lock()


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


def serve(conn):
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
            with log, open(os.path.join(d, "ui-server-calls"), "a") as out:
                out.write(line + "\n")
            body = json.dumps({"jsonrpc": "2.0", "id": msg["id"], "result": result}).encode()
            conn.sendall(b"Content-Length: %d\r\n\r\n%s" % (len(body), body))
    except (EOFError, OSError):
        pass
    finally:
        conn.close()


def accept_all(server):
    while True:
        threading.Thread(target=serve, args=(server.accept()[0],), daemon=True).start()


signal.signal(signal.SIGHUP, lambda *_: sys.exit(0))
server = socket.create_server(("127.0.0.1", port))
threading.Thread(target=accept_all, args=(server,), daemon=True).start()
open(os.path.join(d, "ui-server-listening"), "w").close()
# The pid is passed in: a shell killed during startup has already reparented this process.
while os.getppid() == parent:
    time.sleep(0.05)
