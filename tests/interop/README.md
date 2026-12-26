# AWS SDK for Go v2 reference checks

The [Go module](go.mod) pins the reference clients independently of Blood.
The offline generator supplies synthetic credentials and uses an in-memory
HTTP client. It records signed requests and service responses without
making AWS calls. Go may download missing dependencies during the build.

## Recordings

The [fixtures](fixtures/) cover SigV4, S3, DynamoDB, EC2, Lambda, STS,
Secrets Manager, SSM, KMS and SES. They include successes and service
errors, paginated responses, conditional requests, binary content,
timestamps and escaped paths. The [protocol report](../../docs/verification/interop.md)
lists comparisons executed against the generated Blood clients.
An operation appearing in a recording does not establish live coverage.

The [S3 header cases](s3_headers.go) use a fixed clock, a synthetic session
token and a versioned object. They capture the Go SDK's signed PutObject,
HeadObject, GetObject and DeleteObject requests at the HTTP client boundary.
Host is recorded separately. Content length comes from the HTTP request
when Go manages the field, and the platform-specific User-Agent is omitted.
Each scripted response includes the headers consumed by Go. The fixture
also records Go's decoded metadata, encryption and checksum fields. Reading
the entire GetObject body exercises Go's checksum validation.

From the repository root, check the committed files byte for byte.

```sh
python3 tests/interop/regen.py --check
```

Run the same command without `--check` to replace the recordings. Review
fixture diffs whenever updating the pinned Go SDK.

## Live reference client

The [live oracle](cmd/live/) compares selected inventory, storage and
control-plane results. Build it with the generated Blood probe using
`make conformance-build`. The [launcher](../conformance/conformance.py)
verifies both binaries before resolving credentials. See the
[scenario guide](../../docs/conformance.md) for permissions and cleanup.

Run the Go client tests without AWS access from this directory.

```sh
go test -mod=readonly ./cmd/live
```
