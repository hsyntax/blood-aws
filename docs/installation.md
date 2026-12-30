[blood-aws](../README.md)

# Installation

Run these commands from the directory containing your application's
`package.blood`. Blood fetches the packages directly from the public GitHub
repository. Use the same release for every package.

Use [Blood 0.0.28](verification.md) with its matching standard library.
These instructions install **v0.4.0** for curl and mock. The experimental
native backend requires a newer SDK revision on Blood 0.0.28. See the
[migration guide](client-api.md#upgrading-from-v030) for changes since v0.3.0.

Both live backends require filesystem access to read AWS profiles and renew
[SSO sessions](credentials.md#iam-identity-center-sso). The runtime includes
`sso` and `ssooidc` automatically. Add them directly only if your application
calls their generated clients.

## 1. Add the core and your service clients

Start with the shared types and transport interface.

```sh
sdk=github:hsyntax/blood-aws@v0.4.0
blood pkg add "$sdk" --name aws --path aws/core
```

In the same shell, run only the lines for the [services](../README.md#services)
your application uses.

```sh
blood pkg add "$sdk" --path aws/s3
blood pkg add "$sdk" --path aws/dynamodb
blood pkg add "$sdk" --path aws/ec2
blood pkg add "$sdk" --path aws/lambda
blood pkg add "$sdk" --path aws/sts
```

For a full `blood check`, append `--caps Clock` to the S3 command for the
presigner and `--caps Clock,Random` to the DynamoDB command for transactions
and batch retries. A full check includes these helpers even if your application
doesn't call them. S3, EC2 and STS pull in the XML parser automatically.

For Secrets Manager, KMS and SES, add the dependencies you need to
`package.blood`. Secrets Manager uses
randomness to generate a version token when creating a secret.

```blood
Dep { name: "secretsmanager", source: .Git { url: "https://github.com/hsyntax/blood-aws.git", tag: "v0.4.0", path: "aws/secretsmanager" }, caps: [.Random] }
Dep { name: "kms", source: .Git { url: "https://github.com/hsyntax/blood-aws.git", tag: "v0.4.0", path: "aws/kms" } }
Dep { name: "ses", source: .Git { url: "https://github.com/hsyntax/blood-aws.git", tag: "v0.4.0", path: "aws/ses" } }
```

[SSM Parameter Store](services/ssm.md) is available in this checkout
after v0.4.0. Pin all SDK dependencies to the same commit containing
`aws/ssm` and use package name `ssm`. It pulls in `aws.jsonrpc` automatically.

For refreshing role credentials, include `sts` and `aws.runtime` and add
this optional dependency. Direct STS calls only need the STS client
and your transport.

```blood
Dep {
    name: "aws.roles"
    source: .Git { url: "https://github.com/hsyntax/blood-aws.git", tag: "v0.4.0", path: "aws/roles" }
    caps: [.Env, .Fs, .Clock, .Random, .Scheduler]
}
```

## 2. Add a backend

### Live requests with curl

Install the libcurl development headers
with [AWS SigV4 support](https://curl.se/libcurl/c/CURLOPT_AWS_SIGV4.html)
on the build machine (`libcurl4-openssl-dev` on Ubuntu). The SDK was tested
with Clang 18 on Linux x86-64. For conditional S3 copies, use a libcurl
build that passes the [copy signing check](verification.md#conditional-s3-copy).
We verified libcurl 8.21.0 against AWS. The 8.5.0 build we tested signs
the copy source headers in the wrong order.

```sh
blood pkg add "$sdk" --name aws.runtime --path aws/runtime --caps Env,Clock,Fs,Random,Scheduler
blood pkg add "$sdk" --name aws.curl --path aws/curl --caps Env,Clock,Fs,Random,Scheduler --allow-ffi
```

### Offline tests with mock

Add the mock to your test dependencies. A mock-only
project can skip both live packages and libcurl. Omit `--test` if the mock
is used outside tests.

```sh
blood pkg add "$sdk" --name aws.mock --path aws/mock --test
```

<details>
<summary>Experimental pure Blood backend (unaudited, for testing only)</summary>

The native client needs an explicit TLS provider. Until the next SDK release,
use the full commit SHA of a checkout with this migration for `<revision>`.
Use the same `rev` in place of `tag: "v0.4.0"` for every SDK dependency,
including core and service clients. Add these entries to `deps` in
`package.blood` in place of the curl installation commands.

```blood
Dep { name: "tls", source: .Blood, caps: [.Fs] }
Dep { name: "aws.runtime", source: .Git { url: "https://github.com/hsyntax/blood-aws.git", rev: "<revision>", path: "aws/runtime" },
    caps: [.Env, .Clock, .Fs, .Random, .Scheduler] }
Dep { name: "aws.native", source: .Git { url: "https://github.com/hsyntax/blood-aws.git", rev: "<revision>", path: "aws/native" },
    caps: [.Env, .Clock, .Fs, .Net, .Process, .Random, .Scheduler] }
```

Merge these grants into `workspace.blood` at the workspace root, or into
`package.blood` for a standalone package. Remove the old grant for
`["aws.native", "http", "tls"]` because `tls` is now a direct dependency.

```blood
grants: [
    Grant { source: .Blood, via: ["aws.native", "http"], caps: [.Clock, .Fs, .Net, .Process, .Random, .Scheduler] }
    Grant { source: .Blood, via: ["aws.native", "http", "schedule"], caps: [.Clock] }
    Grant { source: .Blood, via: ["aws.native", "http", "tls.io"], caps: [.Fs, .Net] }
]
```

</details>

## 3. Lock dependencies

Run `blood pkg lock` at the project root. Commit the changed manifests and
`package.lock`. Other machines can then run `blood pkg fetch` to install the
locked versions. For Blood Boiler, populate the worker's package cache and
install any required headers there.

## 4. Wire the application

The function below only needs the Lambda client. Both entry points call it
unchanged. Add this function and **one** entry point to your package.

```blood
priv fn first_page() -> u64 needs { lambda.Client } fails { aws.Error } {
    let page = lambda.Client.list_functions(lambda.ListFunctionsInput { max_items: .Some(1) })?
    page.functions.len()
}
```

### Curl

Set `AWS_REGION` and provide [credentials](credentials.md) at runtime.
Keep the backend scope open across calls to reuse connections and credentials.

```blood
pub fn main() fails { aws.Error } {
    provide { std.sys.Host, aws.curl.Raw } {
        let cfg = aws.runtime.from_env()?
        let env = aws.runtime.capture_credential_env()
        provide { aws.runtime.Settings.Fixed(cfg, env), aws.curl.Backend, lambda.Live() } {
            let count = first_page()?
            std.sys.Stdio.eprintln("Functions on first page: $count")
        }
    }
}
```

### Mock

For this executable, install `aws.mock` without `--test`. Supply one
`Result<aws.Response, aws.Error>` per logical call. The recorder captures
unsigned request bodies, so use synthetic data.

```blood
pub fn main() fails { aws.Error } {
    let reply = aws.mock.text(200, r#"{"Functions":[]}"#)
    provide { std.sys.Host, aws.mock.Backend([move reply]), lambda.Live() } {
        let count = first_page()?
        std.sys.Stdio.eprintln("Functions on first page: $count")
    }
}
```

### Native

For disposable tests only, replace `aws.curl.Backend` with
`aws.native.Backend`, replace `aws.curl.Raw` with `tls.Unaudited` at the
entry point and remove the FFI permission. Blood TLS and cryptography are
pre-alpha and unaudited.

See the complete [curl](../examples/curl/main.blood), [mock](../examples/mock/main.blood)
and [native](../examples/native/main.blood) examples with their
[shared application code](../examples/common/sample.blood).
