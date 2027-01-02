"""Independent HTTPS peer for the generated clients with synthetic credentials."""
import hashlib
import hmac
import json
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


def verify(request, body, service):
    return signature(request.command, request.path, request.headers, body, service,
                     "us-east-1", "TESTONLY", "test-secret", "test-token")


def signature(method, target, headers, body, service, region, access, secret, token):
    assert headers["x-amz-security-token"] == token
    stamp = headers["x-amz-date"]
    scope = f"{stamp[:8]}/{region}/{service}/aws4_request"
    auth = headers["authorization"]
    prefix = f"{ALGORITHM} Credential={access}/{scope}, SignedHeaders="
    assert auth.startswith(prefix), (method, target, scope)
    names, supplied = auth[len(prefix):].split(", Signature=")
    fields = names.split(";")
    assert fields == sorted(set(fields)) and "host" in fields, f"Invalid SigV4 header order: {names}"
    canonical = "".join(f"{name}:{' '.join(headers[name].split())}\n" for name in fields)
    path, _, query = target.partition("?")
    if service != "s3":
        path = quote(path, safe="/")
    payload = headers.get("x-amz-content-sha256", digest(body))
    assert payload == digest(body), (payload, digest(body))
    pairs = query.split("&") if query else []
    canonical_query = "&".join(sorted(key if "=" in key else key + "=" for key in pairs))
    message = "\n".join([method, path, canonical_query, canonical, names, payload])
    to_sign = "\n".join([ALGORITHM, stamp, scope, digest(message.encode())])
    key = ("AWS4" + secret).encode()
    for part in scope.split("/"):
        key = hmac.digest(key, part.encode(), "sha256")
    expected = hmac.digest(key, to_sign.encode(), "sha256").hex()
    assert hmac.compare_digest(expected, supplied), (method, target, fields)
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
            expected = "/2019-09-30/functions/arn%3Aaws%3Alambda%3Aus-east-1%3A123456789012%3Afunction%3Ahandler/concurrency"
            assert self.command == "GET" and self.path == expected, self.path
            verify(self, body, "lambda")
            reply = b'{"ReservedConcurrentExecutions":4}'
        elif state.calls == 3:
            assert self.command == "PUT" and self.path == "/bucket/copy?x-id=CopyObject", self.path
            fields = verify(self, body, "s3")
            assert not body
            assert self.headers["If-None-Match"] == "*"
            assert self.headers["x-amz-copy-source"] == "/bucket/a"
            assert "x-amz-copy-source" in fields
            assert self.headers["x-amz-copy-source-if-match"] == '"v1"'
            assert self.headers["x-amz-server-side-encryption"] == "aws:kms"
            assert self.headers["x-amz-server-side-encryption-aws-kms-key-id"] == "alias/demo"
            assert {"x-amz-copy-source-if-match", "x-amz-server-side-encryption",
                    "x-amz-server-side-encryption-aws-kms-key-id"} <= set(fields)
            reply = b'<CopyObjectResult><ETag>"v2"</ETag></CopyObjectResult>'
        elif state.calls == 4:
            assert self.command == "PUT" and self.path == "/bucket/a/../b%20c", self.path
            verify(self, body, "s3")
            assert body == bytes([0, 1, 127, 255]) and "Content-Type" not in self.headers
            status, reply = 307, b""
        elif state.calls == 5:
            assert self.command == "GET" and self.path == "/bucket?location", self.path
            verify(self, body, "s3")
            reply = b"<LocationConstraint>eu-west-1</LocationConstraint>"
        elif state.calls == 6:
            assert self.path == "/limit"
            assert not self.headers.get("Authorization")
            reply = b"1234"
        else:
            assert state.calls == 7 and self.path == "/timeout"
            state.calls += 1
            # Wait for the request deadline without scheduling a timer of our own.
            self.connection.settimeout(5)
            self.rfile.read(1)
            self.close_connection = True
            return
        if state.calls < 6:
            state.peers.add(self.client_address)
        state.calls += 1
        self.send_response(status)
        if status == 307:
            self.send_header("Location", "/must-not-follow")
        self.send_header("Content-Length", str(len(reply)))
        self.end_headers()
        self.wfile.write(reply)

    do_POST = do_GET = do_PUT = exchange


