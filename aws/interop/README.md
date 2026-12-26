# AWS Go SDK v2 Offline Differential Interop Tests

This directory provides deterministic, offline differential tests comparing Blood's SigV4, S3, DynamoDB, EC2, Lambda, STS, Secrets Manager, SSM, KMS and SES implementations against the official AWS SDK for Go v2 pinned in `aws/interop/go.mod`.

- **No network I/O**: all signing and client protocol tests run fully offline using an in-memory mock HTTP client.
- **No real credentials**: uses synthetic non-AWS test keys (`TESTACCESSKEY0000001`).
- The generator uses its own Go module. It builds in a temporary directory.

## What is tested

1. **SigV4 differential signing (`fixtures/sigv4_vectors.json` -> `aws/core/go_interop_tests.blood`)**
   - 20 vectors signed directly by `github.com/aws/aws-sdk-go-v2/aws/signer/v4` (`DisableURIPathEscaping: true` for S3, `false` for non-S3) with `URL.Opaque` pre-escaping.
   - Covers S3 raw path preservation (`//`, `.`, `..`), special characters (` `, `+`, `%20`, `*`, `:`, `@`, `=`, `&`, `#`, `?`), RFC 3986 unreserved characters (`-._~`), UTF-8/emoji paths, unsorted and sort-after-encoding query parameters, duplicate query keys, empty query values, mixed-case/whitespace/duplicate header canonicalization, `Content-Length`, `X-Amz-Content-Sha256` (`UNSIGNED-PAYLOAD` and SHA-256), session tokens (`X-Amz-Security-Token`), loopback ports, epoch/leap-day/year-boundary UTC timestamps, DynamoDB `POST /`, and non-S3 (`sts`) double-escaped paths.
   - Also re-signs every captured wire request from real Go S3, DynamoDB, EC2, Lambda, Secrets Manager, SSM, KMS and SES client calls and asserts byte-for-byte `Authorization` parity.
2. **S3 protocol interop (`fixtures/s3_protocol_vectors.json` -> `aws/s3/go_interop_tests.blood`)**
   - Generated from real `service/s3.Client` (`UsePathStyle: true`) calls: `PutObject` (`If-None-Match: *`, binary body, `200`, `412 PreconditionFailed`), `GetObject` (special-char key `200`, ranged `206`, `404 NoSuchKey`, `416 InvalidRange`), `ListObjectsV2` (pagination, query encoding, XML entities, RFC 3339 timestamps), `HeadObject` (versioned metadata), `DeleteObject` (`204`), and `DeleteObjects` (batch XML request and partial per-key `<Error>` response).
3. **DynamoDB protocol interop (`fixtures/dynamodb_protocol_vectors.json` -> `aws/dynamodb/go_interop_tests.blood`)**
   - Generated from real `service/dynamodb.Client` calls: `GetItem` (all 10 `AttributeValue` wire types `S`/`N`/`B`/`BOOL`/`NULL`/`SS`/`NS`/`BS`/`L`/`M`, `ConsistentRead`, `ConsumedCapacity`, missing item), `PutItem` (conditional expressions, names/values), `UpdateItem`, `DeleteItem`, `Query`, `Scan` (filtered parallel page with a binary cursor), `BatchGetItem` (partial reads), `BatchWriteItem`, `TransactGetItems` (ordered misses and per-item projection), `TransactWriteItems`, and AWS JSON 1.0 error decoding (`ConditionalCheckFailedException`, `ResourceNotFoundException`, `TransactionCanceledException`).

