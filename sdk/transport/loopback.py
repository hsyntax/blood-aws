"""Independent HTTPS peer for the generated clients with synthetic credentials."""
import hashlib
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
import ssl
import subprocess
import sys
import tempfile
import threading
from urllib.parse import quote

ALGORITHM = "AWS4-HMAC-SHA256"


def digest(data):
    return hashlib.sha256(data).hexdigest()


def verify(request, body, service, access="TESTONLY", secret="test-secret", token="test-token"):
    headers = request.headers
    assert headers["x-amz-security-token"] == token
    stamp = headers["x-amz-date"]
    scope = f"{stamp[:8]}/us-east-1/{service}/aws4_request"
    auth = headers["authorization"]
    assert auth.startswith(f"{ALGORITHM} Credential={access}/{scope}, "), auth
    names, signature = auth.split("SignedHeaders=")[1].split(", Signature=")
    fields = names.split(";")
    assert fields == sorted(fields) and "host" in fields, f"Invalid SigV4 header order: {names}"
    canonical = "".join(f"{name}:{' '.join(headers[name].split())}\n" for name in fields)
    path, _, query = request.path.partition("?")
    if service != "s3":
        path = quote(path, safe="/")
    payload = headers.get("x-amz-content-sha256", digest(body))
    assert payload == digest(body), (payload, digest(body))
    message = "\n".join([request.command, path, query, canonical, names, payload])
    to_sign = "\n".join([ALGORITHM, stamp, scope, digest(message.encode())])
    key = ("AWS4" + secret).encode()
    for part in scope.split("/"):
        key = hmac.digest(key, part.encode(), "sha256")
    expected = hmac.digest(key, to_sign.encode(), "sha256").hex()
    assert hmac.compare_digest(expected, signature), (request.path, message, auth)
    return fields


class Peer(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, *_):
        pass

    def exchange(self):
        state = self.server
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        assert self.headers["Host"] == f"127.0.0.1:{state.server_port}"
        status = 200
        if state.calls == 0:
            assert (self.command, self.path) == ("POST", "/")
            verify(self, body, "sts")
            assert body == b"Action=GetCallerIdentity&Version=2011-06-15"
            reply = (b"<GetCallerIdentityResponse><GetCallerIdentityResult>"
                     b"<Account>123456789012</Account>"
                     b"</GetCallerIdentityResult></GetCallerIdentityResponse>")
        elif state.calls == 1:
            assert self.path == "/2015-03-31/functions?Marker=a%2Fb%2Bc&MaxItems=1", self.path
            assert self.command == "GET" and not body
            verify(self, body, "lambda")
            reply = b'{"Functions":[],"NextMarker":"next"}'
        elif state.calls == 2:
            assert self.command == "PUT" and self.path == "/bucket/copy?x-id=CopyObject", self.path
            fields = verify(self, body, "s3")
            assert not body
            assert self.headers["If-None-Match"] == "*"
            assert self.headers["x-amz-copy-source"] == "/bucket/a"
            assert self.headers["x-amz-copy-source-if-match"] == '"v1"'
            assert {"x-amz-copy-source", "x-amz-copy-source-if-match"} <= set(fields)
            reply = b'<CopyObjectResult><ETag>"v2"</ETag></CopyObjectResult>'
        elif state.calls == 3:
            assert self.command == "PUT" and self.path == "/bucket/a/../b%20c", self.path
            verify(self, body, "s3")
            assert body == bytes([0, 1, 127, 255]) and "Content-Type" not in self.headers
            status, reply = 307, b""
        elif state.calls == 4:
            assert self.path == "/limit"
            assert not self.headers.get("Authorization")
            reply = b"1234"
        else:
            assert state.calls == 5 and self.path == "/timeout"
            state.calls += 1
            # Wait for the request deadline without scheduling a timer of our own.
            self.connection.settimeout(5)
            self.rfile.read(1)
            self.close_connection = True
            return
        if state.calls < 4:
            state.peers.add(self.client_address)
        state.calls += 1
        self.send_response(status)
        if status == 307:
            self.send_header("Location", "/must-not-follow")
        self.send_header("Content-Length", str(len(reply)))
        self.end_headers()
        self.wfile.write(reply)

    do_POST = do_GET = do_PUT = exchange


with tempfile.TemporaryDirectory() as directory:
    key = Path(directory) / "key.pem"
    ca = Path(directory) / "ca.pem"
    subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
                    "-keyout", key, "-out", ca, "-days", "1", "-subj", "/CN=127.0.0.1",
                    "-addext", "subjectAltName=IP:127.0.0.1"],
                   stderr=subprocess.PIPE, check=True)
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    tls.load_cert_chain(ca, key)
    with ThreadingHTTPServer(("127.0.0.1", 0), Peer) as server:
        server.socket = tls.wrap_socket(server.socket, server_side=True)
        server.calls = 0
        server.peers = set()
        threading.Thread(target=server.serve_forever, args=(0.05,), daemon=True).start()
        print(server.server_port, ca, flush=True)
        sys.stdin.buffer.read()
        server.shutdown()
        assert server.calls == 6, server.calls
        assert len(server.peers) == 1, server.peers
