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
import tempfile
import threading
from urllib.parse import parse_qs, quote

ROOT = Path(__file__).resolve().parents[1]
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


# The first read must be retried. Invoke must reach the server only once.
IDENTITY = b"<GetCallerIdentityResponse><GetCallerIdentityResult><Arn>arn:aws:iam::123456789012:user/test</Arn><Account>123456789012</Account><UserId>test</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>"
LIST = ("GET", "/2015-03-31/functions/?MaxItems=1", "lambda")
SECRET = {"ARN": "arn:aws:secretsmanager:us-east-1:123456789012:secret:boiler-abcdef",
          "VersionId": "12345678-1234-4321-8321-123456789012"}
INGRESS = ["AuthorizeSecurityGroupIngress", "UpdateSecurityGroupRuleDescriptionsIngress", "RevokeSecurityGroupIngress"]
CASES = [
    ("POST", "/", "dynamodb", 503, b"{}", {}),
    ("POST", "/", "dynamodb", 200, b"{}", {}),
    ("POST", "/", "dynamodb", 200, b'{"Responses":{"items":[{"id":{"S":"sample"}}]}}', {}),
    ("POST", "/", "sts", 200, IDENTITY, {}),
    ("HEAD", "/bucket/a?versionId=a%2Bb", "s3", 200, b"hello", {"ETag": "v1"}),
    ("GET", "/bucket/a//../a%20%2B%25/b", "s3", 200, b"hello", {}),
    ("PUT", "/bucket/a", "s3", 200, b"", {"ETag": "test"}),
    ("POST", "/", "ec2", 200, b"<DescribeInstancesResponse/>", {}),
    ("POST", "/", "ec2", 200, b"<DescribeSecurityGroupsResponse><securityGroupInfo><item><groupId>sg-123</groupId>"
     b"<ipPermissions/></item></securityGroupInfo></DescribeSecurityGroupsResponse>", {}),
    *(("POST", "/", "ec2", 200, f"<{op}Response><return>true</return></{op}Response>".encode(), {}) for op in INGRESS),
    ("POST", "/", "secretsmanager", 200, json.dumps({**SECRET, "Name": "boiler"}).encode(), {}),
    ("POST", "/", "secretsmanager", 200, json.dumps({**SECRET, "SecretString": "fake"}).encode(), {}),
    ("POST", "/", "secretsmanager", 200, b'{}', {}),
    ("POST", "/", "kms", 200, b'{"KeyId":"key","MacAlgorithm":"HMAC_SHA_256","Mac":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}', {}),
    ("POST", "/", "ses", 503, b"", {}),
    (*LIST, 200, b'{"Functions":[],"NextMarker":"x/y+z"}', {}),
    ("GET", "/2015-03-31/functions/?Marker=x%2Fy%2Bz&MaxItems=1", "lambda", 200, b'{"Functions":[]}', {}),
    ("GET", "/2026-07-09/resource-policy/arn%3Aaws%3Alambda%3Aus-east-1%3A123456789012%3Aruntime%2Fpython%2F3.12",
     "lambda", 200, b'{"Policy":"{}"}', {}),
    ("GET", "/2015-03-31/functions/arn%3Aaws%3Alambda%3Aus-east-1%3A123456789012%3Afunction%3Ahandler/policy?Qualifier=%24LATEST",
     "lambda", 200, b'{"RevisionId":"rev"}', {}),
    ("GET", "/2025-12-01/durable-executions/arn%3Aaws%3Alambda%3Aus-east-1%3A123456789012%3Afunction%3Ahandler%3A7"
     "%2Fdurable-execution%2Fcheckout%2Frun-42/state?CheckpointToken=a%2B%2F%3D&Marker=more%2B%2F%3D&MaxItems=5",
     "lambda", 200, b'{"Operations":[],"NextMarker":"next"}', {}),
    ("POST", "/2015-03-31/functions/handler/invocations", "lambda",
     503, b'{"__type":"ServiceException"}', {}),
    ("GET", "/redirect", "s3", 307, b"", {"Location": "/must-not-follow"}),
    ("GET", "/limit", "s3", 200, b"abc", {}),
]


