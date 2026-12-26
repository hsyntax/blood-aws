[blood-aws](../README.md) · [Credentials](credentials.md)

# Configuration and failure handling

## Region and endpoints

`aws.runtime.from_env()` reads `AWS_REGION` first and then
`AWS_DEFAULT_REGION`. For explicit configuration, use
`aws.Config.default_for_region("us-west-2")?`. Both use regional HTTPS
origins. The SDK resolves Lambda, KMS, Secrets Manager, SSM and SES v1 using
the region’s partition. Other services retain their standard AWS partition defaults.
Pass raw keys and query values so the signer encodes them exactly once.

| Service | Endpoint override |
| --- | --- |
| DynamoDB | `AWS_ENDPOINT_URL_DYNAMODB` |
| S3 | `AWS_ENDPOINT_URL_S3` |
| EC2 | `AWS_ENDPOINT_URL_EC2` |
| Lambda | `AWS_ENDPOINT_URL_LAMBDA` |
| STS | `AWS_ENDPOINT_URL_STS` |
| Secrets Manager | `AWS_ENDPOINT_URL_SECRETS_MANAGER` |
| SSM | `AWS_ENDPOINT_URL_SSM` |
| KMS | `AWS_ENDPOINT_URL_KMS` |
| SES v1 | `AWS_ENDPOINT_URL_SES` |

Only use trusted origins. They can receive signed traffic, session tokens and web identity tokens.
Overrides reject paths, userinfo, queries and fragments. Both transports
disable redirects. Cleartext HTTP is restricted to explicit loopback hosts
and the restricted metadata origins. The native default reactor blocks HTTP
and private IPs. The [native loopback example](../examples/native/main.blood)
uses an explicit reactor configuration and synthetic keys.

### Lambda routing

`lambda_endpoint` now holds only an explicit override. Its default is empty.
Call `aws.resolve_endpoint(cfg, "lambda")?` to inspect the effective origin.
The Lambda client selects a regional endpoint at dispatch, including the
partition suffix for China, GovCloud, sovereign and isolated regions.

```blood
let cfg = aws.Config.default_for_region("us-west-2")?
cfg.lambda_fips = true
cfg.lambda_dual_stack = true
let ep = aws.resolve_endpoint(cfg, "lambda")?
assert ep.origin == "https://lambda-fips.us-west-2.api.aws"
```

These settings select the hostname. They do not change the signing region,
the SigV4 service name or the TLS implementation. An explicit Lambda override
cannot be combined with either option. The runtime rejects an unsupported
regional partition before credential lookup. A custom origin still needs a
valid signing region.

## Timeouts and retries

| Setting | Default | Scope |
| --- | ---: | --- |
| `timeout_ms` | 30,000 | One transport call, including attempts and backoff |
| `max_attempts` | 3 | Includes the first send |
| S3 `max_response_bytes` | 64 MiB | Buffered full-object reads. Use a range or override the cap for larger objects |

Increase the timeout for long synchronous invocations. Metadata requests
have separate timeouts. A blocking provider can overrun the call budget.
The runtime checks cancellation and the deadline again after credential
resolution and before handing the request to the backend.

Every operation exposes `input.replay_policy()`. This [policy](../aws/core/retry.blood)
describes whether the transport can resend exactly the same request.

| Policy | Examples |
| --- | --- |
| `.Never` | STS role exchanges, conditional writes, transaction writes, ordinary Lambda invocations and multipart completion |
| `.ReadOnly` | Reads, listings and Lambda DryRun |
| `.Idempotent` | UploadPart with fixed bytes, upload ID and part number, or EC2 termination |
| `.Tokenized` | RunInstances with a nonempty client token |

Each SigV4 attempt resolves credentials and signs afresh. The STS web
identity exchange uses its form token and skips credential resolution.
A refresh has its own STS transport deadline. Eligible requests
retry transient transport failures and HTTP 408, 429, 500, 502, 503 and 504
with bounded full jitter and numeric `Retry-After`.

- [EC2](services/ec2.md) retries launches only with a nonempty client token.
- [Parameter Store](services/ssm.md) reads may retry. `PutParameter` runs once.
- Security group reads, `DescribeSecret` and `GetSecretValue` may retry.
  Ingress changes, secret writes and deletion, `GenerateMac` and `SendEmail` run once.
  A lost email response leaves delivery uncertain. Reconcile at the
  application level before sending another code.
- Ordinary [Lambda invocations](services/lambda.md), [S3 writes](services/s3.md)
  and ordinary [DynamoDB writes](services/dynamodb.md) are never automatically
  replayed by the transport.
- UploadPart may replay identical bytes with the same upload ID and part number.
- The DynamoDB Transactions layer owns a separate retry budget and preserves
  the request token. A lost response or 5xx leaves the outcome unknown.
  Reconcile ambiguous writes before issuing another one.

## Errors

Every operation exposes a [typed error classifier](client-api.md#errors-and-retries).
The underlying service error retains the status, code and message.
STS role exchanges, SES, KMS, SSM and Secrets Manager replace potentially
sensitive service messages. The
refresh cache also sanitizes credential source failures.

| [`aws.Error`](../aws/core/types.blood) variant | What to check |
| --- | --- |
| `Config` | Region, endpoint and input validation |
| `Credentials` | Key pairing, session token and role availability |
| `Transport` | Connectivity, timeout, cancellation and whether a write might have succeeded |
| `InvalidResponse` | Response size, structure and service-specific metadata |
| `Service` | HTTP `status`, service `code` and `message` |

Avoid logging signed headers, payloads and untrusted service messages.

The SDK omits streaming request signatures,
SigV4a, specialized endpoint variants and automatic cross-region redirects.
