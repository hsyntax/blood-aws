# Warp Tech SDK test role

The local AWS CLI profile `blood-aws-test` uses `warptech` as its SSO source.
Terraform creates the `BloodAwsIntegrationTest` role, one managed policy and
its attachment. The policy is also the role's permissions boundary. The
trust policy requires the pinned SSO role, its exact caller user ID and
the session name `blood-aws-test`. Sessions last up to one hour. The CLI can
renew them while the source login is valid. No IAM access keys are created.

## Scope

The role permits the existing SDK probes in `us-west-1`. Lambda ListFunctions
and EC2 DescribeInstances can see regional inventory, including future
workloads. Use this role only with trusted code. Storage writes are limited
to the deployment's random namespace under `blood-aws-it-`, with a further
20-character suffix. Creation requires the `BloodAwsRun` tag. The harness
generates 80 random bits per run and checks the independent ownership tag
before cleanup. Do not put other resources in this namespace. The role can
delete any matching table or owned bucket in it. IAM does not enforce the
harness's cleanup checks or cap spend. Account-wide IAM administration,
role passing, EC2 changes, Lambda execution, secrets, KMS and SES are excluded.

Terraform manages **IAM only**. The [disposable harness](../../selective/docs/integration.md)
creates and cleans up its own bucket and table. Even in a restricted region
these operations can incur charges. No background cleanup service runs.
Inspect the harness's cleanup report before tearing down the role.

## Set up

Use AWS CLI v2 with an active `warptech` SSO login, Python 3 and Terraform
1.5 or newer. Run from this directory. Bootstrap verifies the configured
account, records the caller and a random namespace, and initializes local
state. Preserve the private state directory across checkouts. It contains
account and identity information. Do not commit or share plans or state.

```sh
umask 077
D="$HOME/.local/state/blood-aws/warptech"
python3 bootstrap.py
terraform plan -var-file="$D/deployment.tfvars.json" -out="$D/setup.tfplan"
# On first setup expect only the three IAM additions above.
terraform apply "$D/setup.tfplan"
python3 test_role.py install
python3 test_role.py verify
python3 verify_permissions.py
```

The installer appends the named profile to the standard AWS config file.
It refuses to overwrite an existing, different profile. The verification
command checks the exported temporary session against the expected account,
role and session name. Permission simulations use the provisioning profile
and issue no resource writes. They do not exercise actual service behavior.

## Test

For per-operation results and independent AWS SDK for Go checks, use the
[restricted conformance runner](../../selective/docs/conformance.md#restricted-warp-tech-run).

From the repository root, build before resolving test credentials. Run the
probes locally. Keep credentials out of the remote build environment.

```sh
BLOOD_REMOTE=always make -C selective build
python3 selective/tests/live.py --region us-west-1 --profile blood-aws-test
```

For a separately authorized billable run, use the wrapper to supply the
namespace and verified temporary credentials to the existing curl harness.
Running the generic integration launcher without the namespace will fail
the role's authorization checks. Never retry it as an administrator.

```sh
BLOOD_REMOTE=always make integration-build
python3 infra/warptech/test_role.py integration --create-disposable-resources
```

## Tear down

Stop the probes and verify cleanup first. Run from this directory with the
same SSO identity. Re-run bootstrap if this checkout is new. Review the
destroy plan for exactly the role, attachment and managed policy before
applying it. The local profile is removed separately.

```sh
umask 077
D="$HOME/.local/state/blood-aws/warptech"
terraform plan -destroy -var-file="$D/deployment.tfvars.json" -out="$D/teardown.tfplan"
terraform apply "$D/teardown.tfplan"
python3 test_role.py remove
rm -f "$D/setup.tfplan" "$D/teardown.tfplan"
```

If the profile has changed, the removal helper stops for manual review.
Keep the pinned input and state files for a subsequent setup. Removing
the local profile alone does not revoke previously issued credentials.
