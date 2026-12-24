[All services](../../README.md#services) · [Credentials](../credentials.md)

# AWS Security Token Service

`sts.Live()` provides `sts.Client` over any `aws.Transport`. The generated
[GetCallerIdentity](../../aws/sts/generated/get_caller_identity.blood)
operation returns the caller's account ID, ARN and user ID. It uses the
regional STS endpoint and AWS Query protocol.

The [generated decoders](../codegen.md#generated-xml-response-decoders)
accept the modeled STS namespace with any bound prefix or a default
namespace. They also accept namespace-free responses for compatible
endpoints and mocks. A field must be a direct child in the root namespace.
Missing required fields, duplicate scalar fields and malformed successful
responses raise `aws.Error.InvalidResponse`.

```blood
priv fn account() -> str needs { sts.Client } fails { aws.Error } {
    let caller = sts.Client.get_caller_identity(sts.GetCallerIdentityInput {})?
    caller.account
}
```

The [shared example](../../examples/common/sample.blood) exercises this call
with the mock and both loopback transports. Treat identity fields as private
in logs.

## Temporary credentials (checkout)

The [AssumeRole](../../aws/sts/generated/assume_role.blood) and
[AssumeRoleWithWebIdentity](../../aws/sts/generated/assume_role_with_web_identity.blood)
operations each issue one request. Use them directly when your application
owns the session lifetime or supplies a one-time MFA code. For automatic
renewal, use [the role provider layers](../credentials.md#refreshing-sts-roles).

```blood
priv fn session(role: str) -> sts.Credentials needs { sts.Client } fails { aws.Error } {
    let reply = sts.Client.assume_role(sts.AssumeRoleInput {
        role_arn: role, role_session_name: "worker", duration_seconds: .Some(900),
    })?
    move reply.credentials
}
```

Both inputs take a role ARN, session name, optional duration in seconds
(900–43,200) and optional inline session policy. The role's configured
maximum and [AWS role chaining limits](https://docs.aws.amazon.com/STS/latest/APIReference/API_AssumeRole.html)
can further restrict the duration.

| Operation | Authentication | Other inputs |
| --- | --- | --- |
| `assume_role` | SigV4 with the current provider | Optional `external_id`, `source_identity` and `mfa` |
| `assume_role_with_web_identity` | [Web token in the POST body](https://docs.aws.amazon.com/STS/latest/APIReference/API_AssumeRoleWithWebIdentity.html), no AWS key lookup or SigV4 | Required `web_identity_token` and optional `provider_id` |

For a one-time MFA challenge, set
`mfa: .Some(sts.Mfa { serial_number: device, token_code: code })` on
`sts.AssumeRoleInput`. This replaces the two independent optional fields.
Both fields are required within `sts.Mfa`. Keep the six-digit code as a
string to preserve leading zeros. Refreshing providers reject fixed MFA codes.

Both return `credentials` with `access_key_id`, `secret_access_key`,
`session_token` and absolute `expiration` as a `std.time.Timestamp`.
The response may include `assumed_role_user` and `source_identity`. Web
identity also exposes optional subject, provider and audience fields.
The current projection omits managed policy ARN lists, session tags,
transitive tag keys and provided contexts.

Use `sts.AssumeRoleError.classify(err)` or
`sts.AssumeRoleWithWebIdentityError.classify(err)` for direct service errors.
The SDK keeps the HTTP status and error code and replaces the message to
avoid echoing sensitive inputs. Treat the entire request and response body
as secret, including when using a recording mock.
