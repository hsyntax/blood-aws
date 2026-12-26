[Verification](../audit/guizmaii/README.md)

# Disposable AWS integration checks

**This test writes to AWS and can incur charges.** Use a dedicated test
account, a short-lived role and an isolated namespace. Budget for S3 requests
and storage and on-demand DynamoDB reads, writes and storage. Resources left
behind after a failure can keep accruing charges. For read-only checks across
EC2, Lambda and STS, use [the inventory checks](../audit/guizmaii/README.md#live-aws).

## Run

For a deployment with a restricted role and a reserved storage namespace,
use the [Terraform setup and role launcher](../infra/warptech/README.md).
The generic instructions below assume a dedicated test account.

1. Follow the [verification setup](../audit/guizmaii/README.md) for Blood and libcurl.
   Use Python 3 on Linux and an AWS CLI v2 release that supports
   [Tags in CreateBucketConfiguration](https://docs.aws.amazon.com/cli/latest/reference/s3api/create-bucket.html).
2. Build the curl probe with `make integration-build`. This step needs no credentials.
3. In the test environment, export `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`
   and `AWS_SESSION_TOKEN` for the same temporary session. Leave at least
   15 minutes on the session for provisioning and cleanup. The launcher
   ignores profiles, endpoint overrides and metadata providers. It passes
   credentials through the child environment and suppresses child output.
4. Substitute your expected test account ID below. Use a commercial AWS
   region other than `us-east-1`. S3 can [reset an existing bucket's ACL
   and report success there](https://docs.aws.amazon.com/AmazonS3/latest/API/API_CreateBucket.html).

```sh
python3 tests/conformance/integration.py --region us-west-2 --account-id 123456789012 \
  --create-disposable-resources
```

Each invocation creates fresh resources.
No Make or CI target runs the launcher.

## Scope and permissions

Reserve `blood-aws-it-*` bucket and table names for the harness. Scope
the role to that prefix and its object ARNs in the test account and region.
Prevent other principals and automation from writing, tagging, replacing
or configuring these resources. A tag read and a resource delete are
separate requests. Concurrent changes between them cannot be ruled out.

| Scope | Actions |
| --- | --- |
| Identity check | Blood calls STS GetCallerIdentity and checks the expected account before any provisioning. [No permission is required](https://docs.aws.amazon.com/STS/latest/APIReference/API_GetCallerIdentity.html). |
| S3 bucket | `s3:CreateBucket`, `s3:TagResource`, `s3:GetBucketTagging`, `s3:ListBucket`, `s3:DeleteBucket` |
| S3 object | `s3:PutObject`, `s3:GetObject`, `s3:DeleteObject` |
| DynamoDB table | `dynamodb:CreateTable`, `dynamodb:TagResource`, `dynamodb:DescribeTable`, `dynamodb:ListTagsOfResource`, `dynamodb:DeleteTable` |
| DynamoDB item | `dynamodb:PutItem`, `dynamodb:GetItem`, `dynamodb:DeleteItem` |

The CLI manages the resources. The Blood SDK performs these checks.

- S3 conditionally writes one 32-byte object, pins a range read to the
  upload ETag and verifies the returned bytes and range. A prefix-scoped
  ListObjectsV2 call checks the key, size, ETag, modification timestamp,
  key count and truncation flag against the upload. Cleanup reads the full
  body, checks ownership and deletes only the matching unversioned object.
  The generated DeleteObject request binds `If-Match` and the expected
  bucket owner to the verified object. A final GET
  must report `NoSuchKey`, which requires `s3:ListBucket` to distinguish
  absence from access denial.
- DynamoDB conditionally inserts a row with a string partition key and a
  binary attribute. A duplicate insert must fail with
  `ConditionalCheckFailedException`. Strong reads verify the row and its
  subsequent absence. The delete must return the original attributes.

## Cleanup and recovery

The launcher prints the generated name shared by the bucket and table.
Both creates include an independent random `BloodAwsRun` tag. Cleanup is
registered **before** each request so a lost response still leads to an
ownership check. The launcher requires the exact tag set, expected bucket
owner and table ARN, plus the original table ID when returned. It checks
again before deletion. It never empties a bucket recursively. Table deletion
removes the entire disposable table, including any unfinished test item.

SIGINT, SIGTERM and SIGHUP stop new work after the in-flight command.
Cleanup attempts both resources independently and exits nonzero on failure
or cancellation. Each CLI call has a 15-second limit, each SDK phase 60
seconds and the table deletion waiter 90 seconds. Each table readiness check
starts at most 15 polls within 60 seconds, allowing the last poll to finish.
An expired session, unavailable API, late create, forced kill or changed
ownership can leave resources behind.

On failure, inspect **only** the printed name in the expected account and
region. Compare the creation events, the run tag reported on cleanup failure
and the table ID when available. After a hard kill, recover the tag from the
create events. If ownership is uncertain, leave the resources for the
account administrator. For a confirmed run, verify the object key and body
both equal the 32-hex name suffix, remove only that object, then remove the
empty bucket and disposable table. Confirm table deletion. Never delete
resources by prefix alone.

## Offline coverage

`make conformance-check` runs [launcher simulations](../tests/conformance/test_integration.py).
These intercept child processes and inject cancellation or a timeout at
each command in a successful run. Use `make conformance-build` to compile
the [probes](../sdk/live/) and the Go oracle before a live run.

`blood test sdk/live` runs the generated clients with scripted HTTP replies.
The [cleanup model](../sdk/live/disposable_tests.blood) exercises 13 complete
histories, including a partial GET, repeated ETags, replacement, a lost
response and a successful delete followed by a failed confirmation.
The model checks the sequence of HTTP methods and the conditional header
on every attempted delete.
