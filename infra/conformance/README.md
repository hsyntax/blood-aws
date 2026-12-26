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
python3 selective/tests/loopback.py --conditional-copy
cd infra/conformance
umask 077
D="$HOME/.local/state/blood-aws/conformance"
python3 bootstrap.py
terraform validate
terraform test
```

If the [conditional copy check](../../selective/docs/verification.md#conditional-s3-copy)
fails on Linux, choose a trusted libcurl build that passes the check.
For example, set `CURL_DIR="$(brew --prefix curl)/lib"` and run
`LD_LIBRARY_PATH="$CURL_DIR" python3 selective/tests/loopback.py --conditional-copy`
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
| Control | One HMAC key and permission to create, describe, read, update and force-delete synthetic secrets in the namespace. |
| Lambda | Python echo function, published version and alias, one reserved and one provisioned concurrency unit, IAM-authenticated URL, disabled SQS mapping, layer, permissions, event configuration and signing profile. The signing configuration uses Warn for the unsigned test archive. The execution role can read and delete messages only on the fixture queue. Some list operations can see regional inventory. |
| SES | Set `-var=ses_source=fixture@example.com` with a real verified mailbox or an address under a verified domain. This alone enables a separate role for one sender and the SES success simulator. No identity or DNS changes. |
| Ingress | Isolated VPC and a role for a temporary, unattached security group. |
| Instances | Private subnet, launch template and a separate role for an on-demand `t3.nano` and encrypted 8 GiB root volume. Shares the VPC when ingress is enabled. |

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

## EC2

Start with an empty conformance stack after [preparation](#prepare).
Review each plan before applying it. From `infra/conformance`, enable
ingress first. This creates a new VPC with only local routing and clears
both directions of that VPC's default security group. The probe creates
its own group, tests the ingress rules and deletes the group.

```sh
terraform plan -var-file="$D/deployment.tfvars.json" -var=enable_ingress=true -out="$D/ingress.tfplan"
terraform apply "$D/ingress.tfplan"
(cd ../.. && python3 selective/tests/conformance.py --live --warptech-fixtures --scenario ingress --allow-writes)
```

After ingress succeeds, pin a public Amazon Linux 2023 image and a zone
offering `t3.nano`. The helper checks the Amazon-owned image, root disk
and AWS-managed EBS key and reuses existing pins in `$D/instance.tfvars.json`.
Keep this file through teardown. Enabling instances adds the subnet,
template and role. **Running the probe incurs EC2 and EBS charges.**

```sh
python3 pin_instance.py
terraform plan -var-file="$D/deployment.tfvars.json" -var-file="$D/instance.tfvars.json" \
  -var=enable_ingress=true -var=enable_instances=true -out="$D/instances.tfplan"
terraform apply "$D/instances.tfplan"
(cd ../.. && python3 selective/tests/conformance.py --live --warptech-fixtures --scenario instances --allow-writes)
```

Run one probe at a time. The launcher checks the template, routes, security
group, empty subnet and tagged volumes, then requires a successful EC2 dry
run. The SDK requests one instance at the pinned numeric template version.
The count and version are application checks. The instance has no public
IP, internet route, instance profile, metadata endpoint or startup script.
The Go client checks placement and termination independently.

If the launch result is uncertain, **do not retry** until you reconcile the
printed run ID against the EC2 client token. Check the account, VPC, subnet,
image, type and both ownership tags (`BloodAwsTest=true` and `Namespace`).
Verify termination, no remaining interfaces in the subnet, no volumes in the
namespace and no probe group before destroying the roles. Terraform does
not track resources created by the probes.

```sh
terraform plan -destroy -var-file="$D/deployment.tfvars.json" -var-file="$D/instance.tfvars.json" \
  -var=enable_ingress=true -var=enable_instances=true -out="$D/teardown.tfplan"
terraform apply "$D/teardown.tfplan"
terraform state list
```

For ingress alone, omit the instance variable file and `-var=enable_instances=true`
from teardown. The final state list should be empty.

## Run

From the repository root, run the commands corresponding to enabled groups.
The launcher pins the account, region, role and session. It loads fixtures
from the Terraform output and ignores ambient fixture overrides.

```sh
python3 selective/tests/conformance.py --live --warptech-fixtures --scenario storage-extended --allow-writes
python3 selective/tests/conformance.py --live --warptech-fixtures --scenario secretsmanager --allow-writes
python3 selective/tests/conformance.py --live --warptech-fixtures --scenario kms
python3 selective/tests/conformance.py --live --warptech-fixtures --scenario lambda --allow-writes
python3 selective/tests/conformance.py --live --warptech-fixtures --scenario ses --allow-writes
```

Lambda runs 31 standard operations. Omit `--allow-writes` for DryRun only.
With it, Invoke also executes the fixture's `probe` alias, checks the returned
version and compares the echoed bytes with a fresh run-specific payload.
The ten advanced operations require other fixtures. The deployed layer version
does not provision the separate layer resource required by `GetLayer`.

## Tear down

Inspect the [reports and recovery steps](../../selective/docs/conformance.md#reports-and-failure-recovery)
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
