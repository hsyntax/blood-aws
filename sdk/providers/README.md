# Credential providers

The `aws.credentials` package supplies `aws.CredentialsProvider` for the
generated clients. Use the same Git revision for the SDK and the provider.
Grant the package `.Clock`, `.Env`, `.Random`, `.Fs` and `.Scheduler`. The
separate [curl package](../transport/package.blood) requires FFI. See the
[consumer manifests](../../tests/install-generated.sh) for grants to the
transitive `aws.sso` and `aws.ssooidc` clients.

Capture a snapshot of the credential environment when creating the scope.
Keep that scope alive across requests so concurrent callers can share
one refresh. For example, in an application that depends on `aws.sts`, the scope can look like this.

```blood
provide { std.sys.Host, aws.curl.Raw, aws.curl.Live, aws.curl.MetadataLive } {
    let config = aws.Config.from_env()?
    let env = aws.credentials.capture_credential_env()
    provide { aws.credentials.CredentialEnv.Fixed(env), aws.credentials.DefaultCredentials } {
        provide {
            aws.curl.SigV4, aws.curl.Signed(aws.curl.Options {}),
            aws.Call.Live(config), aws.sts.Sts.Live,
        } {
            aws.sts.Sts.get_caller_identity(aws.sts.GetCallerIdentityRequest {})?
        }
    }
}
```

The outer transport handles the unsigned Identity Center exchanges. The
inner [libcurl signer](../transport/README.md) resolves credentials from
that outer scope. This keeps a refresh from depending on its own result.

## Credential selection

1. Supply `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY` and, for a temporary
   session, `AWS_SESSION_TOKEN`. `AWS_ACCOUNT_ID` is optional. Incomplete
   keys or an isolated token result in an error. Recreate the scope when
   the environment rotates.
2. If `AWS_WEB_IDENTITY_TOKEN_FILE` is set without environment keys, select
   the explicit [STS web identity provider](../roles/README.md#web-identity).
   The default chain refuses to substitute an instance role.
3. The default chain reads a modern SSO profile, if configured. The selected
   identity stays fixed for this scope. A rejected SSO login or incomplete
   SSO configuration stops resolution.
4. For ECS or Fargate, use a task role. The provider accepts the agent's
   `AWS_CONTAINER_CREDENTIALS_RELATIVE_URI` under `/v2/credentials/`.
   A failed task lookup stops resolution. A standalone
   `AWS_CONTAINER_CREDENTIALS_FULL_URI` is unsupported.
5. EC2 uses the instance profile over IMDSv2. Set
   `AWS_EC2_METADATA_DISABLED=true` to disable this last step.

The [metadata channel](../transport/metadata.blood) constructs its own
link-local requests. Application endpoint overrides cannot redirect
metadata, SSO or OIDC credential exchanges. Use
`aws.CredentialsProvider.Static` instead of this chain for a fixed session.

## IAM Identity Center

Configure a modern session in `~/.aws/config`, for example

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

Sign in outside the SDK with `aws sso login --profile dev`. Set
`AWS_PROFILE=dev`, or leave it unset for the default profile. Set
`AWS_REGION` or `AWS_DEFAULT_REGION` for application requests.
Only the exchanges use `sso_region`. `AWS_CONFIG_FILE` overrides the config
path. The login still lives in `$HOME/.aws/sso/cache`. The SDK does not
run the CLI or start interactive login. Legacy inline SSO profiles,
shared credentials files, `credential_process` and `source_profile` chains
are unsupported.

The [provider](sso.blood) reads the login when role credentials need
refreshing. It calls the generated `GetRoleCredentials` client and, if
needed, renews an expired login using `CreateToken` with a refresh token
and valid registration. A missing registration or rejected grant requires
a new login. A throttled exchange can be retried later.

Keep the cache directory private and writable. SDK processes coordinate
through a sibling `.lock` file, waiting up to one second and rereading the
login. Renewal preserves unknown fields and atomically replaces the file
with mode `0600`. The CLI does not share the lock. The SDK checks for a
changed login before publishing, but a CLI write between this check and
the atomic replacement can still race. Login files are limited to 64 KiB
and configuration files to 1 MiB.

## Refresh policy

The [cache](credentials.blood) starts refreshing five minutes before
expiration, or halfway through the remaining lifetime for shorter sessions.
If a refresh fails, callers can use only an unexpired session from that
same source. A custom `aws.credentials.CredentialSource` also works with
`aws.credentials.CachedCredentials`. Its `load` method must return temporary
credentials with a nonempty session token and an absolute expiration.
