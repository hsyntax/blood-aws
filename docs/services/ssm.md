[All services](../../README.md#services) · [Installation](../installation.md)

# Systems Manager Parameter Store

Provide `ssm.Live()` over `aws.Transport`. The [generated client](../../aws/ssm/generated/client.blood)
uses AWS JSON 1.1 and the live transport signs requests for the regional
`ssm` endpoint. The service package needs no extra capabilities.

## Read a parameter

```blood
priv fn read_config() -> ssm.Parameter needs { ssm.Client } fails { aws.Error } {
    let out = ssm.Client.get_parameter(ssm.GetParameterInput {
        name: "/demo/config:stable", with_decryption: .Some(true),
    })?
    out.parameter
}
```

Pass the full name, ARN or selector such as `/demo/config:7`. The client
forwards the string intact. Set `with_decryption` to `.Some(true)` to request
plaintext for a SecureString. The default `.None` omits the field and
`.Some(false)` sends an explicit false. A successful read requires a name,
type, nonempty value and positive version. The returned `selector` and
`arn` are optional. StringList values remain comma-separated strings.

## Read a batch

```blood
let batch = ssm.Client.get_parameters(ssm.GetParametersInput {
    names: ["/demo/config", "/demo/port"], with_decryption: .Some(true),
})?
```

Supply 1–10 names, each 1–2,048 Unicode characters. Inspect both
`batch.parameters` and `batch.invalid_parameters`. A successful call may
report only invalid names. Match records by name and selector, since the
service can return them in a different order than the request. Either
array may be omitted when empty. An empty result, excess entries or a
malformed item fails the whole call.

## Write a parameter

```blood
priv fn create_config(value: str) -> u64 needs { ssm.Client } fails { aws.Error } {
    let out = ssm.Client.put_parameter(ssm.PutParameterInput {
        name: "/demo/config", value: value.clone(), parameter_type: .SecureString,
        key_id: .Some("alias/demo"), overwrite: .Some(false),
    })?
    out.version
}
```

Always choose `.String`, `.StringList` or `.SecureString` explicitly. Only
SecureString accepts a KMS key ID or alias. Omit `key_id` for the service
default. Set `overwrite: .Some(true)` to replace a value. The output
includes the new version and optional tier. Tags, policies, data types
and tier selection are outside this projection.

Both reads can retry. The transport sends `PutParameter` once because
overwriting can create a new version even for the same value. Reconcile
an ambiguous write before trying again. Classify service errors with
`ssm.GetParameterError.classify(err)`, `ssm.GetParametersError.classify(err)`
or `ssm.PutParameterError.classify(err)`. These distinguish modeled errors
such as `.ParameterNotFound` and `.ParameterAlreadyExists` from `.Other(code)`.

Treat all values as sensitive. The shared JSON transport clears its body
buffers, suppresses service messages and replaces error codes found in the
submitted value with `Unknown`. Caller-owned strings, parsed data, mock
recordings and transport copies can still contain plaintext. Keep them
out of logs. The [offline fixtures](../../aws/interop/fixtures/ssm_protocol_vectors.json)
use only synthetic values.
