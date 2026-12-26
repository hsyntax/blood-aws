[All services](../../README.md#services) · [Installation](../installation.md)

# DynamoDB

Provide `dynamodb.Live()` over `aws.Transport` for all 15 operations.

| Layer | Service for `needs` | Methods |
| --- | --- | --- |
| `dynamodb.Live()` | [`dynamodb.Client`](../../aws/dynamodb/generated/client.blood) | `create_table`, `describe_table`, `list_tables`, `list_tags_of_resource`, `delete_table`, `get_item`, `put_item`, `update_item`, `delete_item`, `query`, `scan`, `batch_get_item`, `batch_write_item`, `transact_get_items`, `transact_write_items` |
| `dynamodb.TransactionsLive()` | `dynamodb.Transactions` | `write` wraps TransactWriteItems with token management and structured cancellations. `server_time_ms` reads DynamoDB's clock. |

## Tables and tags

Create a standalone on-demand table with a string partition key. This call
returns the service's creation response. It does not wait for the table to
become active.

```blood
priv fn create_items() -> dynamodb.CreateTableOutput needs { dynamodb.Client } fails { aws.Error } {
    dynamodb.Client.create_table(dynamodb.CreateTableInput {
        table_name: "items", billing_mode: .Some(.PAY_PER_REQUEST),
        attribute_definitions: [dynamodb.AttributeDefinitionInput { attribute_name: "id", attribute_type: .S }],
        key_schema: [dynamodb.KeySchemaElementInput { attribute_name: "id", key_type: .HASH }],
        tags: [dynamodb.Tag { key: "stage", value: "dev" }],
        deletion_protection_enabled: .Some(true),
    })?
}
```

Add a second definition and a `.RANGE` key for a composite primary key.
For provisioned billing, omit `billing_mode` or set `.Some(.PROVISIONED)`
and supply `provisioned_throughput` with positive read and write capacity
units. The create projection excludes secondary indexes, streams, encryption
settings and global tables.

DescribeTable returns `table`. CreateTable and DeleteTable return
`table_description`. These optional [table descriptions](../../aws/dynamodb/generated/table_types.blood)
include identity, status, primary key schema, billing, throughput, item count,
size and deletion protection when present. Output enums preserve unfamiliar
values as `.Unknown(str)`. DescribeTable can return
`DescribeTableError.ResourceNotFoundException` while a new table propagates.
Only the three reads are eligible for automatic retries. Reconcile an
ambiguous create or delete before submitting another write.

ListTables accepts an optional `limit` from 1 to 100. ListTagsOfResource
takes the resource ARN. Both fetch one page. Call `input.next_page(page)?`
to preserve the limit or ARN and advance the table name or opaque tag token.
Missing or empty cursors end enumeration. An immediately repeated cursor
fails with `aws.Error.InvalidResponse`.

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

## Server time

With `TransactionsLive()`, call `dynamodb.Transactions.server_time_ms(table_name, key)?`
to read Unix milliseconds with whole-second precision. Each call sends a
retryable GetItem with the full primary key and projects one key attribute.
The item may be absent. The helper reads the response's `Date` header without
caching it. A missing or invalid GMT date (IMF-fixdate), a timestamp at or
before the Unix epoch, or a request taking more than 60 seconds including
retries returns `aws.Error.InvalidResponse`. GetItem errors propagate.

## Pages and batches

Query and Scan fetch one page. Use `input.next_page(page)?` to forward
`last_evaluated_key` as `exclusive_start_key` while preserving all filters.
A filtered page can be empty and still have a continuation key. A missing
or empty key ends the scan or query.

BatchGetItem reads up to 100 keys total across tables. Results can arrive
in any order and omit absent items. Include primary keys in projections
when matching rows to requests. BatchWriteItem accepts up to 25 writes.
A successful response may still have work left in `unprocessed_keys` or
`unprocessed_items`.

```blood
priv fn read_batch(keys: Vec<Map<str, dynamodb.AttributeValue>>) -> dynamodb.BatchGetItemOutput
    needs { dynamodb.Client, std.sys.Clock, std.sys.Random } fails { aws.Error } {
    let tables: Map<str, dynamodb.KeysAndAttributes> = Map.new()
    tables.insert("items", dynamodb.KeysAndAttributes { keys: keys.clone(), consistent_read: true })
    dynamodb.batch_get_all(dynamodb.BatchGetItemInput { request_items: tables },
        aws.RetryPolicy { max_attempts: 3 })?
}
```

The optional `batch_get_all` and `batch_write_all` helpers accept one batch
and an `aws.RetryPolicy`. Provide `dynamodb.Live()`, Clock and Random. Each helper backs off and retries only
explicitly unprocessed entries. The first call counts toward `max_attempts`.
Transport-level read retries are separate. Inspect remaining work after
budget exhaustion or cancellation during backoff. Errors propagate, so a
failed write call may have applied some updates. Reconcile before retrying.

## Transactional reads

TransactGetItems returns one response per requested key, in request order.
A missing item keeps its slot with `item: .None`. The client returns
`aws.Error.InvalidResponse` if the response array is missing or its length
differs from the number of requests.

## Write conditions

For PutItem, UpdateItem, DeleteItem and their transactional equivalents,
omit `condition_expression` or pass `.None` for an unconditional write.
An empty or whitespace-only condition fails with `aws.Error.Config` before
the client sends the request. A transaction's ConditionCheck always requires
a nonblank expression.

## Blank options

Index names and key, filter, projection and update expressions follow the
same rule. `.None` omits the option. An empty or whitespace-only value
fails with `aws.Error.Config` before the client sends the request. Dropping
a blank index or filter would read the whole base table.

## Transactional writes

Grant `Clock,Random` for `TransactionsLive()`. The layer uses the supplied
client token or generates one. It retries recognized transient 4xx refusals
up to seven total attempts with identical bytes and token. It propagates
ambiguous transport or 5xx failures without replay.

Handle `dynamodb.Canceled` alongside `aws.Error`. Its `reasons` follow the
input operation order and may include returned items. The lower-level
`transact_write_items` sends one request without this retry policy.

[Attribute values and enums](../../aws/dynamodb/types.blood) ·
[Generated operation types and codecs](../../aws/dynamodb/generated) ·
[Extended types](../../aws/dynamodb/extended_types.blood) ·
[Transactions](../../aws/dynamodb/transactions.blood)
