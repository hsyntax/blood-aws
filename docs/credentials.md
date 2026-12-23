[blood-aws](../README.md) · [Installation](installation.md)

# Credentials

The live backends share a [credential provider](../aws/runtime/credentials.blood).
The mock backend skips credential lookup entirely.

| Source | How the SDK selects it |
| --- | --- |
| Environment | `AWS_ACCESS_KEY_ID` and `AWS_SECRET_ACCESS_KEY`, plus `AWS_SESSION_TOKEN` for temporary credentials |
| EC2 instance profile | When all three environment values are absent or empty, request role credentials over IMDSv2 |
| Custom | Supply your own `aws.CredentialProvider` when wiring the lower-level runtime |

## Environment and execution roles

Call `aws.runtime.capture_credential_env()` inside `std.sys.Host` and provide
`aws.runtime.Settings.Fixed(cfg, env)` with the backend. This captures a
snapshot, including Lambda execution-role credentials. Rebuild the scope
when the environment rotates. Partial credentials, including a session token
on its own, fail with `aws.Error.Credentials`.

Keep secrets out of manifests, compiler arguments, logs and test fixtures.

## EC2 instance profiles

The provider uses a dedicated metadata transport restricted to the IMDSv2
origin and role paths. It caches credentials and shares a refresh among
concurrent callers. If the refresh fails, callers can use the previous
credentials only until they expire. The provider never falls back to IMDSv1.

Set `AWS_EC2_METADATA_DISABLED=true` to disable metadata lookup.

## Explicit credentials

For static credentials or a custom refresh policy, provide
`aws.runtime.StaticCredentials(creds)` or your provider alongside
`aws.runtime.Live(cfg)` and the selected signed attempt layer. See the
loopback branches of the [curl](../examples/curl/main.blood) and
[native](../examples/native/main.blood) examples for the wiring.

Shared profiles, SSO, ECS credential endpoints, web identity and STS
AssumeRole are outside the built-in chain. The optional
[live test launcher](verification.md#opt-in-real-aws-checks) can export
temporary credentials from an AWS CLI profile.
