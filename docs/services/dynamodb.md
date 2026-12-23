[All services](../../README.md#services) · [Installation](../installation.md)

# DynamoDB

Provide the layers for the operations you use. Each layer needs `aws.Transport`.

| Layer | Service for `needs` | Methods |
| --- | --- | --- |
| `dynamodb.Live()` | `dynamodb.Client` | `get_item`, `put_item` |
| `dynamodb.ExtendedLive()` | `dynamodb.ExtendedClient` | `update_item`, `delete_item`, `query`, `scan`, `batch_write_item`, `transact_get_items`, `transact_write_items` |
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

Inspect `unprocessed_items` after BatchWriteItem, even on success.

## Transactional writes

Grant `Clock,Random` for `TransactionsLive()`. The layer uses the supplied
client token or generates one. It retries recognized transient 4xx refusals
up to seven total attempts with identical bytes and token. It propagates
ambiguous transport or 5xx failures without replay.

Handle `dynamodb.Canceled` alongside `aws.Error`. Its `reasons` follow the
input operation order and may include returned items. The lower-level
`transact_write_items` sends one request without this retry policy.

[Attribute values and item types](../../aws/dynamodb/types.blood) ·
[Extended types](../../aws/dynamodb/extended_types.blood) ·
[Transactions](../../aws/dynamodb/transactions.blood)
