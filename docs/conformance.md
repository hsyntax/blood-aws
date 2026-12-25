[Verification](verification.md)

# AWS conformance scenarios

The [registry](../tests/conformance.json) assigns every operation selected in
[models.lock](../models/models.lock) to a scenario. A registration means
there is a probe. Only a live report records which calls worked with a given
backend, region and set of fixtures.

## Beta 1 coverage

During preparation of v0.3.0-beta.1, curl passed live checks for 10 of
79 operations in `us-west-1` with a restricted role. We verified cleanup of
the disposable bucket and table. These checks exercised specific requests
and responses. They do not cover every input or AWS region.

| Service | Operations verified against AWS |
| --- | --- |
| STS | GetCallerIdentity |
| Lambda | ListFunctions |
| EC2 | DescribeInstances |
| S3 | PutObject, GetObject, ListObjectsV2 |
| DynamoDB | PutItem, GetItem, DeleteItem, Scan |

The other 69 operations have no live result from this run. They include all
Secrets Manager, KMS and SES operations, role exchanges, EC2 writes and
multipart uploads. The native backend remains experimental.

## Offline checks

```sh
make conformance-check
BLOOD_REMOTE=always make conformance-build
(cd aws/interop && go test -mod=readonly ./cmd/live)
```

The first command validates the registry and exercises the launcher with
simulated failures. The build compiles both Blood backends and the AWS SDK
for Go v2 reference client. Use the Go version in [go.mod](../aws/interop/go.mod).
CI also runs the Blood mock tests. These steps need no AWS credentials.
Build trusted source before resolving credentials or exporting private fixtures.
Rebuild after changing the probes.

## Restricted Warp Tech run

Use the [Terraform deployment and CLI profile](../infra/warptech/README.md).
The launcher resolves a temporary session from `blood-aws-test`, checks the
exact account, role and session name, and uses curl in `us-west-1`. It reads
the reserved namespace from the local deployment file.

```sh
python3 tests/conformance.py --live --warptech
```

This checks STS GetCallerIdentity, EC2 DescribeInstances and Lambda
ListFunctions. Blood and Go read the same inventory independently, sorting
stable fields and comparing SHA-256 digests. The limit is 20 pages per
service with five requested results per page. A larger inventory or a change
between reads can fail the comparison.

The following **billable write test** creates one tagged bucket and one
on-demand table, exercises S3 and DynamoDB, and attempts cleanup even if
a probe fails. It includes a conditional-write rejection and a consistent
empty-table scan. Go separately reads the uploaded object and checks that
the deleted DynamoDB item is absent.

```sh
python3 tests/conformance.py --live --warptech --scenario storage --allow-writes
```

These are the only scenarios supported by the restricted deployment.
Do not switch to the provisioning profile to bypass a denial.

## Other scenarios in an isolated AWS test account

Run one scenario and region at a time with a dedicated role and a short-lived
session. Use AWS CLI v2 with `configure export-credentials` and support for
bucket tags at creation. Allow enough session time for cleanup. For example,

```sh
python3 tests/conformance.py --live --profile sdk-sandbox --region us-west-2 \
  --account-id 123456789012 --role SdkSandbox --scenario lambda
```

The role must be able to perform the named operations and any setup,
verification and cleanup calls. Scope permissions to disposable fixtures.
Each run first compares STS identity. Ambient credentials, metadata and
endpoint overrides are excluded from the probes. To test another region,
select that region and its own fixtures on a new invocation. Only use
`--experimental-native` with disposable credentials in an isolated account.
This opts into pre-alpha native TLS.

The registry lists fixture names after the scenario name. Prefix each with
`SDK_FIXTURE_` in the local environment. For example, GetAlias needs
`SDK_FIXTURE_LAMBDA_FUNCTION` and `SDK_FIXTURE_LAMBDA_ALIAS`. Supply tokens
through a private environment, never as command arguments. Missing fixtures
skip the corresponding checks. An invocation with no runnable checks fails.

| Scenario | What runs | Requires `--allow-writes` |
| --- | --- | --- |
| `inventory` | The three comparisons above | No |
| `lambda` | Individual list and fixture reads, with Invoke limited to DryRun. Supply unqualified function, layer and capacity provider names. | No |
| `assume-role`, `web-identity` | Check a 900-second session for a same-account, pathless `blood-aws-it-*` role. Web identity also needs a token. | No |
| `kms` | Generate a MAC using a regional HMAC_256 test key and verify it with Go VerifyMac. | No |
| `storage` | [Disposable S3 and DynamoDB checks](integration.md) plus Scan and Go verification | Yes |
| `storage-extended` | Includes storage, object versions, copy, multipart completion and abort, deletion of absent keys, batch requests, updates, queries and transactions. | Yes |
| `secretsmanager` | Create a synthetic secret and force-delete it without recovery after matching ARN, version and value. | Yes |
| `ses` | Send one test message from a verified sender to `success@simulator.amazonses.com`. | Yes |
| `ingress` | Create an unattached security group in a tagged non-default VPC. Test TCP 65535 from `192.0.2.1/32`, duplicate rejection, description update, revocation and group deletion. | Yes |
| `instances` | Launch one instance from a pinned template in a tagged test subnet. Resolve it by random client token, verify ownership, terminate it and wait. | Yes |

Storage requires an exclusive namespace outside `us-east-1`. Add
`dynamodb:Scan` to the [basic permissions](integration.md#scope-and-permissions).
Extended storage also needs version and multipart listing, part listing and
abort, plus DynamoDB batch read/write, update and query permissions.

For EC2, tag the test VPC for ingress or the non-default subnet for instances
with `BloodAwsTest=true`. Use an isolated subnet with public IP assignment
disabled and a restrictive default security group. Supply a reviewed
`blood-aws-it-*` template, numeric version and subnet ID. The template must
tag instances with `BloodAwsTest=true`. Omit user data, IAM profiles, security
groups, network interfaces, market options and termination or stop protection.
Use a small instance type and an image whose volumes delete on termination.
The launcher cannot enforce cost limits or inspect the contents of an image.

## Reports and failure recovery

Each started scenario writes `target/conformance-<scenario>-<run>.json`
with the checkout revision, dirty flag, backend, region and one result per
Smithy operation. The report excludes credentials, fixture values, inventory
and raw responses. Keep run IDs local. They identify the disposable resources.
Inventory and Lambda record individual results. Multi-step scenarios mark the
group incomplete if any step or cleanup fails. Count unique passing IDs across
runs because GetCallerIdentity is repeated. Go verifies the specific comparisons
above. Other probes assert modeled responses, expected errors or state changes.

On failure, check for remaining resources before retrying or tearing down the
role. A timeout can hide a successful create. Use the printed run ID to find
`blood-aws-it-<run>` resources or the EC2 client token. Verify account, region,
ownership and tags or secret version before removal. Follow the
[storage recovery guide](integration.md) and inspect outstanding multipart
uploads. The harness leaves ambiguous uploads and unverified resources for
manual review. Charges can continue until cleanup finishes.
