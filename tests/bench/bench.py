"""Serve one warm ListFunctions round over a single TLS connection."""
from http.server import BaseHTTPRequestHandler, HTTPServer
from pathlib import Path
import ssl
import subprocess
import sys
import tempfile

from loopback import signature

TARGET = "/2015-03-31/functions?MaxItems=1"
BODY = b'{"Functions":[],"NextMarker":"next"}'
RESPONSE = b"HTTP/1.1 200 OK\r\nContent-Length: %d\r\n\r\n" % len(BODY) + BODY


class Peer(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    disable_nagle_algorithm = True
    timeout = 10

    def log_message(self, *_):
        pass

    def do_GET(self):
        assert self.path == TARGET, self.path
        assert self.headers["Host"] == f"127.0.0.1:{self.server.server_port}"
        assert int(self.headers.get("Content-Length", 0)) == 0
        self.server.requests.append(self.headers)
        self.wfile.write(RESPONSE)


def serve(expected):
    with tempfile.TemporaryDirectory() as directory:
        key = Path(directory) / "key.pem"
        ca = Path(directory) / "ca.pem"
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
                        "-keyout", key, "-out", ca, "-days", "1", "-subj", "/CN=127.0.0.1",
                        "-addext", "subjectAltName=IP:127.0.0.1"],
                       stderr=subprocess.PIPE, check=True)
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(ca, key)
        with HTTPServer(("127.0.0.1", 0), Peer) as server:
            server.socket = tls.wrap_socket(server.socket, server_side=True)
            server.timeout = 10
            server.requests = []
            print(server.server_port, ca, flush=True)
            # One accept. The handler reads HTTP/1.1 requests until the pool closes.
            server.handle_request()
            assert len(server.requests) == expected, (len(server.requests), expected)
            # Keep the peer's HMAC computations outside the client's timed loop.
            for headers in server.requests:
                signature("GET", TARGET, headers, b"",
                          "lambda", "us-east-1", "TESTONLY", "test-secret", "test-token")


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("benchmark assertions must be enabled")
    serve(int(sys.argv[1]))
