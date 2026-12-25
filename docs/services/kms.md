[All services](../../README.md#services) · [Installation](../installation.md)

# KMS (checkout)

Provide `kms.Live()` over `aws.Transport`. `GenerateMac` accepts a key ID
or alias, a byte message and a typed MAC algorithm.

```blood
priv fn authenticate(key: str, message: Vec<u8>) -> Vec<u8> needs { kms.Client } fails { aws.Error } {
    let result = kms.Client.generate_mac(kms.GenerateMacInput {
        key_id: key.clone(), message: message.clone(), mac_algorithm: .HMAC_SHA_256,
    })?
    result.mac
}
```

Pass 1–4,096 raw message bytes. The SDK performs base64 encoding and
decoding on the wire. It requires a returned `key_id`, the requested
`mac_algorithm` and the expected MAC length. For `.HMAC_SHA_256` that
length is 32 bytes. The pinned model also supports `.HMAC_SHA_224`,
`.HMAC_SHA_384` and `.HMAC_SHA_512`.

The transport never automatically replays `GenerateMac`. Use
`kms.GenerateMacError.classify(err)` to handle modeled service errors such
as `.Some(.DisabledException)`. The SDK suppresses service messages that
could echo the submitted message. A service error code that occurs in the
base64-encoded message becomes `Unknown`. Keep request and response bodies
out of application logs.
