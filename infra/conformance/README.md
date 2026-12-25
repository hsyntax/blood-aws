# Temporary AWS conformance fixtures

This Terraform root is separate from the [base deployment](../warptech/README.md).
It reads that deployment's pinned SSO identity, uses a different random
namespace and stores its state under `~/.local/state/blood-aws/conformance`.
It creates no resources by default. Each enabled group has a dedicated role
with its own managed policy as both grant and permissions boundary. Trust
is restricted to the pinned operator and the group's session name.
All tests use curl in `us-west-1`. The probes receive temporary role
credentials. Only provisioning and STS role assumption use the SSO profile.

## Prepare

Use the same operator and machine as the base deployment. Build trusted
source before retrieving any credentials. Use Terraform 1.5 or later for
deployment and 1.9 or later for the plan-only mock tests. From the repository root,

```sh
BLOOD_REMOTE=always make conformance-build build
make conformance-check
python3 tests/loopback.py --conditional-copy
cd infra/conformance
umask 077
D="$HOME/.local/state/blood-aws/conformance"
python3 bootstrap.py
terraform validate
terraform test
```

If the [conditional copy check](../../docs/verification.md#conditional-s3-copy)
fails on Linux, choose a trusted libcurl build that passes the check.
For example, set `CURL_DIR="$(brew --prefix curl)/lib"` and run
`LD_LIBRARY_PATH="$CURL_DIR" python3 tests/loopback.py --conditional-copy`
from the repository root. Pass `--curl-lib-dir "$CURL_DIR"` to the storage
launcher. It sets the library path only for the Blood subprocess.

## Provision

**These tests incur charges.** Review the complete plan before applying.
The following plan enables storage, control and Lambda. Omit a flag to
disable that group. Include every group you intend to keep on subsequent
plans because omitted groups revert to disabled.

```sh
terraform plan -var-file="$D/deployment.tfvars.json" \
  -var=enable_storage=true -var=enable_control=true -var=enable_lambda=true \
  -out="$D/setup.tfplan"
terraform apply "$D/setup.tfplan"
```

| Group | Resources and access |
| --- | --- |
| Storage | Runner role and policy for disposable, tagged S3 buckets and DynamoDB tables. The probe owns setup and cleanup of those resources. |
| Control | One HMAC key and permission to create, read and force-delete synthetic secrets in the namespace. |
| Lambda | Python echo function, published version and alias, one reserved and one provisioned concurrency unit, IAM-authenticated URL, disabled SQS mapping, layer, permissions, event configuration and signing profile. The signing configuration uses Warn for the unsigned test archive. The execution role can read and delete messages only on the fixture queue. Some list operations can see regional inventory. |
| SES | Set `-var=ses_source=fixture@example.com` with a real verified mailbox or an address under a verified domain. This alone enables a separate role for one sender and the SES success simulator. No identity or DNS changes. |

SES can run independently after the other groups are torn down. Confirm the
sender or its domain is verified in `us-west-1`. A sandbox account can send
to the [AWS mailbox simulator](https://docs.aws.amazon.com/ses/latest/dg/send-an-email-from-console.html).
A typed `MessageRejected` is a failed test. Only a SendEmail receipt counts
as a pass. Keep plans and state private. They contain account and identity details.

For an SES-only run, store `{"ses_source":"fixture@example.com"}` with
the verified address in `$D/ses.tfvars.json` under the same private directory.
If the sender has a default configuration set, add its exact name as
`"ses_configuration_set":"fixture-default"` in the same JSON object.
The role must authorize SendEmail on that configuration set as well as
the identity. The existing sender and recipient conditions apply to both.
Check the identity and default configuration set with the provisioning profile.

```sh
aws --profile warptech --region us-west-1 sesv2 get-email-identity \
  --email-identity fixture@example.com --query '[VerifiedForSendingStatus,ConfigurationSetName]'
```

Use these flags in place of all three group flags for setup and teardown.

```sh
terraform plan -var-file="$D/deployment.tfvars.json" -var-file="$D/ses.tfvars.json" -out="$D/setup.tfplan"
```

Expect one role, one managed policy and an attachment when the stack
starts empty. Review and apply the saved plan before running the SES probe.

## Run

From the repository root, run the commands corresponding to enabled groups.
The launcher pins the account, region, role and session. It loads fixtures
from the Terraform output and ignores ambient fixture overrides.

```sh
python3 tests/conformance.py --live --warptech-fixtures --scenario storage-extended --allow-writes
python3 tests/conformance.py --live --warptech-fixtures --scenario secretsmanager --allow-writes
python3 tests/conformance.py --live --warptech-fixtures --scenario kms
python3 tests/conformance.py --live --warptech-fixtures --scenario lambda --allow-writes
python3 tests/conformance.py --live --warptech-fixtures --scenario ses --allow-writes
```

Lambda runs 29 standard operations. Omit `--allow-writes` for DryRun only.
With it, Invoke also executes the fixture's `probe` alias, checks the returned
version and compares the echoed bytes with a fresh run-specific payload.
The nine advanced operations require other fixtures.

## Tear down

Inspect the [reports and recovery steps](../../docs/conformance.md#reports-and-failure-recovery)
first. Resolve any remaining objects, multipart uploads, tables or secrets
before removing the roles. Terraform manages only the persistent fixtures
and their IAM resources. In `infra/conformance`, run the following commands
with the same variable values used for provisioning.

```sh
terraform plan -destroy -var-file="$D/deployment.tfvars.json" \
  -var=enable_storage=true -var=enable_control=true -var=enable_lambda=true \
  -out="$D/teardown.tfplan"
terraform apply "$D/teardown.tfplan"
terraform state list
```

Check the destroy plan for only this deployment's resources. Terraform
schedules KMS key deletion with a seven-day waiting period. The key remains
in PendingDeletion until AWS completes deletion. The original test profile
and base role are independent and remain available.