def singletons(pairs):
    # All four signed requests have only single-valued headers. Never
    # collapse duplicate fields into a dictionary before checking this.
    headers = {}
    for name, value in pairs:
        key = name.lower()
        assert key not in headers, f"duplicate {key}"
        headers[key] = value
    return headers


def compare_s3(request, body, case):
    recorded = case["request"]
    assert request.command == recorded["method"]
    path, _, query = request.path.partition("?")
    assert path == recorded["escaped_path"]
    assert sorted(query.split("&")) == sorted(recorded["raw_query"].split("&"))
    assert body.hex() == recorded["body_hex"]

    go = singletons((h["name"], h["value"]) for h in recorded["headers"])
    actual = singletons(request.headers.raw_items())
    assert "host" not in go
    go["host"] = recorded["host"]
    assert go["host"] == "127.0.0.1:9000"
    assert actual["host"] == f"127.0.0.1:{request.server.server_port}"
    # The TLS peer has a random port. Verify each signature against its
    # own authority and its own signed field set before comparing values.
    for headers, target in ((go, recorded["target"]), (actual, request.path)):
        signed = signature(request.command, target, headers, body, "s3", case["region"],
                           case["access_key"], case["secret_key"], case["session_token"])
        unsigned = {"authorization"} if headers is go else {
            "authorization", "user-agent", "accept", "content-length",
        }
        assert set(signed) == headers.keys() - unsigned, (signed, headers.keys())
        del headers["authorization"], headers["host"]

    # Go signs SDK telemetry and Accept-Encoding. Curl adds
    # Accept and frames the payload after the Blood signer runs.
    assert go.pop("amz-sdk-invocation-id") == "00000000-0000-4000-8000-000000000001"
    assert go.pop("amz-sdk-request") == "attempt=1; max=1"
    assert go.pop("accept-encoding") == "identity"
    assert actual.pop("accept") == "*/*"
    assert actual.pop("user-agent") == "blood-aws/" + request.server.version
    assert actual == go, (actual.keys() ^ go.keys(),
                          [k for k in actual.keys() & go.keys() if actual[k] != go[k]])


class HeaderPeer(Peer):
    def replay(self):
        state = self.server
        case = state.cases[state.calls]
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        compare_s3(self, body, case)
        response = case["response"]
        if self.command == "GET":
            probes = [h["value"] for h in response["headers"] if h["name"].lower() == "x-probe"]
            assert probes == ["first", "second"], "the duplicate header probe is missing"
        self.send_response_only(response["status"])
        for pair in response["headers"]:
            self.send_header(pair["name"], pair["value"])
        self.end_headers()
        self.wfile.write(bytes.fromhex(response["body_hex"]))
        state.peers.add(self.client_address)
        state.calls += 1

    do_GET = do_HEAD = do_PUT = do_DELETE = replay


def serve(handler, version):
    with tempfile.TemporaryDirectory() as directory:
        key = Path(directory) / "key.pem"
        ca = Path(directory) / "ca.pem"
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes",
                        "-keyout", key, "-out", ca, "-days", "1", "-subj", "/CN=127.0.0.1",
                        "-addext", "subjectAltName=IP:127.0.0.1"],
                       stderr=subprocess.PIPE, check=True)
        tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        tls.load_cert_chain(ca, key)
        with ThreadingHTTPServer(("127.0.0.1", 0), handler) as server:
            server.socket = tls.wrap_socket(server.socket, server_side=True)
            if handler is HeaderPeer:
                fixtures = Path("tests/interop/fixtures/s3_protocol_vectors.json")
                cases = json.loads(fixtures.read_text())["cases"]
                server.cases = [c for c in cases if c["name"].startswith("s3_headers_")]
                assert [c["operation"] for c in server.cases] == [
                    "PutObject", "HeadObject", "GetObject", "DeleteObject",
                ]
            server.version = version
            server.calls = 0
            server.peers = set()
            threading.Thread(target=server.serve_forever, args=(0.05,), daemon=True).start()
            print(server.server_port, ca, flush=True)
            sys.stdin.buffer.read()
            server.shutdown()
            assert server.calls == (4 if handler is HeaderPeer else 8), server.calls
            assert len(server.peers) == 1, server.peers


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("loopback assertions must be enabled")
    if len(sys.argv) == 1:
        serve(Peer, "")
    else:
        serve(HeaderPeer, sys.argv[1])
