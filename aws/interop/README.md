# AWS Go SDK v2 Offline Differential Interop Tests

This directory provides deterministic, offline differential tests comparing Blood's AWS SDK (`aws/core`, `aws/s3`, `aws/dynamodb`) against the official AWS SDK for Go v2 pinned in `aws/interop/go.mod`.

- **No network I/O**: all signing and client protocol tests run fully offline using an in-memory mock HTTP client.
- **No real credentials**: uses synthetic non-AWS test keys (`TESTACCESSKEY0000001`).
- The generator uses its own Go module. It builds in a temporary directory.

## What is tested

1. **SigV4 differential signing (`fixtures/sigv4_vectors.json` -> `aws/core/go_interop_tests.blood`)**
   - 20 vectors signed directly by `github.com/aws/aws-sdk-go-v2/aws/signer/v4` (`DisableURIPathEscaping: true` for S3, `false` for non-S3) with `URL.Opaque` pre-escaping.
   - Covers S3 raw path preservation (`//`, `.`, `..`), special characters (` `, `+`, `%20`, `*`, `:`, `@`, `=`, `&`, `#`, `?`), RFC 3986 unreserved characters (`-._~`), UTF-8/emoji paths, unsorted and sort-after-encoding query parameters, duplicate query keys, empty query values, mixed-case/whitespace/duplicate header canonicalization, `Content-Length`, `X-Amz-Content-Sha256` (`UNSIGNED-PAYLOAD` and SHA-256), session tokens (`X-Amz-Security-Token`), loopback ports, epoch/leap-day/year-boundary UTC timestamps, DynamoDB `POST /`, and non-S3 (`sts`) double-escaped paths.
   - Also re-signs every captured wire request from real Go `s3.Client` and `dynamodb.Client` calls and asserts byte-for-byte `Authorization` parity.
2. **S3 protocol interop (`fixtures/s3_protocol_vectors.json` -> `aws/s3/go_interop_tests.blood`)**
   - Generated from real `service/s3.Client` (`UsePathStyle: true`) calls: `PutObject` (`If-None-Match: *`, binary body, `200`, `412 PreconditionFailed`), `GetObject` (special-char key `200`, ranged `206`, `404 NoSuchKey`, `416 InvalidRange`), `ListObjectsV2` (pagination, query encoding, XML entities, RFC 3339 timestamps), `HeadObject` (versioned metadata), `DeleteObject` (`204`), and `DeleteObjects` (batch XML request and partial per-key `<Error>` response).
3. **DynamoDB protocol interop (`fixtures/dynamodb_protocol_vectors.json` -> `aws/dynamodb/go_interop_tests.blood`)**
   - Generated from real `service/dynamodb.Client` calls: `GetItem` (all 10 `AttributeValue` wire types `S`/`N`/`B`/`BOOL`/`NULL`/`SS`/`NS`/`BS`/`L`/`M`, `ConsistentRead`, `ConsumedCapacity`, missing item), `PutItem` (conditional expressions, names/values), `UpdateItem`, `DeleteItem`, `Query`, `Scan` (filtered parallel page with a binary cursor), `BatchGetItem` (partial reads), `BatchWriteItem`, `TransactGetItems` (ordered misses and per-item projection), `TransactWriteItems`, and AWS JSON 1.0 error decoding (`ConditionalCheckFailedException`, `ResourceNotFoundException`, `TransactionCanceledException`).

## Commands

Run the Blood interop tests (no Go toolchain needed once fixtures are committed):

```sh
blood test aws/core/go_interop_tests.blood aws/s3/go_interop_tests.blood aws/dynamodb/go_interop_tests.blood
```

Or run the full workspace suite as usual:

```sh
blood test
```

Regenerate fixtures from `aws/interop/go.mod` (for example after updating AWS Go SDK v2 or adding cases in `main.go`):

```sh
python3 aws/interop/regen.py
```

Verify committed fixtures match fresh offline Go SDK v2 output byte-for-byte:

```sh
python3 aws/interop/regen.py --check
```
