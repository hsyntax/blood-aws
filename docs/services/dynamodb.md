[All services](../../README.md#services) · [Installation](../installation.md)

# DynamoDB

Provide the layers for the operations you use. Each layer needs `aws.Transport`.

| Layer | Service for `needs` | Methods |
| --- | --- | --- |
| `dynamodb.Live()` | `dynamodb.Client` | `get_item`, `put_item` |
| `dynamodb.ExtendedLive()` | `dynamodb.ExtendedClient` | `update_item`, `delete_item`, `query`, `scan`, `batch_write_item`, `transact_get_items`, `transact_write_items` |
| `dynamodb.BatchLive()` | `dynamodb.BatchClient` | `batch_get_item` |
| `dynamodb.TransactionsLive()` | `dynamodb.Transactions` | `write` wraps TransactWriteItems with token management and structured cancellations |

## Read an item

```blood
priv fn read_item() -> dynamodb.GetItemOutput needs { dynamodb.Client } fails { aws.Error } {
    let key: Map<str, dynamodb.AttributeValue> = Map.new()
    key.insert("id", .S("sample"))
    dynamodb.Client.get_item(dynamodb.GetItemInput {
        table_name: "items", key, consistent_read: true,
    })?
}
```

## Pages and batches

Query and Scan fetch one page. Pass `last_evaluated_key` to
`exclusive_start_key` on the next request and keep filters unchanged.
A filtered page can be empty and still have a continuation key. A missing
or empty key ends the scan or query.

BatchGetItem reads up to 100 keys total across tables. Results can arrive
in any order and omit absent items. Include primary keys in projections
when matching rows to requests. BatchWriteItem accepts up to 25 writes.
A successful response may still have work left in `unprocessed_keys` or
`unprocessed_items`.

```blood
priv fn read_batch(keys: Vec<Map<str, dynamodb.AttributeValue>>) -> dynamodb.BatchGetItemOutput
    needs { dynamodb.BatchClient, std.sys.Clock, std.sys.Random } fails { aws.Error } {
    let tables: Map<str, dynamodb.KeysAndAttributes> = Map.new()
    tables.insert("items", dynamodb.KeysAndAttributes { keys: keys.clone(), consistent_read: true })
    dynamodb.batch_get_all(dynamodb.BatchGetItemInput { request_items: tables },
        aws.RetryPolicy { max_attempts: 3 })?
}
```

The optional `batch_get_all` and `batch_write_all` helpers accept one batch
and an `aws.RetryPolicy`. Provide `BatchLive()` for reads or `ExtendedLive()`
for writes, plus Clock and Random. Each helper backs off and retries only
explicitly unprocessed entries. The first call counts toward `max_attempts`.
Transport-level read retries are separate. Inspect remaining work after
budget exhaustion or cancellation during backoff. Errors propagate, so a
failed write call may have applied some updates. Reconcile before retrying.

## Transactional writes

Grant `Clock,Random` for `TransactionsLive()`. The layer uses the supplied
client token or generates one. It retries recognized transient 4xx refusals
up to seven total attempts with identical bytes and token. It propagates
ambiguous transport or 5xx failures without replay.

Handle `dynamodb.Canceled` alongside `aws.Error`. Its `reasons` follow the
input operation order and may include returned items. The lower-level
`transact_write_items` sends one request without this retry policy.

[Attribute values and item types](../../aws/dynamodb/types.blood) ·
[Generated batch types](../../aws/dynamodb/generated/batch_get_item.blood) ·
[Extended types](../../aws/dynamodb/extended_types.blood) ·
[Transactions](../../aws/dynamodb/transactions.blood)
