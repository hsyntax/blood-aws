<p align="center">
  <img src="assets/blood-aws.svg" width="86" alt="">
</p>
<h1 align="center">blood-aws</h1>
<p align="center">A typed AWS SDK for Blood.</p>
<p align="center">
  <a href="https://github.com/hsyntax/blood-aws/tags"><img alt="Latest version" src="https://img.shields.io/github/v/tag/hsyntax/blood-aws?label=version&amp;color=dc1f3a"></a>
  <a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/github/license/hsyntax/blood-aws?color=526376"></a>
</p>
<p align="center">
  <a href="docs/installation.md"><strong>Install</strong></a> ·
  <a href="#quickstart">Quickstart</a> ·
  <a href="#services">API reference</a> ·
  <a href="examples">Examples</a> ·
  <a href="docs/architecture.md">Architecture</a>
</p>

**On this branch**, live clients can use an existing [IAM Identity Center login](docs/credentials.md#iam-identity-center-sso).
The two new credential operations bring the total to 81 across ten services.
Grant the filesystem capability when [installing this checkout](docs/installation.md#using-this-checkout).

**v0.3.0** supports 79 operations across eight services. It adds
[STS role operations](docs/services/sts.md#temporary-credentials),
[37 Lambda reads](docs/services/lambda.md#read-function-settings-and-tags),
[EC2 security groups](docs/services/ec2.md), [Secrets Manager](docs/services/secretsmanager.md),
[KMS](docs/services/kms.md) and [SES v1](docs/services/ses.md).
Use the same typed calls with libcurl, pure Blood or a scripted mock. Install only the
service clients and backend your application needs.

Use curl for live requests. We verified 68 of 79 operations
against AWS in `us-west-1`. See the [live results and limits](docs/conformance.md#live-coverage)
and [migration guide](docs/client-api.md#upgrading-from-v020) before upgrading.

## Quickstart

Use [Blood 0.0.23](docs/verification.md). From the SDK checkout,
list Lambda functions using a scripted response. The demo needs no AWS
credentials and makes no AWS calls.

```sh
blood pkg fetch
blood run mockdemo.main
# Functions on first page: 0
```

All three examples call this [shared function](examples/common/sample.blood).

```blood
pub fn run() needs { aws.Transport, std.sys.Stdio } fails { aws.Error } {
    provide { lambda.Live() } {
        let page = lambda.Client.list_functions(lambda.ListFunctionsInput { max_items: .Some(1) })?
        std.sys.Stdio.eprintln("Functions on first page: ${page.functions.len()}")
    }
}
```

## Choose a backend

Provide one `aws.Transport` layer at the application root. Backends never switch automatically.

[![Application code calls typed clients through aws.Transport. Choose curl, native or mock.](assets/architecture.svg)](docs/architecture.md)

| Backend | Use it for | Wiring example |
| --- | --- | --- |
| `aws.curl` | Live AWS requests with libcurl HTTPS and SigV4 | [curl](examples/curl/main.blood) |
| `aws.mock` | Offline tests with scripted responses and a request recorder | [mock](examples/mock/main.blood) |
| `aws.native` | Experiments with Blood HTTP, TLS and signing | [native](examples/native/main.blood) |

> [!WARNING]
> Native TLS and cryptography are pre-alpha and unaudited. Keep `aws.native` out of production.
> [S3 presigning](docs/presigning.md) also uses the experimental native signer,
> even when curl handles HTTPS.

<details>
<summary><strong>Install Lambda and curl in your project</strong></summary>

Install libcurl development headers with AWS SigV4 support on the build machine.
Run these commands beside your application's `package.blood`.

```sh
sdk=github:hsyntax/blood-aws@v0.3.0
blood pkg add "$sdk" --name aws --path aws/core
blood pkg add "$sdk" --path aws/lambda
blood pkg add "$sdk" --name aws.runtime --path aws/runtime --caps Env,Clock,Random,Scheduler
blood pkg add "$sdk" --name aws.curl --path aws/curl --caps Env,Clock,Random,Scheduler --allow-ffi
blood pkg lock
```

</details>

[All installation options](docs/installation.md) · [Credentials](docs/credentials.md) · [Regions, retries and errors](docs/configuration.md)

## Services

Each service has one `Client` and one `Live()` layer. See the
[client API and migration guide](docs/client-api.md) for breaking changes,
typed errors, pagination and replay policies.

| API reference | Operations | Highlights |
| --- | ---: | --- |
| [DynamoDB](docs/services/dynamodb.md) | 10 | Items, queries, scans, batch reads and writes, transactions |
| [S3](docs/services/s3.md) | 15 | Objects, versions, metadata, copies, multipart transfers and bulk deletes |
| [EC2](docs/services/ec2.md) | 7 | Inspect instances, tags and groups, launch and terminate workers, manage ingress |
| [Secrets Manager](docs/services/secretsmanager.md) | 3 | Create, read and delete text secrets |
| [KMS](docs/services/kms.md) | 1 | Generate a MAC from a byte message using an HMAC key |
| [SES v1](docs/services/ses.md) | 1 | Send a plain-text email |
| [Lambda](docs/services/lambda.md) | 39 | Invoke and list functions, inspect durable executions, jobs, event sources, capacity, policies, aliases, URLs, layers and versions |
| [STS](docs/services/sts.md) | 3 | GetCallerIdentity, AssumeRole and AssumeRoleWithWebIdentity |
| [IAM Identity Center](docs/credentials.md#iam-identity-center-sso) | 1 | GetRoleCredentials |
| [IAM Identity Center OIDC](docs/credentials.md#iam-identity-center-sso) | 1 | CreateToken with a refresh token |

The [Blood Smithy generator](docs/codegen.md) produces all 81 operation
bindings in this checkout. Generated Blood sources
ship with the SDK, so applications can build without running the generator.

## Working with AWS

- **Credentials.** Both live backends check environment credentials (including
  temporary session tokens and Lambda execution roles), SSO profiles, ECS task roles and
  EC2 instance profiles via IMDSv2, in that order. The optional
  [`aws.roles` package](docs/credentials.md#refreshing-sts-roles) adds explicit
  AssumeRole and web identity layers with shared, on-demand refresh.
- **Requests.** Both live backends pool connections and support regional
  endpoints, endpoint overrides and deadlines. Every operation exposes a
  [typed error classifier and replay policy](docs/client-api.md#errors-and-retries).
  The [retry policy](docs/configuration.md#timeouts-and-retries) limits eligible
  requests to three attempts by default.
- **Response metadata.** Use [`aws.Capture` or a diagnostic hook](docs/client-api.md#response-metadata)
  to read HTTP status, AWS request IDs, S3 extended IDs and server time
  on successful calls and service errors across all clients.
- **Pagination.** All 25 paginated operations offer
  [`input.next_page(page)?`](docs/client-api.md#pagination). The helper keeps
  filters and page size, rejects an immediately repeated cursor and returns
  `.None` at the end.
- **S3 transfers.** [Upload and download helpers](docs/services/s3.md#streaming-transfers)
  process one span at a time using multipart uploads and version- or ETag-checked
  range reads. Transfers are sequential. Use the client directly for resumable uploads.
- **DynamoDB.** [Batch helpers](docs/services/dynamodb.md#pages-and-batches) retry
  only unprocessed entries. [Transactional writes](docs/services/dynamodb.md#transactional-writes)
  reuse the same request token on retries and report cancellation reasons in input order.

## Verification

Run `make test` for the offline SDK suite or [`make models`](docs/verification.md#model-verification)
for bounded verification of the SDK and generator. Use [`make properties`](docs/verification.md#property-tests)
to sweep deterministic seeds across the SDK and Smithy generator.

Run `make check-generated` to check reproducibility and run the generator suite.
Use `make parity` to compare generated requests and responses with the
original wire contract and AWS SDK for Go fixtures.
Use the [AWS conformance scenarios](docs/conformance.md) to check selected
operations against real AWS and compare inventory with the Go SDK.
Run `make install-test` to exercise fresh consumers of the checkout.
On a release tag, `make install-release-test` verifies installation from GitHub.

[Verification and live tests](docs/verification.md) · [Benchmark chart and methodology](docs/benchmarks.md)

---

[MIT license](LICENSE) · [Third-party notices](THIRD-PARTY-NOTICES.md)
