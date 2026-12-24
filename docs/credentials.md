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

Shared profiles, SSO, arbitrary container endpoints, web identity and STS
AssumeRole are outside the built-in chain. The optional
[live test launcher](verification.md#opt-in-real-aws-checks) can export
temporary credentials from an AWS CLI profile.
