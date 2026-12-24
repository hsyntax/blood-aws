[All services](../../README.md#services) · [Credentials](../credentials.md)

# AWS Security Token Service

`sts.Live()` provides `sts.Client` over any `aws.Transport`. The generated
[GetCallerIdentity](../../aws/sts/generated/get_caller_identity.blood)
operation returns the caller's account ID, ARN and user ID. It uses the
regional STS endpoint and AWS Query protocol.

```blood
priv fn account() -> str needs { sts.Client } fails { aws.Error } {
    let caller = sts.Client.get_caller_identity(sts.GetCallerIdentityInput {})?
    caller.account
}
```

The [shared example](../../examples/common/sample.blood) exercises this call
with the mock and both loopback transports. Treat identity fields as private
in logs. AssumeRole and web identity federation are outside this projection.
