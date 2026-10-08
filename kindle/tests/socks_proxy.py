#!/usr/bin/env python3
"""Minimal SOCKS5 relay for tests: no auth, CONNECT only. Logs one line per
connection ("CONNECT host:port") so a test can prove traffic used the proxy."""
import select
import socket
import socketserver
import sys
import threading


class Handler(socketserver.BaseRequestHandler):
    def handle(self):
        c = self.request
        c.recv(262)                      # greeting
        c.sendall(b"\x05\x00")           # no authentication
        head = c.recv(4)
        if len(head) < 4 or head[1] != 1:
            return
        if head[3] == 3:                 # domain name (socks5h)
            n = c.recv(1)[0]
            host = c.recv(n).decode()
        elif head[3] == 1:
            host = socket.inet_ntoa(c.recv(4))
        else:
            return
        port = int.from_bytes(c.recv(2), "big")
        with LOG_LOCK, open(LOG, "a") as f:
            f.write(f"CONNECT {host}:{port}\n")
        try:
            up = socket.create_connection((host, port), timeout=10)
        except OSError:
            c.sendall(b"\x05\x05\x00\x01\x00\x00\x00\x00\x00\x00")
            return
        c.sendall(b"\x05\x00\x00\x01\x00\x00\x00\x00\x00\x00")
        socks = [c, up]
        while True:
            r, _, _ = select.select(socks, [], [], 30)
            if not r:
                break
            for s in r:
                data = s.recv(65536)
                if not data:
                    return
                (up if s is c else c).sendall(data)


class Server(socketserver.ThreadingTCPServer):
    allow_reuse_address = True
    daemon_threads = True


LOG_LOCK = threading.Lock()
LOG = sys.argv[2]
Server(("127.0.0.1", int(sys.argv[1])), Handler).serve_forever()