4. **EC2 and Lambda protocol interop (`fixtures/ec2_protocol_vectors.json` and `fixtures/lambda_protocol_vectors.json` -> `aws/runtime/compute_go_interop_tests.blood`)**
   - The 54 compute cases in `compute.go`, `ec2_inventory.go`, `control_plane.go` and the `lambda_*.go` helpers record the HTTP exchange and selected values decoded by the Go clients. Blood replays each response through `aws.mock`, checks the request and decoded result against Go, and separately verifies retry eligibility.
   - EC2 covers `DescribeInstances` filters and pagination, `RunInstances` with and without a client token, and `TerminateInstances` state changes and errors. The tokenless case disables Go's automatic UUID injection for that call so both serializers receive the same input. Blood permits launch retries only with a token. Form comparison ignores parameter order and treats `+` and `%20` as equivalent space encodings.
   - The five inventory cases compare VPC filters and tags, numbered subnet IDs, managed resource visibility, interface attachments and addresses, IPv6 routes and volume attachment state.
   - EC2 security group cases include each ingress source type, numbered CIDR descriptions, renewal and revocation. The instance fixture checks public IP, tags and group membership.
   - Lambda reads cover ARN encoding, qualified function details and configuration, layer resource state, explicit zero with `GetFunctionConcurrency`, empty tag values with `ListTags` and the filters, nested version and marker in `ListLayers`. [Blood tests](../lambda/read_tests.blood) check repeated query keys separately.
   - Additional Lambda cases cover 64-bit account usage, layer versions by name and ARN, policy strings, version and URL pagination, and explicit false in CORS settings. The ARN lookup verifies that the signer includes both the fixed `find=LayerVersion` pair and the escaped ARN.
   - The configuration reads cover fractional timestamps, alias weights, code signing, scaling and runtime settings, resource policies and six more paginators. They check the fixed `List=ALL` pair and the escaped slashes inside a runtime ARN against Go’s targets and signatures.
   - Durable execution and job reads cover checkpoint tokens, status lists, explicit false, timestamps and nested event details. The Lambda Go dependency is pinned at v1.122.0 for the job APIs. Capacity provider, version and event source cases check tag maps, integer enums, unknown endpoint keys and signed retry limits.
   - Lambda also covers `ListFunctions` pagination and `Invoke` with binary payloads, function error headers and a throttling response. The tests pin two existing wire differences. Blood includes a trailing slash on the list path and uses `application/json` for invocation. Go omits that slash and sends the same payload as `application/octet-stream`.

5. **STS Query role exchanges (`fixtures/sts_protocol_vectors.json` -> `aws/runtime/sts_interop_tests.blood`)**
   - Four cases exercise `AssumeRole` and `AssumeRoleWithWebIdentity` with the same synthetic source credentials. The Go client signs the former with a session token and omits all signing headers on the latter. The generator fixes the invocation ID on unsigned requests after capture.
   - Blood compares the encoded form fields independent of order, re-signs the exact captured bytes for signed requests, and checks that the web identity request cannot be signed. The mock client verifies nested temporary credentials, expiration, and error status and code for `AccessDenied` and `InvalidIdentityToken`.

6. **Secrets Manager, SSM, KMS and SES v1** ([Go calls](control_plane.go) and [Blood comparisons](../runtime/control_plane_go_tests.blood))
   - The mock receives eleven synthetic POST requests. Secrets Manager covers unqualified and pinned reads, a write with two stage labels, and a description with two versions and a fractional deletion timestamp. SSM covers a SecureString write with a key alias, a decrypted version read and a partial batch with explicit false. Tests compare regional hosts, request bodies, JSON targets, media types, decoded fields and replay eligibility. The version token is fixed for deterministic comparison. The MAC response is a sequence of test bytes.

## Commands

Run the Blood interop tests from the repository root. The committed fixtures let you run them without Go.

```sh
blood test -k 'AWS Go SDK v2'
```

Run the full workspace suite with the following command.

```sh
blood test
```

Regenerate fixtures after updating `aws/interop/go.mod` or adding cases in `main.go`, `compute.go` or `sts.go`. The first build may download Go dependencies.

```sh
python3 aws/interop/regen.py
```

Check the committed fixtures against fresh Go SDK v2 output byte for byte.

```sh
python3 aws/interop/regen.py --check
```
