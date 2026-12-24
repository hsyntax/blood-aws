"""Verify both compiled transports against one HTTP/1.1 peer, using synthetic credentials."""
import argparse
import hashlib
import hmac
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import statistics
import subprocess
import threading
from urllib.parse import quote

ROOT = Path(__file__).resolve().parents[1]
ALGORITHM = "AWS4-HMAC-SHA256"


def digest(data):
    return hashlib.sha256(data).hexdigest()


def verify(request, body, service):
    headers = request.headers
    assert headers["x-amz-security-token"] == "test-token"
    stamp = headers["x-amz-date"]
    scope = f"{stamp[:8]}/us-east-1/{service}/aws4_request"
    auth = headers["authorization"]
    assert auth.startswith(f"{ALGORITHM} Credential=TESTONLY/{scope}, "), auth
    names, signature = auth.split("SignedHeaders=")[1].split(", Signature=")
    fields = names.split(";")
    assert fields == sorted(fields) and "host" in fields
    canonical = "".join(f"{name}:{' '.join(headers[name].split())}\n" for name in fields)
    path, _, query = request.path.partition("?")
    if service != "s3":
        path = quote(path, safe="/")
    payload = headers.get("x-amz-content-sha256", digest(body))
    assert payload == digest(body), (payload, digest(body))
    message = "\n".join([request.command, path, query, canonical, names, payload])
    to_sign = "\n".join([ALGORITHM, stamp, scope, digest(message.encode())])
    key = b"AWS4test-secret"
    for part in scope.split("/"):
        key = hmac.digest(key, part.encode(), "sha256")
    expected = hmac.digest(key, to_sign.encode(), "sha256").hex()
    assert hmac.compare_digest(expected, signature), (request.path, message, auth)


# The first read must be retried. Invoke must reach the server only once.
LIST = ("GET", "/2015-03-31/functions/?MaxItems=1", "lambda")
CASES = [
    ("POST", "/", "dynamodb", 503, b"{}", {}),
    ("POST", "/", "dynamodb", 200, b"{}", {}),
    ("POST", "/", "dynamodb", 200, b'{"Responses":{"items":[{"id":{"S":"sample"}}]}}', {}),
    ("POST", "/", "sts", 200, b"<GetCallerIdentityResponse><GetCallerIdentityResult><Arn>arn:aws:iam::123456789012:user/test</Arn><Account>123456789012</Account><UserId>test</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>", {}),
    ("HEAD", "/bucket/a?versionId=a%2Bb", "s3", 200, b"hello", {"ETag": "v1"}),
    ("GET", "/bucket/a//../a%20%2B%25/b", "s3", 200, b"hello", {}),
    ("PUT", "/bucket/a", "s3", 200, b"", {"ETag": "test"}),
    ("POST", "/", "ec2", 200, b"<DescribeInstancesResponse/>", {}),
    (*LIST, 200, b'{"Functions":[],"NextMarker":"x/y+z"}', {}),
    ("GET", "/2015-03-31/functions/?Marker=x%2Fy%2Bz&MaxItems=1", "lambda", 200, b'{"Functions":[]}', {}),
    ("POST", "/2015-03-31/functions/handler/invocations", "lambda",
     503, b'{"__type":"ServiceException"}', {}),
    ("GET", "/redirect", "s3", 307, b"", {"Location": "/must-not-follow"}),
    ("GET", "/limit", "s3", 200, b"abc", {}),
]


class Peer(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"
    disable_nagle_algorithm = True

    def log_message(self, *args):
        pass

    def do_GET(self):
        state = self.server
        try:
            body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
            state.ports.add(self.client_address[1])
            if state.benchmark:
                method, target, service = LIST
                status, reply, headers = 200, b'{"Functions":[]}', {}
            else:
                method, target, service, status, reply, headers = CASES[state.calls]
                verify(self, body, service)
                if service == "dynamodb":
                    key = {"id": {"S": "sample"}}
                    if state.calls == 2:
                        assert self.headers["x-amz-target"] == "DynamoDB_20120810.BatchGetItem"
                        assert json.loads(body) == {"RequestItems": {"items": {"Keys": [key]}}}
                    else:
                        assert self.headers["x-amz-target"] == "DynamoDB_20120810.GetItem"
                        assert json.loads(body)["Key"] == key
                if service == "sts":
                    assert body == b"Action=GetCallerIdentity&Version=2011-06-15"
                if service == "ec2":
                    assert body == b"Action=DescribeInstances&Version=2016-11-15&MaxResults=5"
                if method == "PUT":
                    assert body == bytes([0, 255, 1])
            assert (self.command, self.path) == (method, target), (self.command, self.path, target)
            state.calls += 1
            self.send_response(status)
            self.send_header("Content-Length", str(len(reply)))
            for name, value in headers.items():
                self.send_header(name, value)
            self.end_headers()
            if method != "HEAD":
                self.wfile.write(reply)
        except Exception as error:
            state.errors.append(error)
            self.close_connection = True

    do_HEAD = do_POST = do_PUT = do_GET


def run(backend, iterations):
    with ThreadingHTTPServer(("127.0.0.1", 0), Peer) as server:
        server.calls, server.ports, server.errors = 0, set(), []
        server.benchmark = bool(iterations)
        thread = threading.Thread(target=server.serve_forever, args=(0.02,), daemon=True)
        thread.start()
        env = {"SDK_TEST_PORT": str(server.server_port)}
        if "LD_LIBRARY_PATH" in os.environ:
            env["LD_LIBRARY_PATH"] = os.environ["LD_LIBRARY_PATH"]
        if iterations:
            env["SDK_BENCH_CALLS"] = str(iterations)
        try:
            result = subprocess.run([ROOT / "target" / backend], env=env, capture_output=True,
                                    text=True, timeout=120)
        finally:
            server.shutdown()
            thread.join()
        if server.errors:
            raise server.errors[0]
        assert result.returncode == 0, result.stderr
        assert server.calls == (iterations + 10 if iterations else len(CASES)), server.calls
        assert len(server.ports) == 1, f"expected connection reuse, got {len(server.ports)} sockets"
        if iterations:
            return int(re.search(r"elapsed_ns=(\d+)", result.stderr)[1]) / (iterations * 1000)
        print(f"{backend} passed all {server.calls} signed exchanges on one connection")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bench", type=int, default=0, help="calls per round after 10 warmups")
    parser.add_argument("--rounds", type=int, default=5)
    args = parser.parse_args()
    if args.bench < 0 or args.rounds < 1:
        parser.error("expected nonnegative call count and positive rounds")
    samples = {"curl": [], "native": []}
    for backend in samples:
        run(backend, 0)
    if args.bench:
        for i in range(args.rounds):
            for backend in list(samples)[::1 if i % 2 == 0 else -1]:
                samples[backend].append(run(backend, args.bench))
        for backend, times in samples.items():
            print(f"{backend} median {statistics.median(times):.1f} us/call, rounds {times}")


if __name__ == "__main__":
    main()
