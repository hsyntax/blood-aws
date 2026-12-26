<p align="center"><img src="assets/blood-aws.svg" width="86" alt=""></p>

# blood-aws

A typed AWS SDK for Blood 0.0.23. The root workspace now uses a Smithy
protocol generator for **1,475 operations** across the eleven
[pinned models](models/models.lock). The generated API is a breaking change.
The package manifests use 0.5.0 for development. No release tag is required
to build this checkout.

## Start here

Install Blood 0.0.23, Clang 18 and libcurl development headers.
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
capabilities and FFI grants. The curl transport accepts buffered HTTPS
requests and limits response bodies to 16 MiB. It cannot send duplex or
HTTP/2-only requests. The Blood signer supports SigV4. The upstream CRT
bindings and SigV4A implementation are outside this distribution.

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
the additional upstream fixtures. The [verification report](audit/guizmaii/README.md)
distinguishes generated API coverage from protocol and live AWS checks.

```sh
make generate                 # refresh all eleven clients
make generate SERVICE=s3
make check-generated          # compare sources and run nested wire tests
make models
make properties TRIALS=100 SEED=73603
make verify                   # full offline suite including consumer install
```

## Migrating

The previous SDK and its selective generator live in [selective/](selective/).
Run its commands from that directory. Its role providers, SSO session
renewal, native transport and provisioning harnesses remain there. The new
API uses namespaces such as `aws.s3` and `aws.lambda` and provides
`aws.Call` beneath the service. The two workspaces have distinct public
types. Choose one per consumer.

The SDK adapts [guizmaii-opensource/blood-aws](sdk/NOTICE) under the
[Apache 2.0 license](sdk/LICENSE). See [third-party notices](THIRD-PARTY-NOTICES.md)
and the [project license](LICENSE).
