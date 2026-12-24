[blood-aws](../README.md) · [Installation](installation.md)

# Credentials

The live backends share a [credential provider](../aws/runtime/credentials.blood).
The mock backend skips credential lookup entirely.

| Source | How the SDK selects it |
| --- | --- |
| Environment | `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`, plus `AWS_SESSION_TOKEN` for temporary credentials |
| ECS task role | When static environment credentials are absent, use the task's `AWS_CONTAINER_CREDENTIALS_RELATIVE_URI` |
| EC2 instance profile | When neither source above is configured, request role credentials over IMDSv2 |
| Custom | Supply your own `aws.CredentialProvider` when wiring the lower-level runtime |

## Environment and execution roles

Call `aws.runtime.capture_credential_env()` inside `std.sys.Host` and provide
`aws.runtime.Settings.Fixed(cfg, env)` with the backend. This captures a
snapshot, including Lambda execution-role credentials. Rebuild the scope
when the environment rotates. Partial credentials, including a session token
on its own, fail with `aws.Error.Credentials`.

Keep secrets out of manifests, compiler arguments, logs and test fixtures.

## ECS and EC2 roles

Both live backends cache temporary role credentials and share a refresh
among concurrent callers. Both EC2 and ECS role responses must include a
nonempty session token. During an outage the provider can serve the last
credentials only until they expire. Rebuild the provider when switching roles.

On ECS or Fargate, assign a [task IAM role](https://docs.aws.amazon.com/AmazonECS/latest/developerguide/security-iam-roles.html).
ECS supplies `AWS_CONTAINER_CREDENTIALS_RELATIVE_URI`. The SDK accepts
`/v2/credentials/<id>` with 1–256 ASCII letters, digits, hyphens or underscores
in the ID. It sends a single-hop GET to `http://169.254.170.2` with that path.
A malformed path, a failed ECS request or a standalone
`AWS_CONTAINER_CREDENTIALS_FULL_URI` fails closed. The provider never switches
to the EC2 instance role after an ECS failure.

On EC2 the provider requests an IMDSv2 token and uses only the instance role
metadata paths at `http://169.254.169.254`. There is no IMDSv1 fallback.
Set `AWS_EC2_METADATA_DISABLED=true` to disable EC2 metadata lookup.
This setting leaves ECS task credentials available.

## Explicit credentials

For static credentials or a custom refresh policy, provide
`aws.runtime.StaticCredentials(creds)` or your provider alongside
`aws.runtime.Live(cfg)` and the selected signed attempt layer. See the
loopback branches of the [curl](../examples/curl/main.blood) and
[native](../examples/native/main.blood) examples for the wiring.

Shared profiles, SSO and arbitrary container endpoints remain outside the
built-in chain. The optional [live test launcher](verification.md#opt-in-real-aws-checks)
can export temporary credentials from an AWS CLI profile.

## Refreshing STS roles

[Install the optional `aws.roles` package](installation.md) from the checkout.
Choose a source explicitly for each role. Bind `sts.Live()` to the **base**
transport first. The inner transport then resolves the new session without
calling itself. Bind application clients inside that inner scope.

### AssumeRole

This example uses curl and the ordinary credential chain to sign the
[AssumeRole](services/sts.md#temporary-credentials-checkout) exchange. The
application receives only the role transport. Reuse this scope across calls.

```blood
provide { std.sys.Host, aws.curl.Raw } {
    let cfg = aws.runtime.from_env()?
    let env = aws.runtime.capture_credential_env()
    let role = sts.AssumeRoleInput {
        role_arn: "arn:aws:iam::123456789012:role/Example",
        role_session_name: "worker",
    }
    provide { aws.runtime.Settings.Fixed(cfg, env), aws.curl.Backend, sts.Live() } {
        provide { aws.roles.AssumeRole(role), aws.runtime.CachedCredentials, aws.runtime.Live(cfg) } {
            application()?
        }
    }
}
```

For the experimental backend omit `aws.curl.Raw` and use `aws.native.Backend`.
Use synthetic credentials for native testing. Its cryptography and TLS are
unaudited. A refreshing provider rejects fixed MFA codes. Use
`sts.Client.assume_role` directly for a one-time exchange or implement
`aws.runtime.CredentialSource` to acquire a fresh code for every session.

### Web identity

Set [`AWS_ROLE_ARN` and `AWS_WEB_IDENTITY_TOKEN_FILE`](https://docs.aws.amazon.com/sdkref/latest/guide/feature-assume-role-credentials.html).
The optional `AWS_ROLE_SESSION_NAME` defaults to `blood-aws`. Within the
outer `provide` that binds `sts.Live()`, replace the inner scope above with
the following code. The token exchange skips the base credential provider
entirely, even when environment keys are present.

```blood
let web = aws.roles.web_identity_from_env()?
provide { aws.roles.WebIdentity(web), aws.runtime.CachedCredentials, aws.runtime.Live(cfg) } {
    application()?
}
```

You can also construct `aws.roles.WebIdentityConfig` directly. The provider
reopens the trusted regular file for each exchange so projected-volume
rotations are visible. It reads up to 20,002 bytes including a possible CRLF,
requires UTF-8 and trims surrounding whitespace. Only use trusted file paths
and STS endpoints. The token goes in the form body. For an application-managed
token, provide `aws.roles.TokenSource.read()` and use
`aws.roles.WebIdentityWithTokenSource(web)` with an empty `token_file`.

The ordinary credential chain keeps explicit environment keys first. Without
those keys, a configured `AWS_WEB_IDENTITY_TOKEN_FILE` blocks automatic ECS
and EC2 lookup. Select the web identity layer explicitly to use that file.

### Refresh and failure behavior

Each `aws.runtime.CachedCredentials` layer owns one session. The first lookup
loads it, and concurrent callers share the in-flight refresh. The next lookup
within five minutes of expiration triggers renewal. For lifetimes of five
minutes or less, renewal starts halfway through. There is no background task.

If renewal fails, callers may reuse the same session only until its absolute
expiration. The next lookup tries again. Without a valid session, the cache
returns `aws.Error.Credentials` without exposing source diagnostics. It never
switches identities. Rebuild the layer when changing role, source or file path.

Run `make loopback` for a [runnable example](../examples/roles/main.blood)
that uses both providers with synthetic credentials and checks the resulting
signed requests on both transports.
