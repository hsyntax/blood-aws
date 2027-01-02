<p align="center"><img src="assets/blood-aws.svg" width="86" alt=""></p>

# blood-aws

A typed AWS SDK for Blood 0.0.28. The root workspace now uses a Smithy
protocol generator for **1,475 operations** across the eleven
[pinned models](models/models.lock). The generated API is a breaking change.
The published `v0.5.0-beta.2` tag pins Blood 0.0.24. To use that beta,
pin all SDK dependencies to the tag and run `blood pkg lock` in your
project. If upgrading from v0.4.0, update the
[package paths](sdk/README.md) and use the [inventory example](sdk/probe/main.blood)
to adapt your client setup.

## Start here

Install Blood 0.0.28, Clang 18, libcurl 8.14.0+ with development headers, Python 3 and OpenSSL.
From the repository root run

```sh
blood pkg fetch
make test
make build
```

The build produces the generator and a read-only inventory example. It never
contacts AWS. The [example manifest](sdk/probe/package.blood) and
[program](sdk/probe/main.blood) show the dependencies and the layers needed
to send signed HTTPS requests. A function taking a service as a dependency
can also run with a scripted implementation.

```blood
pub fn caller() -> aws.sts.GetCallerIdentityResponse
    needs { aws.sts.Sts } fails { aws.Error } {
    aws.sts.Sts.get_caller_identity(aws.sts.GetCallerIdentityRequest {})?
}
```

For a consumer outside this repository, use the same Git revision for all
packages. See the [tested manifest](tests/install-generated.sh) for paths,
capabilities and FFI grants. The [pooled curl transport](sdk/transport/README.md)
accepts buffered HTTPS requests. The examples use `aws.curl.SigV4` with
`aws.curl.Signed` to sign ordinary requests in libcurl. CI and Boiler
build against libcurl 8.21.0. Duplex calls, HTTP/2-only requests and SigV4A
are unsupported. The separate Blood signer
supports presigning and S3 Express sessions. It uses unaudited `std.crypto`
and is intended for development and testing.

See the [runtime guide](sdk/README.md#runtime) for retries, deadlines and
response limits, [DynamoDB helpers](docs/dynamodb.md) for batch and
transaction handling, and [diagnostics and mocks](docs/diagnostics.md) for
observing and scripting calls. The [HTTPS benchmark](docs/benchmarks.md)
exercises both signers with synthetic credentials.

## Authentication

The [default credential chain](sdk/providers/README.md) picks up environment
keys, an existing IAM Identity Center login, an ECS task role or EC2 IMDSv2
credentials. It renews eligible sessions and shares refreshes between callers.
The optional [role providers](sdk/roles/README.md) support STS AssumeRole
and rotating web identity tokens. Your application can also supply its own
`aws.CredentialsProvider`.

## Generated services

| Protocol | Pinned clients |
| --- | --- |
| AWS JSON 1.0 | [DynamoDB](sdk/aws/dynamodb/service.blood) |
| AWS JSON 1.1 | [KMS](sdk/aws/kms/service.blood), [Secrets Manager](sdk/aws/secretsmanager/service.blood), [SSM](sdk/aws/ssm/service.blood) |
| AWS Query | [SES](sdk/aws/ses/service.blood), [STS](sdk/aws/sts/service.blood) |
| EC2 Query | [EC2](sdk/aws/ec2/service.blood) |
| REST JSON | [Lambda](sdk/aws/lambda/service.blood), [SSO](sdk/aws/sso/service.blood), [SSO OIDC](sdk/aws/ssooidc/service.blood) |
| REST XML | [S3](sdk/aws/s3/service.blood) |

The [SDK guide](sdk/README.md) covers generation, retries, pagination and
the additional upstream fixtures. The [verification report](docs/verification/README.md)
distinguishes generated API coverage from protocol and live AWS checks.

```sh
make generate                 # refresh all eleven clients
make generate SERVICE=s3
make check-generated          # compare sources and run nested wire tests
make models
make properties TRIALS=100 SEED=73603
make verify                   # full offline suite including consumer install
```

## Verification against AWS

The [conformance guide](docs/conformance.md) covers the 98 live probes and
five synthetic cases. `make conformance-check` validates the registry offline.
`make interop` tests the [Go reference client](tests/interop/README.md)
and checks its recordings. Use the Go version pinned in
[go.mod](tests/interop/go.mod). Contacting AWS requires explicit opt-in.

The SDK adapts [guizmaii-opensource/blood-aws](sdk/NOTICE) under the
[Apache 2.0 license](sdk/LICENSE). See [third-party notices](THIRD-PARTY-NOTICES.md)
and the [project license](LICENSE).
