# DynamoDB

The [generated client](../sdk/aws/dynamodb/service.blood) provides the DynamoDB
operations in the [pinned model](../models/models.lock). The same package adds
[attribute helpers](../sdk/aws/dynamodb/attributes.blood),
[batch retries](../sdk/aws/dynamodb/batches.blood) and
[transaction helpers](../sdk/aws/dynamodb/transactions.blood).

## Migrating a consumer

- Depend on `aws.dynamodb` at `sdk/aws/dynamodb`. Replace `dynamodb.Client` with
  `aws.dynamodb.DynamoDb` and `dynamodb.Live()` with `aws.dynamodb.DynamoDb.Live`.
  Provide it over `aws.Call.Live(config)` with the signer and transport in
  the [SDK guide](../sdk/README.md).
- For transaction helpers provide `aws.dynamodb.TransactionsLive` over the same
  `aws.Call`, with `std.sys.Clock` and `std.sys.Random`. It binds the generated
  client internally.
- Check the [generated types](../sdk/aws/dynamodb/types.blood) for optional
  members. For example, a strong read uses `consistent_read: .Some(true)`.
  Use `aws.dynamodb.error.of(err)` for modeled service errors.
- Use `aws.Pages.new(input)` with the generated [page functions](../sdk/aws/dynamodb/pages.blood)
  in place of `input.next_page(page)`.

## Reads and batches

A composite key must include both key attributes. Use `AttributeValue.n` for
exact decimal text, `n_i64` or `n_u64` for integers, and `b` for raw bytes.
Accessors such as `as_s()` and `as_i64()` return an option.

```blood
priv fn read_items(ids: Vec<str>) -> aws.dynamodb.BatchGetItemOutput
    needs { aws.dynamodb.DynamoDb, std.sys.Clock, std.sys.Random } fails { aws.Error } {
    let keys: Vec<Map<str, aws.dynamodb.AttributeValue>> = []
    for id in ids {
        let key: Map<str, aws.dynamodb.AttributeValue> = []
        key.insert("id", aws.dynamodb.AttributeValue.s(id))
        keys.push(move key)
    }
    let groups: Map<str, aws.dynamodb.KeysAndAttributes> = []
    groups.insert("items", aws.dynamodb.KeysAndAttributes { keys, consistent_read: .Some(true) })
    aws.dynamodb.batch_get_all(aws.dynamodb.BatchGetItemInput { request_items: groups },
        aws.RetryPolicy { max_attempts: 3 })?
}
```

Send one batch at a time, up to 100 keys for `batch_get_all` or 25 writes for
`batch_write_all` across tables. Both helpers retry only work explicitly
reported as unprocessed, with jittered backoff. The first call counts toward
`max_attempts`. Transport retries have their own budget. Inspect
`unprocessed_keys` or `unprocessed_items` for remaining work when attempts
run out or a task is canceled during backoff. Match returned items by key
because results can arrive out of order. A lost response can leave writes
applied. Reconcile their outcome before submitting more writes.

## Transactional writes

```blood
priv fn store_item(row: Map<str, aws.dynamodb.AttributeValue>, token: str)
    needs { aws.dynamodb.Transactions } fails { aws.Error, aws.dynamodb.Canceled } {
    let write = aws.dynamodb.TransactWriteItem {
        put: .Some(aws.dynamodb.Put { table_name: "items", item: row.clone() }),
    }
    let _ = aws.dynamodb.Transactions.write(aws.dynamodb.TransactWriteItemsInput {
        transact_items: [write], client_request_token: .Some(token.clone()),
    })?
}
```

Use a fresh token per logical transaction. The helper generates a token if
omitted. It preserves the token and payload for up to seven attempts on
recognized 4xx conflicts and throttling. It propagates transport failures
and 5xx responses without replay. The lower-level
`aws.dynamodb.DynamoDb.transact_write_items` sends once.

On `aws.dynamodb.Canceled`, reason `i` corresponds to input action `i`.
Each reason can include a code, message and returned item. A cancellation
without one reason per action is a serialization error. Treat returned
items as potentially sensitive.

## Server time

`aws.dynamodb.Transactions.server_time_ms(table_name, key)?` calls GetItem
with a projection of one key field. The item may be absent. It reads a
fresh HTTP Date and returns Unix milliseconds at whole-second precision.
A missing or invalid date, nonpositive timestamp or elapsed time exceeding
60 seconds including retries produces a serialization error.