def role_reply(request, body, call):
    # Each session must be exchanged just once, then used for two signed calls.
    index, step = divmod(call, 3)
    action = ("AssumeRole", "AssumeRoleWithWebIdentity")[index]
    access, secret, token = f"ASIA000000000000000{index}", f"secret-{index}", f"token-{index}"
    if step:
        assert body == b"Action=GetCallerIdentity&Version=2011-06-15"
        verify(request, body, "sts", access, secret, token)
        return IDENTITY
    expected = {"Action": [action], "Version": ["2011-06-15"],
                "RoleArn": ["arn:aws:iam::123456789012:role/demo"], "RoleSessionName": ["example"]}
    if index == 0:
        verify(request, body, "sts")
        expected["ExternalId"] = ["client+id"]
    else:
        for name in ("authorization", "x-amz-security-token", "x-amz-date"):
            assert name not in request.headers, name
        expected["WebIdentityToken"] = ["synthetic+/=token"]
    assert request.headers.get_content_type() == "application/x-www-form-urlencoded"
    assert parse_qs(body.decode(), keep_blank_values=True, strict_parsing=True) == expected
    return (f"<{action}Response><{action}Result><Credentials><AccessKeyId>{access}</AccessKeyId>"
            f"<SecretAccessKey>{secret}</SecretAccessKey><SessionToken>{token}</SessionToken>"
            f"<Expiration>2099-01-01T00:00:00Z</Expiration></Credentials>"
            f"</{action}Result></{action}Response>").encode()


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
            if state.roles:
                method, target = "POST", "/"
                status, reply, headers = 200, role_reply(self, body, state.calls), {}
            elif state.conditional_copy:
                method, target = "PUT", "/bucket/copy?x-id=CopyObject"
                fields = verify(self, body, "s3")
                assert not body
                assert self.headers["If-None-Match"] == "*"
                assert self.headers["x-amz-copy-source"] == "/bucket/a"
                assert self.headers["x-amz-copy-source-if-match"] == '"v1"'
                assert {"x-amz-copy-source", "x-amz-copy-source-if-match"} <= set(fields)
                status, headers = 200, {}
                reply = (b'<CopyObjectResult><ETag>"v2"</ETag>'
                         b'<LastModified>2026-01-01T00:00:00Z</LastModified></CopyObjectResult>')
            elif state.benchmark:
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
                    fields = parse_qs(body.decode(), strict_parsing=True)
                    action = fields["Action"][0]
                    assert fields["Version"] == ["2016-11-15"]
                    if action == "DescribeInstances":
                        assert fields["MaxResults"] == ["5"]
                    elif action == "DescribeSecurityGroups":
                        assert fields["GroupId.1"] == ["sg-123"]
                    else:
                        assert action in INGRESS and fields["GroupId"] == ["sg-123"]
                        if action == "RevokeSecurityGroupIngress":
                            assert fields["CidrIp"] == ["192.0.2.1/32"]
                        else:
                            expiry = "boiler-123" if action == INGRESS[0] else "boiler-456"
                            assert fields["IpPermissions.1.IpRanges.1.Description"] == [expiry]
                if service in ("secretsmanager", "kms"):
                    assert self.headers["Content-Type"] == "application/x-amz-json-1.1"
                    expected = {
                        "secretsmanager.CreateSecret": {"Name": "boiler", "SecretString": "fake", "ClientRequestToken": SECRET["VersionId"]},
                        "secretsmanager.GetSecretValue": {"SecretId": SECRET["ARN"]},
                        "secretsmanager.DeleteSecret": {"SecretId": SECRET["ARN"], "ForceDeleteWithoutRecovery": True},
                        "TrentService.GenerateMac": {"KeyId": "alias/otp", "Message": "AP8B", "MacAlgorithm": "HMAC_SHA_256"},
                    }
                    assert json.loads(body) == expected[self.headers["X-Amz-Target"]]
                if service == "ses":
                    fields = parse_qs(body.decode(), strict_parsing=True)
                    assert fields["Action"] == ["SendEmail"] and fields["Version"] == ["2010-12-01"]
                    assert fields["Destination.ToAddresses.member.1"] == ["to+test@example.com"]
                    assert fields["Message.Body.Text.Data"] == ["Code: 123"]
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


