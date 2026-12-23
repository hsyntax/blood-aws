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

## Quickstart

From the SDK checkout, list Lambda functions using a scripted response. The demo
needs no AWS credentials and makes no AWS calls.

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

<details>
<summary><strong>Install Lambda and curl in your project</strong></summary>

Install libcurl development headers with AWS SigV4 support on the build machine.
Run these commands beside your application's `package.blood`.

```sh
sdk=github:hsyntax/blood-aws@v0.1.0
blood pkg add "$sdk" --name aws --path aws/core
blood pkg add "$sdk" --path aws/lambda
blood pkg add "$sdk" --name aws.runtime --path aws/runtime --caps Env,Clock,Random,Scheduler
blood pkg add "$sdk" --name aws.curl --path aws/curl --caps Env,Clock,Random,Scheduler --allow-ffi
blood pkg lock
```

</details>

[All installation options](docs/installation.md) · [Credentials](docs/credentials.md) · [Regions, retries and errors](docs/configuration.md)

## Services

The SDK supports **19 operations** across four services.

| API reference | Operations | Highlights |
| --- | ---: | --- |
| [DynamoDB](docs/services/dynamodb.md) | 9 | Items, queries, scans, batches and transactions |
| [S3](docs/services/s3.md) | 5 | Objects, byte ranges, listings and bulk deletes |
| [EC2](docs/services/ec2.md) | 3 | Describe, launch and terminate instances |
| [Lambda](docs/services/lambda.md) | 2 | Invoke and list functions |

## Verification

**109 tests** · **8 exhaustive models** · **39 AWS SDK for Go fixtures**

Run `blood test` for the offline suite or `make models` for the finite-state checks.

[Verification and live tests](docs/verification.md) · [Benchmark chart and methodology](docs/benchmarks.md)

---

[MIT license](LICENSE) · [Third-party notices](THIRD-PARTY-NOTICES.md)
