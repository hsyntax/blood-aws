[All services](../../README.md#services) · [Installation](../installation.md)

# Secrets Manager (checkout)

Provide `secretsmanager.Live()` over `aws.Transport` and `std.sys.Random`.
Grant the `secretsmanager` dependency `caps: [.Random]`. Use
`std.sys.Random.Fixed` only in tests with synthetic data.

## Create and retrieve a text secret

```blood
priv fn store(name: str, value: str) -> str needs { secretsmanager.Client } fails { aws.Error } {
    let created = secretsmanager.Client.create_secret(secretsmanager.CreateSecretInput {
        name: name.clone(), secret_string: value.clone(),
    })?
    created.arn
}

priv fn retrieve(id: str) -> str needs { secretsmanager.Client } fails { aws.Error } {
    let current = secretsmanager.Client.get_secret_value(secretsmanager.GetSecretValueInput {
        secret_id: id.clone(),
    })?
    current.secret_string
}
```

Creation returns `arn`, `name` and `version_id`. The client accepts names of
1–256 characters, the range shared by the request and response models.
It rejects longer names before sending the request.

The client generates a UUID for the version token before dispatch. It checks
that the returned name matches the requested name and that `version_id`
matches the token. A mismatch returns `InvalidResponse` even though the
write may have succeeded. For an intentional retry of the same
logical create, supply the same `client_request_token: .Some(token)` and
identical secret contents on both calls. The token must contain 32–64
characters. Reads require `arn`, `version_id` and `secret_string`. Binary
secrets are outside this projection.

For concurrent first use, match `GetSecretValueError.classify(err)` against
`.Some(.ResourceNotFoundException)` before attempting creation. If
`CreateSecretError.classify(err)` returns `.Some(.ResourceExistsException)`,
read the stored value again and discard the competing local value. The
[client tests](../../aws/secretsmanager/client_tests.blood) exercise this race.

## Delete a secret

`secretsmanager.Client.delete_secret` takes a `DeleteSecretInput` with a
`secret_id` and an explicit `force_delete_without_recovery` boolean.
Set it to `false` for the service's default recovery window.
Setting it to `true` requests irreversible deletion.

Only reads permit automatic replay. The SDK redacts service messages and
omits `Show` on secret inputs and outputs. A service error code that appears
in the submitted secret text becomes `Unknown`. Treat recorded mock requests and
any application logs containing request bodies as sensitive.
