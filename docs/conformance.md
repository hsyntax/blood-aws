[Verification](../audit/guizmaii/README.md)

# AWS conformance scenarios

The [registry](../tests/conformance/conformance.json) maps probes to scenarios.
Validation checks each operation against the [pinned models](../models/models.lock)
and each live probe against the generated client calls in [sdk/live](../sdk/live). There are 98 live probes and five synthetic operations.
Both Identity Center exchanges use synthetic data
so the live test launcher never sends the operator’s SSO tokens.
The three SSM operations use [Go SDK fixtures](../tests/interop/fixtures/ssm_protocol_vectors.json)
for offline checks.
There is no disposable Parameter Store fixture or cleanup operation.
Only a live report records which calls worked with a given backend,
region and set of fixtures.

## Live coverage

The generated SDK has its own [record of live AWS checks](../audit/guizmaii/README.md#live-aws).
The registry covers the original 103 operations selected for conformance.
Generation covers more operations than this live harness.

### Previous SDK results

These results describe previous SDK revisions. Rerun each scenario against the
new generated clients before counting a pass toward their live coverage.

The original live run verified 10 operations. Subsequent curl
runs in `us-west-1` verified **68 of the 98 live operations** with
restricted roles. This counts unique operations across successful runs
on multiple revisions.
It covers specific requests and responses in one region.

| Service | Passed | Remaining live checks |
| --- | ---: | --- |
| S3 | 15/19 | CreateBucket, HeadBucket, GetBucketTagging and DeleteBucket |
| DynamoDB | 10/15 | CreateTable, DescribeTable, ListTables, ListTagsOfResource and DeleteTable |
| Lambda | 30/42 | Six durable execution operations, three Managed Instances operations, `GetFunction`, `GetFunctionConfiguration` and `GetLayer` |
| Secrets Manager | 3/5 | DescribeSecret and PutSecretValue. The version selectors on GetSecretValue also await a live run. |
| KMS | 1/1 | None |
| STS | 1/3 | Both role exchanges |
| EC2 | 7/12 | VPC, subnet, interface, route table and volume inventory |
| SES | 1/1 | None |

The Go client independently compared inventory, read both S3 objects,
checked for leftover multipart uploads, verified DynamoDB state after
deletes and transactions, confirmed secret deletion or a deletion timestamp,
and verified the KMS MAC. Other checks use modeled responses and state
assertions. The Lambda echo run included DryRun and a real invocation.
SES returned MessageRejected for a pending sender and a message ID for
the verified mailbox when sending to the AWS success simulator.

The EC2 runs exercised ingress authorization, duplicate rejection, a description
update and revocation. Go confirmed that the group had no ingress rules or
attached interfaces and verified its deletion. Blood launched and terminated
one private `t3.nano`. Go checked the launch template, instance identity,
network, disk attachment and termination. The launcher also checked for
remaining subnet interfaces and tagged volumes.

## Offline checks

```sh
make conformance-check
BOILER_REMOTE=always blood test sdk/live
BOILER_REMOTE=always make conformance-build
(cd tests/interop && go test -mod=readonly ./cmd/live)
```

The first command validates the registry and exercises the launcher with
simulated failures. The Blood suite exercises all 42 registered Lambda
operations with scripted HTTP replies. It also covers conditional storage
cleanup, instance identity, secret version checks and duplicate ingress
rejection. The build compiles the Blood curl probe and the AWS SDK
for Go v2 reference client. Use the Go version in [go.mod](../tests/interop/go.mod).
These steps need no AWS credentials.
Build trusted source before resolving credentials or exporting private fixtures.
The build records source and executable digests in `target/probe-build.json`.
Before acquiring a session the launcher verifies the current sources and
copies the selected Blood binary and Go client into a private run directory.
Rebuild with `make conformance-build` if sources or executables change.
These checks detect accidental drift. Use a trusted checkout and build directory.

## Restricted Warp Tech run

Use the [Terraform deployment and CLI profile](../infra/warptech/README.md).
The launcher resolves a temporary session from `blood-aws-test`, checks the
exact account, role and session name, and uses curl in `us-west-1`. It reads
the reserved namespace from the local deployment file.

```sh
python3 tests/conformance/conformance.py --live --warptech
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
python3 tests/conformance/conformance.py --live --warptech --scenario storage --allow-writes
```

These are the only scenarios supported by the restricted deployment.
Do not switch to the provisioning profile to bypass a denial.

## Additional Warp Tech fixtures

The [separate Terraform stack](../infra/conformance/README.md) adds
opt-in, namespaced roles and temporary fixtures for extended storage,
Secrets Manager, KMS, standard Lambda, the SES simulator and
[EC2](../infra/conformance/README.md#ec2). Use
`--warptech-fixtures` for this stack. The base role remains unchanged.

## Other scenarios in an isolated AWS test account

Run one scenario and region at a time with a dedicated role and a short-lived
session. Use AWS CLI v2 with `configure export-credentials` and support for
bucket tags at creation. Allow enough session time for cleanup. For example,

```sh
python3 tests/conformance/conformance.py --live --profile sdk-sandbox --region us-west-2 \
  --account-id 123456789012 --role SdkSandbox --scenario lambda
```

The role must be able to perform the named operations and any setup,
verification and cleanup calls. Scope permissions to disposable fixtures.
Each run first compares STS identity. Ambient credentials, metadata and
endpoint overrides are excluded from the probes. To test another region,
select that region and its own fixtures on a new invocation.

The registry lists fixture names after the scenario name. Prefix each with
`SDK_FIXTURE_` in the local environment. For example, GetAlias needs
`SDK_FIXTURE_LAMBDA_FUNCTION` and `SDK_FIXTURE_LAMBDA_ALIAS`. For `GetLayer`, set `SDK_FIXTURE_LAMBDA_LAYER_RESOURCE` to the name of a layer
resource. A published version alone is insufficient. Supply tokens
through a private environment, never as command arguments. Missing fixtures
skip the corresponding checks. An invocation with no runnable checks fails.

| Scenario | What runs | Requires `--allow-writes` |
| --- | --- | --- |
| `inventory` | The three comparisons above | No |
| `ec2-inventory` | Compare VPCs, subnets, network interfaces, route tables and volumes with Go, up to 20 pages of five resources per operation. | No |
| `tables` | Compare DynamoDB table names with the Go SDK over up to twenty pages of five names. Requires `dynamodb:ListTables` on a dedicated test role. | No |
| `lambda` | Individual list and fixture reads, with Invoke limited to DryRun. Supply unqualified function, layer and capacity provider names. | No |
| `assume-role`, `web-identity` | Check a 900-second session for a same-account, pathless `blood-aws-it-*` role. Web identity also needs a token. | No |
| `kms` | Generate a MAC using a regional HMAC_256 test key and verify it with Go VerifyMac. | No |
| `storage` | [Disposable S3 and DynamoDB checks](integration.md) plus Scan and Go verification | Yes |
| `storage-extended` | Includes storage, object versions, copy, multipart completion and abort, deletion of absent keys, table creation, description, ownership tags and deletion, batch requests, updates, queries and transactions. | Yes |
| `secretsmanager` | Create a synthetic secret, describe it and write a new current version. Verify the previous and current versions by ARN, ID, stage and value before force-deletion. Go checks deletion with DescribeSecret. | Yes |
| `ses` | Send one test message from a verified sender to `success@simulator.amazonses.com`. | Yes |
| `ingress` | Create an unattached security group in a tagged non-default VPC. Test TCP 65535 from `192.0.2.1/32`, duplicate rejection, description update, revocation and group deletion. | Yes |
| `instances` | Launch one instance from a pinned template in a tagged test subnet. Resolve it by random client token, verify ownership, terminate it and wait. | Yes |

Storage requires an exclusive namespace outside `us-east-1`. Both storage
scenarios use Blood to create the tagged bucket and delete it after object
cleanup. Blood verifies the region and exact run tag with HeadBucket and
GetBucketTagging after creation and before deletion. The launcher retains
independent CLI owner and tag checks, including after a lost create reply. Add
`dynamodb:Scan` to the [basic permissions](integration.md#scope-and-permissions).
Extended storage also needs version and multipart listing, part listing and
abort, plus DynamoDB batch read/write, update and query permissions.
In extended storage, Blood creates and deletes the disposable table. The
launcher still checks ownership independently with the CLI and waits for
deletion. Before deleting, Blood rechecks the active table ARN, creation ID
when available, and the single per-run tag. The separate `tables` scenario
keeps account-wide listing outside both restricted storage roles.

Use a dedicated sandbox role for `ec2-inventory`. In addition to STS identity,
grant `ec2:DescribeVpcs`, `ec2:DescribeSubnets`, `ec2:DescribeNetworkInterfaces`,
`ec2:DescribeRouteTables` and `ec2:DescribeVolumes`. This scenario reads regional
inventory without creating resources or changing the restricted smoke role.
Only digests of sorted identifiers and selected attributes are compared.

For EC2, tag the test VPC for ingress or the non-default subnet for instances
with `BloodAwsTest=true`. Use an isolated subnet with public IP assignment
disabled and a restrictive default security group. Supply a reviewed
`blood-aws-it-*` template, numeric version and subnet ID. The template must
tag instances with `BloodAwsTest=true`. Omit user data, IAM profiles, security
groups, network interfaces, market options and termination or stop protection.
Use a small instance type and an image whose volumes delete on termination.
The launcher cannot enforce cost limits or inspect the contents of an image.

## Reports and failure recovery

Use `python3 tests/conformance/conformance_report.py <report1.json> <report2.json> ...`
to combine explicit reports for one build ID, revision, dirty flag, region and backend.
The launcher credits a real Lambda echo only after receiving the exact
run-specific payload from the probe. Older reports without a build ID can
be summarized separately and cannot establish echo execution.
The summary counts each operation once and preserves
failures even if another report passed. Select the successful reruns explicitly
when reporting coverage after a fix. Dirty runs can contain different local edits.

Each started scenario writes `target/conformance-<scenario>-<run>.json`
with the build ID, checkout revision, dirty flag, backend, region and one result per
Smithy operation. The report excludes credentials, fixture values, inventory
and raw responses. Keep run IDs local. They identify the disposable resources.
Inventory and Lambda record individual results. Multi-step scenarios mark the
group incomplete if any step or cleanup fails. Count unique passing IDs across
runs because GetCallerIdentity is repeated. Go verifies the specific comparisons
above. Other probes assert modeled responses, expected errors or state changes.

If an instance lookup fails or tags are delayed, the launcher retries the
read for a bounded time. Conflicting ownership or multiple matches stop
automatic termination. If the secret probe fails, the launcher checks the
exact ARN, expected version map and synthetic contents of every version
before attempting deletion. Recovery accepts either the initial version alone
or the verified pair after a committed update. Cleanup cannot turn a failed probe into a passing result.

On failure, check for remaining resources before retrying or tearing down the
role. A timeout can hide a successful create. Use the printed run ID to find
`blood-aws-it-<run>` resources or the EC2 client token. Verify account, region,
ownership and tags or secret version before removal. Follow the
[storage recovery guide](integration.md) and inspect outstanding multipart
uploads. The harness leaves ambiguous uploads and unverified resources for
manual review. Charges can continue until cleanup finishes.
