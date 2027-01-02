# Refreshing STS credentials

Use `aws.roles` with the generated `aws.sts` client and
[`aws.credentials`](../providers/README.md). The [clean consumer test](../../tests/install-generated.sh)
shows the Git paths, capability grants and a scripted STS exchange.

## AssumeRole

Bind STS to the base signer before you install the role provider. That keeps a
refresh from trying to obtain credentials from itself. Use a trusted regional
endpoint for the exchange. An application can configure its own endpoints
inside the second scope.

```blood
provide { std.sys.Host, aws.curl.Raw, aws.curl.Live, aws.curl.MetadataLive } {
    let base = aws.Config { region_name: "us-west-2" }
    let env = aws.credentials.capture_credential_env()
    let role = aws.sts.AssumeRoleRequest {
        role_arn: "arn:aws:iam::123456789012:role/Example",
        role_session_name: "worker",
    }
    provide { aws.credentials.CredentialEnv.Fixed(env), aws.credentials.DefaultCredentials } {
        provide {
            aws.curl.SigV4, aws.curl.Signed(aws.curl.Options {}),
            aws.Call.Live(base), aws.sts.Sts.Live, aws.roles.AssumeRole(role),
        } {
            provide { aws.credentials.CachedCredentials } {
                provide {
                    aws.curl.SigV4, aws.curl.Signed(aws.curl.Options {}),
                    aws.Call.Live(base), aws.lambda.Lambda.Live,
                } {
                    aws.lambda.Lambda.list_functions(aws.lambda.ListFunctionsRequest {})?
                }
            }
        }
    }
}
```

Reuse the inner scope while making requests. Concurrent refreshes share a
single result. A failed refresh can use the previous credentials only until
they expire. A fixed MFA code cannot be reused on renewal. For a one-time
exchange call `aws.sts.Sts.assume_role` directly.

## Web identity

Read `aws.roles.web_identity_from_env()?` inside the host scope. It requires
`AWS_ROLE_ARN` and `AWS_WEB_IDENTITY_TOKEN_FILE`. The optional
`AWS_ROLE_SESSION_NAME` defaults to `blood-aws`. Replace
`aws.roles.AssumeRole(role)` with `aws.roles.WebIdentity(config)`. The
generated STS operation is unsigned. The source opens the token file again
on every exchange so rotated projected tokens take effect automatically.

For an application-managed token, supply `aws.roles.TokenSource` and
`aws.roles.WebIdentityWithTokenSource` with an empty token path. Both
sources redact upstream failures. Never put a bearer token in a log or
command line. The [rotation model](rotation_model_tests.blood) tests missing,
expired, rejected and rotated credentials.
