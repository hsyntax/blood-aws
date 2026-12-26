[All services](../../README.md#services) · [Installation](../installation.md)

# Secrets Manager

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

## Inspect and update versions

`describe_secret` takes a name or ARN. It returns `arn`, `name` and a
`version_ids_to_stages` map from version ID to staging labels. An omitted
map decodes as empty. Optional fields include `description`, `kms_key_id`,
`rotation_enabled`, `created_date`, `last_changed_date` and `deleted_date`.
Dates are `std.time.Timestamp` values. Check `deleted_date` before updating a
secret that might be scheduled for deletion.

```blood
priv fn update(arn: str, value: str, token: str) -> str needs { secretsmanager.Client } fails { aws.Error } {
    let saved = secretsmanager.Client.put_secret_value(secretsmanager.PutSecretValueInput {
        secret_id: arn.clone(), secret_string: value.clone(),
        client_request_token: .Some(token.clone()), version_stages: .Some(["AWSCURRENT"]),
    })?
    saved.version_id
}

priv fn pinned(arn: str, version: str) -> str needs { secretsmanager.Client } fails { aws.Error } {
    let read = secretsmanager.Client.get_secret_value(secretsmanager.GetSecretValueInput {
        secret_id: arn.clone(), version_id: .Some(version.clone()), version_stage: .Some("AWSCURRENT"),
    })?
    read.secret_string
}
```

Omit both selectors to read the current version. Specify either selector
alone or both for a single version. The SDK checks the returned ID and
label against any supplied selectors. Reads also expose optional `name` and
`created_date`. Both reads and writes return `version_stages` as a list,
empty when omitted by the service.

`put_secret_value` creates a text version. Omit `version_stages` to let
Secrets Manager move `AWSCURRENT` and mark the old version `AWSPREVIOUS`.
An explicit list must contain 1–20 distinct labels of 1–256 characters.
The SDK checks that the response includes those labels and echoes the
version token. As with creation, the default token is a generated UUID.
To reconcile a lost response, supply a fresh 32–64 character token for
each new version and retain it for a pinned read. Reuse that token only
with the same contents. Neither write retries automatically. A successful
write can precede an `InvalidResponse` or transport error.

## Delete a secret

`secretsmanager.Client.delete_secret` takes a `DeleteSecretInput` with a
`secret_id` and an explicit `force_delete_without_recovery` boolean.
Set it to `false` for the service's default recovery window.
Setting it to `true` requests irreversible deletion.

Only reads permit automatic replay. The SDK redacts service messages and
omits `Show` on secret inputs and outputs. A service error code that appears
in the submitted secret text becomes `Unknown`. Treat recorded mock requests and
any application logs containing request bodies as sensitive.
