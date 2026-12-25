[blood-aws](../README.md) · [Installation](installation.md)

# Credentials

The live backends share a [credential provider](../aws/runtime/credentials.blood).
The mock backend skips credential lookup entirely.

| Source | How the SDK selects it |
| --- | --- |
| Environment | `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`, plus `AWS_SESSION_TOKEN` for temporary credentials |
| IAM Identity Center | Use the default or selected modern SSO profile and its cached CLI login |
| ECS task role | When neither environment credentials nor SSO applies, use the task's `AWS_CONTAINER_CREDENTIALS_RELATIVE_URI` |
| EC2 instance profile | When no preceding source applies, request role credentials over IMDSv2 |
| Custom | Supply your own `aws.CredentialProvider` when wiring the lower-level runtime |

## Environment and execution roles

Call `aws.runtime.capture_credential_env()` inside `std.sys.Host` and provide
`aws.runtime.Settings.Fixed(cfg, env)` with the backend. This captures a
snapshot, including Lambda execution-role credentials. Rebuild the scope
when the environment rotates. Partial credentials, including a session token
on its own, fail with `aws.Error.Credentials`.

Keep secrets out of manifests, compiler arguments, logs and test fixtures.

## IAM Identity Center (SSO)

This checkout adds SSO support after v0.3.0. Use the [checkout capability grants](installation.md#using-this-checkout).
Run `aws configure sso` once or create a modern profile in `~/.aws/config`.

```ini
[profile dev]
sso_session = company
sso_account_id = 123456789012
sso_role_name = Developer

[sso-session company]
sso_region = us-east-1
sso_start_url = https://example.awsapps.com/start
sso_registration_scopes = sso:account:access
```

Sign in outside the SDK. Start the application from the same environment.

```sh
aws sso login --profile dev
export AWS_PROFILE=dev
export AWS_REGION=us-west-2
```

To use `[default]`, leave `AWS_PROFILE` unset and run `aws sso login`.
`AWS_CONFIG_FILE` overrides the config path. A leading `~/` expands using the
captured `HOME`. Other users' home directories (`~user`) and variable references
in the path are unsupported and return a credential error. The parser accepts
`=` or `:` between keys and values and `#` or `;` comments after section headers.
SSO keys must be top-level, single-line options.
The SDK always locates the login in
`$HOME/.aws/sso/cache` using the session name. The service region still comes
from the application configuration, `AWS_REGION` or `AWS_DEFAULT_REGION`.
Only the credential exchanges use `sso_region`.

The default provider checks environment keys and the web identity guard
before reading config. It pins the selected account, role and session for
the provider lifetime. Rebuild the scope to change profiles. A missing
config or a profile with no SSO settings leaves ECS and EC2 available.
Incomplete or unsupported SSO settings fail closed. Missing, expired or
rejected logins return a credential error. Sign in again for the same profile.
The SDK never starts the AWS CLI or an interactive login flow.

The provider calls `GetRoleCredentials` through the [generated SSO client](../aws/sso/generated)
and caches the result in memory with the [same refresh rules](#refresh-and-failure-behavior)
as other roles. Each refresh reopens the CLI login. If its access token has
expired and the client registration and refresh token are usable, the
[OIDC client](../aws/ssooidc/generated) calls `CreateToken` with the
`refresh_token` grant. The SDK preserves other cache fields, updates rotated
tokens and replaces the file atomically with mode `0600`. Keep the cache
directory private and writable.

Concurrent SDK processes coordinate through a sibling `.lock` file. If another
build is renewing the login, the provider waits up to one second, checking
every 50 ms. It rereads the cache after acquiring the lock or reaching the
limit and reuses a fresh access token. If the lock is still held and the
token is still expired, retry the request later. The CLI does not share this
lock. The SDK checks for a changed login immediately before publishing, but
a CLI write between that check and the atomic replacement can still race.

OIDC throttling (`slow_down` or HTTP 429) also calls for retrying later.
An invalid grant, expired token or rejected client registration requires
a fresh `aws sso login`. The SDK never retries the same OIDC request
automatically or includes remote error messages in credential errors.

Legacy inline SSO profiles, general shared credentials files, role chains
through `source_profile` and `credential_process` are unsupported.
The config file is limited to 1 MiB and the login file to 64 KiB.
Use curl for real logins. Keep the experimental native backend on synthetic credentials.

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

Arbitrary container endpoints remain outside the built-in chain.
The optional [live test launcher](verification.md#opt-in-real-aws-checks)
can export temporary credentials from an AWS CLI profile.

## Refreshing STS roles

[Install the optional `aws.roles` package](installation.md) from the v0.3.0 tag.
Choose a source explicitly for each role. Bind `sts.Live()` to the **base**
transport first. The inner transport then resolves the new session without
calling itself. Bind application clients inside that inner scope.

### AssumeRole

This example uses curl and the ordinary credential chain to sign the
[AssumeRole](services/sts.md#temporary-credentials) exchange. The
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