def run(backend, iterations, roles=False, conditional_copy=False):
    with ThreadingHTTPServer(("127.0.0.1", 0), Peer) as server:
        server.calls, server.ports, server.errors = 0, set(), []
        server.benchmark = bool(iterations)
        server.roles = roles
        server.conditional_copy = conditional_copy
        thread = threading.Thread(target=server.serve_forever, args=(0.02,), daemon=True)
        thread.start()
        env = {"SDK_TEST_PORT": str(server.server_port)}
        if roles:
            env["SDK_TEST_ROLES"] = "1"
        if conditional_copy:
            env["SDK_TEST_COPY"] = "1"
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
        expected = iterations + 10 if iterations else len(CASES)
        if conditional_copy:
            expected = 1
        assert server.calls == (6 if roles else expected), server.calls
        assert len(server.ports) == 1, f"expected connection reuse, got {len(server.ports)} sockets"
        if iterations:
            return int(re.search(r"elapsed_ns=(\d+)", result.stderr)[1]) / (iterations * 1000)
        if conditional_copy:
            print(f"{backend} passed conditional S3 copy")
            return
        mode = "role" if roles else "signed"
        print(f"{backend} passed all {server.calls} {mode} exchanges on one connection")


def check_sso_login_errors(backend):
    # Exercise the ordinary backend bundle without access to the developer's
    # AWS files, environment credentials, CLI or instance metadata.
    with tempfile.TemporaryDirectory() as home:
        root = Path(home) / ".aws"
        cache = root / "sso" / "cache"
        cache.mkdir(parents=True)
        (root / "config").write_text(
            "[profile dev]\nsso_session = example\nsso_account_id = 123456789012\nsso_role_name = Developer\n"
            "[sso-session example]\nsso_region = us-east-1\nsso_start_url = https://example.awsapps.com/start\n"
        )
        env = dict(HOME=home, PATH=home, AWS_PROFILE="dev", AWS_REGION="us-west-2", AWS_EC2_METADATA_DISABLED="true")
        if "LD_LIBRARY_PATH" in os.environ:
            env["LD_LIBRARY_PATH"] = os.environ["LD_LIBRARY_PATH"]
        for expired in (False, True):
            if expired:
                key = hashlib.sha1(b"example", usedforsecurity=False).hexdigest()
                (cache / f"{key}.json").write_text(json.dumps(
                    dict(accessToken="synthetic-redact", expiresAt="2020-01-01T00:00:00Z")
                ))
            result = subprocess.run([ROOT / "target" / backend], env=env, capture_output=True, text=True, timeout=10)
            assert result.returncode != 0 and "aws sso login" in result.stderr
            assert "synthetic-redact" not in result.stdout + result.stderr
        print(f"{backend} rejected missing and expired SSO logins")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--conditional-copy", action="store_true",
                        help="also require correct signing of S3 copy source preconditions")
    parser.add_argument("--bench", type=int, default=0, help="calls per round after 10 warmups")
    parser.add_argument("--rounds", type=int, default=5)
    args = parser.parse_args()
    if args.bench < 0 or args.rounds < 1:
        parser.error("expected nonnegative call count and positive rounds")
    samples = {"curl": [], "native": []}
    for backend in samples:
        check_sso_login_errors(backend)
        run(backend, 0)
        run(backend, 0, roles=True)
        if args.conditional_copy:
            run(backend, 0, conditional_copy=True)
    if args.bench:
        for i in range(args.rounds):
            for backend in list(samples)[::1 if i % 2 == 0 else -1]:
                samples[backend].append(run(backend, args.bench))
        for backend, times in samples.items():
            print(f"{backend} median {statistics.median(times):.1f} us/call, rounds {times}")


if __name__ == "__main__":
    main()
