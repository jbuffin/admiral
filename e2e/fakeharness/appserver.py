#!/usr/bin/env python3
"""The app-server of the fake Codex under FAKE_APP_SERVER=protocol: argv[1] is the --listen path."""
import base64, hashlib, json, os, signal, socket, stat, struct, subprocess, sys, threading, time

THREAD = "0199c0de-0000-7000-8000-000000000001"
listen = sys.argv[1]
if not listen:
    sys.exit("appserver.py: no --listen path")
# Admiral dials only a socket directly in the daemon directory of Codex, which a real Codex may share.
daemon = "/tmp/codex-daemon-%d" % os.getuid()
target = "%s/admiral-fake-%s" % (daemon, hashlib.sha256(listen.encode()).hexdigest()[:16])
resumed = {}  # connection -> its write lock
boat = []


def cleanup():
    for p in (listen, target):
        try:
            os.unlink(p)
        except OSError:
            pass


def boat_dir():
    if not boat:
        pane, sock = os.environ["ADMIRAL_PANE"], os.environ["ADMIRAL_TMUX_SOCKET"]

        def tm(*args):
            return subprocess.check_output(("tmux", "-S", sock) + args, text=True).strip()

        d = os.path.join(os.environ["FAKE_RECORD_DIR"], tm("display-message", "-p", "-t", pane, "#{session_name}"))
        crew = tm("show-options", "-wqv", "-t", pane, "@admiral-crew-name")
        if crew:
            d = os.path.join(d, "crew", crew)
        os.makedirs(d, exist_ok=True)
        boat.append(d)
    return boat[0]


def frame(conn, opcode, data):
    n = len(data)
    head = bytes([0x80 | opcode])
    if n < 126:
        head += bytes([n])
    elif n < 65536:
        head += bytes([126]) + struct.pack(">H", n)
    else:
        head += bytes([127]) + struct.pack(">Q", n)
    conn.sendall(head + data)


def send(conn, lock, msg):
    with lock:
        frame(conn, 1, json.dumps(msg).encode())


def read(f, n):
    data = f.read(n)
    if len(data) < n:
        raise EOFError
    return data


def read_frame(f):
    a, b = read(f, 2)
    n = b & 0x7F
    if n == 126:
        n = struct.unpack(">H", read(f, 2))[0]
    elif n == 127:
        n = struct.unpack(">Q", read(f, 8))[0]
    mask = read(f, 4) if b & 0x80 else bytes(4)
    return a & 0x80, a & 0x0F, bytes(c ^ mask[i % 4] for i, c in enumerate(read(f, n)))


def serve(conn):
    lock = threading.Lock()
    try:
        f = conn.makefile("rb")
        key = None
        while True:
            line = f.readline()
            if not line:
                return  # the wrapper only checks that the socket accepts
            if line == b"\r\n":
                break
            name, _, value = line.partition(b":")
            if name.lower() == b"sec-websocket-key":
                key = value.strip()
        accept = base64.b64encode(hashlib.sha1(key + b"258EAFA5-E914-47DA-95CA-C5AB0DC85B11").digest())
        conn.sendall(b"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n"
                     b"Sec-WebSocket-Accept: " + accept + b"\r\n\r\n")
        data = b""
        while True:
            fin, opcode, payload = read_frame(f)
            if opcode == 8:
                with lock:
                    frame(conn, 8, payload)
                return
            if opcode == 9:
                with lock:
                    frame(conn, 10, payload)
            if opcode >= 8:
                continue
            data += payload
            if not fin:
                continue
            msg, data = json.loads(data), b""
            if "id" not in msg or "method" not in msg:
                continue
            method = msg["method"]
            result = {}
            if method == "thread/loaded/list":
                result = {"data": [THREAD], "nextCursor": None}
            elif method == "thread/resume":
                result = {"thread": {"id": THREAD, "turns": []}}
            send(conn, lock, {"id": msg["id"], "result": result})
            if method == "thread/resume":
                resumed[conn] = lock
                with open(os.path.join(boat_dir(), "app-server-resumed"), "a") as out:
                    out.write("resumed\n")
    except (EOFError, OSError):
        pass
    finally:
        resumed.pop(conn, None)
        conn.close()


def push(msg):
    sent = False
    for conn, lock in list(resumed.items()):
        try:
            send(conn, lock, msg)
            sent = True
        except OSError:
            pass
    return sent


def accept_all(server):
    while True:
        threading.Thread(target=serve, args=(server.accept()[0],), daemon=True).start()


def main():
    os.makedirs(daemon, 0o700, exist_ok=True)
    st = os.lstat(daemon)
    if not stat.S_ISDIR(st.st_mode) or st.st_uid != os.getuid() or stat.S_IMODE(st.st_mode) != 0o700:
        sys.exit("appserver.py: %s is not a private directory of this user" % daemon)
    try:
        os.unlink(target)
    except OSError:
        pass
    server = socket.socket(socket.AF_UNIX)
    server.bind(target)
    server.listen(8)
    os.symlink(target, listen)
    threading.Thread(target=accept_all, args=(server,), daemon=True).start()

    parent = os.getppid()
    asked = settled = False
    while os.getppid() == parent:  # a killed wrapper must not leave a socket behind
        time.sleep(0.05)
        if not boat or settled:
            continue
        d = boat[0]
        if not asked:
            try:
                with open(os.path.join(d, "ask.json")) as f:
                    questions = json.load(f)
            except OSError:
                continue
            asked = push({"method": "item/tool/requestUserInput", "id": 0,
                          "params": {"threadId": THREAD, "turnId": "t1", "itemId": "call_q1", "questions": questions}})
        else:
            stdin = os.path.join(d, "stdin")
            if os.path.exists(stdin) and os.path.getsize(stdin):
                settled = push({"method": "serverRequest/resolved", "params": {"threadId": THREAD, "requestId": 0}})
                if settled:
                    open(os.path.join(d, "app-server-resolved"), "w").close()


for s in (signal.SIGTERM, signal.SIGHUP, signal.SIGINT):
    signal.signal(s, lambda *_: sys.exit(0))
try:
    main()
finally:
    cleanup()
