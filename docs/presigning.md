[S3 operations](services/s3.md) · [Credentials](credentials.md)

# Presigned S3 URLs

> [!WARNING]
> `s3.NativePresigner` explicitly uses Blood's experimental, unaudited native
> cryptography, even in an application using curl for AWS requests. Use
> disposable test credentials. Never log URLs or put them in diagnostics.

The presigner produces a URL for one GET or PUT without sending an S3
request. It needs a clock and a credential provider. Resolving temporary
credentials may involve a metadata request. Backend selection alone never
enables presigning.

Provide `s3.NativePresigner(cfg)` at the composition root. This offline
example uses a fixed clock and synthetic credentials.

```blood
test "presign a versioned download and an upload" {
    let cfg = aws.Config { r#region: "us-west-2" }
    let creds = aws.Credentials { access_key: "TEST", secret_key: "example" }
    provide { std.sys.Clock.Fixed, aws.runtime.StaticCredentials(creds), s3.NativePresigner(cfg) } {
        let read_url = s3.Presigner.get_object(s3.PresignGetObjectInput {
            bucket: "example-bucket", key: "reports/a + b.csv",
            version_id: .Some("version-1"), expires_seconds: 300,
        })?
        let write_url = s3.Presigner.put_object(s3.PresignPutObjectInput {
            bucket: "example-bucket", key: "incoming/file", expires_seconds: 60,
        })?
        assert read_url.contains("versionId=version-1")
        assert write_url.contains("X-Amz-Expires=60")
    }
}
```

For a test account, use the wall clock from `std.sys.Host` and a provider
with access to the selected bucket and key. Pass raw keys and version IDs.
The signer applies URI encoding once, preserves repeated slashes, uses
path-style addressing and includes the session token when present.

The default lifetime is 900 seconds. The accepted range is 1–604800
seconds. [Temporary credentials can expire earlier](https://docs.aws.amazon.com/AmazonS3/latest/userguide/using-presigned-url.html).
Treat URLs as bearer credentials. Send them only to authorized recipients
and preserve the exact path, query and HTTP method. Only the host is signed.
For PUT the URL permits the holder to choose the body and can be reused to
overwrite the key until it expires.
