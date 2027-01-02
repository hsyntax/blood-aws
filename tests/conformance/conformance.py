"""Explicit live scenarios. Without --live this command only validates the registry."""
import argparse
from functools import cache
import json
import os
from pathlib import Path
import re
import signal
import subprocess
import sys
import tempfile
import time

from conformance_build import ORACLE, verified_build
import ec2_fixture
from integration import Run, Failed, ROOT, invoke

REGISTRY = ROOT / "tests/conformance/conformance.json"
# A scenario runs a fixed sequence. Check that each registered operation
# belongs to that sequence and that every step gets the same fixture inputs.
SERVICES = {'ec2': 'Ec2', 's3': 'S3', 'dynamodb': 'DynamoDb', 'sts': 'Sts', 'lambda': 'Lambda', 'kms': 'Kms', 'ses': 'Ses', 'secretsmanager': 'SecretsManager'}
FIXTURES = {
    "inventory": [], "ec2-inventory": [], "tables": [], "storage": [], "storage-extended": [], "secretsmanager": [],
    "ingress": ["VPC_ID"], "instances": ["TEMPLATE_ID", "TEMPLATE_VERSION", "SUBNET_ID"],
    "assume-role": ["ROLE_ARN"], "web-identity": ["ROLE_ARN", "WEB_IDENTITY_TOKEN"],
    "kms": ["KMS_KEY_ARN"], "ses": ["SES_SOURCE"],
}
SCENARIOS = set(FIXTURES) | {"lambda"}
# Never send the test operator's login or OIDC registration to a live fixture.
# Parameter Store has no disposable live fixture or reviewed delete operation.
SYNTHETIC = {
    "com.amazonaws.sso#GetRoleCredentials", "com.amazonaws.ssooidc#CreateToken",
    "com.amazonaws.ssm#GetParameter", "com.amazonaws.ssm#GetParameters", "com.amazonaws.ssm#PutParameter",
}
WRITES = {"storage", "storage-extended", "secretsmanager", "ses", "instances", "ingress"}


def unique(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise Failed("duplicate registry entry")
        result[key] = value
    return result


def scenario_for(service, op):
    if op in {"GetCallerIdentity", "DescribeInstances", "ListFunctions"}:
        return "inventory"
    if service == "dynamodb" and op == "ListTables":
        return "tables"
    if service == "ec2":
        if op in {"DescribeNetworkInterfaces", "DescribeRouteTables", "DescribeSubnets", "DescribeVolumes", "DescribeVpcs"}:
            return "ec2-inventory"
        return "instances" if op in {"RunInstances", "TerminateInstances"} else "ingress"
    if service == "sts":
        return {"AssumeRole": "assume-role", "AssumeRoleWithWebIdentity": "web-identity"}.get(op)
    if service in {"dynamodb", "s3"}:
        basic = {"PutItem", "GetItem", "DeleteItem", "Scan", "GetObject", "PutObject", "ListObjectsV2",
                 "CreateBucket", "HeadBucket", "GetBucketTagging", "DeleteBucket"}
        return "storage" if op in basic else "storage-extended"
    return service


@cache
def pinned_operations():
    models = json.loads((ROOT / "models/models.lock").read_text())["models"]
    operations = set()
    for pin in models:
        model = json.loads((ROOT / "models" / (pin["service"] + ".json")).read_text())
        operations.update(name for name, shape in model["shapes"].items() if shape["type"] == "operation")
    return operations


def registry():
    rows = json.loads(REGISTRY.read_text(), object_pairs_hook=unique)
    unknown = set(rows) - pinned_operations()
    if unknown or not SYNTHETIC <= set(rows):
        raise Failed(f"registry drift: {sorted(unknown | (SYNTHETIC - set(rows)))}")
    sources = {p.stem: p.read_text() for p in (ROOT / "sdk/live").glob("*.blood")
               if not p.name.endswith("_tests.blood")}
    # Every generated service call made by the live binary needs a reviewed
    # scenario. The model lock itself never restricts the generator.
    calls = {(service, method.removesuffix("_stream")) for source in sources.values()
             for service, owner, method in re.findall(r"aws\.(\w+)\.(\w+)\.(\w+)\(", source)
             if service not in SERVICES or owner == SERVICES[service]}
    registered = set()
    groups = {"storage": ["disposable", "conformance"], "storage-extended": ["storage_probes"],
              "ec2-inventory": ["conformance"], "inventory": ["conformance"], "tables": ["conformance"],
              "lambda": ["lambda_probes"], "instances": ["conformance"],
              "assume-role": ["conformance"], "web-identity": ["conformance"]}
    for shape, row in rows.items():
        service, op = shape.split("#")
        service = service.split(".")[-1]
        if shape in SYNTHETIC:
            if row != ["synthetic"]:
                raise Failed(f"synthetic fixture required for {shape}")
            continue
        scenario = scenario_for(service, op)
        method = re.sub(r"(?<!^)(?=[A-Z])", "_", op).lower()
        registered.add((service, method))
        source = "\n".join(sources[name] for name in groups.get(scenario, ["control_probes"]))
        if scenario == "lambda":
            # Each Lambda operation is dispatched independently. Restrict the
            # check to that arm so another call cannot hide a missing probe.
            source = source.partition(f'"{op}" => {{')[2].partition("\n            },")[0]
            keys = ["LAMBDA_" + k for k in re.findall(r'lambda_fixture\("([A-Z_]+)"\)', source)]
            if "lambda_version()" in source:
                keys.append("LAMBDA_VERSION")
        else:
            keys = FIXTURES.get(scenario, [])
        if scenario not in SCENARIOS or row != [scenario, *keys]:
            raise Failed(f"invalid scenario or fixtures for {shape}")
        if f"aws.{service}.{SERVICES[service]}.{method}(" not in source:
            raise Failed(f"missing Blood call for {shape}")
    if calls != registered:
        raise Failed(f"unregistered or missing service calls: {sorted(calls ^ registered)}")
    if {row[0] for row in rows.values()} != SCENARIOS | {"synthetic"}:
        raise Failed("unregistered scenario")
    return rows


GROUPS = {"storage-extended": "storage", "secretsmanager": "control", "kms": "control",
          "ses": "ses", "lambda": "lambda", "ingress": "ingress", "instances": "instances"}
ADVANCED_LAMBDA = {
    "GetLayer",  # Publishing a layer version does not create a layer resource.
    "GetCapacityProvider", "GetFunctionScalingConfig", "ListFunctionVersionsByCapacityProvider",
    "GetDurableExecution", "GetDurableExecutionHistory", "GetDurableExecutionJob",
    "GetDurableExecutionState", "ListDurableExecutionJobs", "ListDurableExecutionsByFunction",
}


def load_deployment(args):
    """Resolve exactly one Terraform role. Never export the bootstrap session to probes."""
    state = Path.home() / ".local/state/blood-aws/conformance"
    pins = json.loads((state / "deployment.tfvars.json").read_text())
    env = dict(HOME=str(Path.home()), PATH=os.environ["PATH"])
    data = json.loads(invoke("fixture deployment", [
        "terraform", f"-chdir={ROOT / 'infra/conformance'}", "output", "-json", "deployment",
    ], env, 30))
    group = GROUPS[args.scenario]
    args.account_id, args.namespace = pins["account_id"], pins["namespace"]
    args.role = f"BloodAws-{args.namespace}-{group}"
    args.profile, args.region = f"blood-aws-{group}", "us-west-1"
    arn = f"arn:aws:iam::{args.account_id}:role/{args.role}"
    if (data["roles"].get(group) != arn or data["account_id"] != args.account_id or
            data["namespace"] != args.namespace or data["region"] != args.region):
        raise Failed("missing fixture role or deployment mismatch")
    args.managed = data["fixtures"]
    if not isinstance(args.managed, dict) or not all(isinstance(v, str) for v in args.managed.values()):
        raise Failed("invalid Terraform fixture outputs")
    if args.scenario in ("ingress", "instances"):
        if not re.fullmatch(r"vpc-[a-f0-9]{17}", args.managed.get("VPC_ID", "")):
            raise Failed("missing isolated VPC")
    if args.scenario == "instances":
        image = json.loads((state / "instance.tfvars.json").read_text())
        if (not re.fullmatch(r"ami-[a-f0-9]{17}", image["instance_ami"]) or
                args.managed.get("AMI_ID") != image["instance_ami"] or
                not re.fullmatch(r"sg-[a-f0-9]{17}", args.managed.get("GROUP_ID", ""))):
            raise Failed("unexpected instance fixture")
        args.managed["AZ"] = image["instance_az"]
    if args.scenario == "lambda":
        name = f"blood-aws-it-{args.namespace}-echo"
        if (args.managed.get("LAMBDA_FUNCTION") != name or args.managed.get("LAMBDA_QUALIFIER") != "probe"):
            raise Failed("unexpected Lambda fixture")


def session(args):
    # Never inherit admin credentials, service endpoints, metadata or proxy configuration.
    env = dict(HOME=str(Path.home()), PATH=os.environ["PATH"], AWS_REGION=args.region,
               AWS_EC2_METADATA_DISABLED="true", AWS_IGNORE_CONFIGURED_ENDPOINT_URLS="true")
    if args.warptech_fixtures:
        data = invoke("assume fixture role", [
            "aws", "--profile", "warptech", "sts", "assume-role", "--role-arn",
            f"arn:aws:iam::{args.account_id}:role/{args.role}", "--role-session-name", args.profile,
            "--duration-seconds", "1800", "--query", "Credentials", "--output", "json",
        ], env, 30)
    else:
        data = invoke("temporary credentials", ["aws", "configure", "export-credentials",
                      "--profile", args.profile, "--format", "process"], env, 30)
    try:
        credentials = json.loads(data)
        env = dict(PATH=env["PATH"], AWS_REGION=args.region, AWS_CONFIG_FILE=os.devnull,
                   AWS_SHARED_CREDENTIALS_FILE=os.devnull, AWS_EC2_METADATA_DISABLED="true",
                   AWS_ACCESS_KEY_ID=credentials["AccessKeyId"], AWS_SECRET_ACCESS_KEY=credentials["SecretAccessKey"],
                   AWS_SESSION_TOKEN=credentials["SessionToken"])
        if not env["AWS_SESSION_TOKEN"]:
            raise Failed("temporary session required")
        identity = json.loads(invoke("identity", ["aws", "sts", "get-caller-identity", "--output", "json"], env, 20))
        prefix = f"arn:aws:sts::{args.account_id}:assumed-role/{args.role}/"
        pinned = args.warptech or args.warptech_fixtures
        if not identity["Arn"].startswith(prefix) or (pinned and identity["Arn"] != prefix + args.profile):
            raise Failed("unexpected account or role")
    except (KeyError, TypeError, ValueError):
        raise Failed("invalid session") from None
    return env


class Live(Run):
    echo_verified = False
    curl_lib_dir = None
    extended = False
    extended_attempted = False

    def probe_environment(self, phase):
        env = super().probe_environment(phase)
        if self.curl_lib_dir:
            env["LD_LIBRARY_PATH"] = self.curl_lib_dir
        return env

    def blood(self, phase, **fixtures):
        self.checkpoint()
        env = dict(self.probe_environment(phase), SDK_CONFORMANCE="1")
        env.update({"SDK_FIXTURE_" + key: value for key, value in fixtures.items()})
        return invoke(phase, [self.probe_dir / f"integration-{self.backend}"], env, 60)

    def reference(self, op, payload=b"", **fixtures):
        self.checkpoint()
        env = super().probe_environment(op)
        env.update({"SDK_FIXTURE_" + key: value for key, value in fixtures.items()})
        try:
            return subprocess.run([self.probe_dir / ORACLE, op], input=payload, capture_output=True, check=True,
                                  env=env, timeout=60, start_new_session=True).stdout
        except (subprocess.SubprocessError, OSError):
            raise Failed(f"Go reference failed for {op}") from None

    def inventory(self, operation):
        digest = self.blood(operation)
        if not re.fullmatch(rb"[0-9a-f]{64}\n", digest) or digest != self.reference(operation):
            raise Failed(f"Go comparison failed for {operation}")

    def sdk(self, phase):
        super().sdk(phase)
        if phase == "s3":
            self.reference(phase)
            if self.extended:
                self.check_bucket()
                # Verify listing permission before risking an unrecoverable multipart upload.
                page = self.aws("s3api", "list-multipart-uploads", "--bucket", self.name,
                                "--expected-bucket-owner", self.account, "--no-paginate")
                if page.get("Uploads") or page.get("IsTruncated") is not False:
                    raise Failed("expected a fresh bucket with no pending uploads")
                self.extended_attempted = True
                self.blood("s3-extended")
                self.reference("s3-extended")
        elif phase == "dynamodb":
            self.reference(phase)
            self.blood("scan")
            if self.extended:
                self.check_table()
                self.blood("dynamodb-extended")
                self.reference("dynamodb-extended")

    def create_table(self):
        if not self.extended:
            return super().create_table()
        receipt = self.blood("create-table", TABLE_TAG=self.tag["Value"])
        if not re.fullmatch(rb"[a-f0-9]{8}-(?:[a-f0-9]{4}-){3}[a-f0-9]{12}\n", receipt):
            raise Failed("invalid table ID receipt")
        self.table_id = receipt.decode("ascii").strip()

    def remove_table(self):
        if not self.extended:
            return super().remove_table()
        # Run.delete_table has already verified the ARN, ID (if known) and
        # run tag via CLI. The SDK rechecks them before dispatching deletion.
        self.blood("delete-table", TABLE_TAG=self.tag["Value"], TABLE_ID=self.table_id or "")

    # Keep the independent CLI owner and tag checks in Run.execute/delete_bucket.
    def create_bucket(self):
        self.blood("create-bucket", BUCKET_TAG=self.tag["Value"])

    def remove_empty_bucket(self):
        self.blood("delete-bucket", BUCKET_TAG=self.tag["Value"])

    def delete_bucket(self):
        if self.extended_attempted:
            self.check_bucket()
            self.blood("clean-s3-extended")
        super().delete_bucket()

    def secret(self):
        self.checkpoint()
        try:
            self.blood("secretsmanager")
        except Failed:
            # A timeout can kill the probe after a committed create. Only the
            # launcher survives to check ownership and clean up in that case.
            self.cleaning = True
            try:
                self.recover_secret()
            except Failed:
                print("Secret cleanup unconfirmed. Reconcile the run manually before teardown.", file=sys.stderr)
            raise
        self.cleaning = True
        self.reference("secretsmanager")

    def recover_secret(self):
        prefix = f"arn:aws:secretsmanager:{self.region}:{self.account}:secret:{self.name}-"
        arn = None
        for attempt in range(6):
            if attempt:
                time.sleep(3)
            # A new secret or its initial version may not be visible yet.
            # Retry reads only, pinning the first full ARN across attempts.
            try:
                info = self.aws("secretsmanager", "describe-secret", "--secret-id", arn or self.name)
            except Failed:
                continue
            candidate = info.get("ARN")
            if (info.get("Name") != self.name or not isinstance(candidate, str)
                    or not re.fullmatch(re.escape(prefix) + r"[A-Za-z0-9]{6}", candidate)
                    or (arn and arn != candidate)):
                raise Failed("unverified secret identity")
            arn = candidate
            if info.get("DeletedDate") is not None:
                break
            versions = info.get("VersionIdsToStages")
            if not versions:
                continue
            # Either write may have committed before a lost response. Verify
            # every version by ID, exact label and synthetic value.
            expected = {self.id: ("AWSCURRENT", self.name + " π")}
            if isinstance(versions, dict) and f"{self.id}-next" in versions:
                expected = {self.id: ("AWSPREVIOUS", self.name + " π"),
                            f"{self.id}-next": ("AWSCURRENT", self.name + " π next")}
            if versions != {key: [stage] for key, (stage, _) in expected.items()}:
                raise Failed("unexpected secret versions")
            for key, (stage, value) in expected.items():
                try:
                    saved = self.aws("secretsmanager", "get-secret-value", "--secret-id", arn,
                                     "--version-id", key, "--version-stage", stage)
                except Failed:
                    break
                if (saved.get("ARN") != arn or saved.get("Name") != self.name or saved.get("VersionId") != key
                        or saved.get("VersionStages") != [stage] or "SecretBinary" in saved
                        or saved.get("SecretString") != value):
                    raise Failed("unverified test secret")
            else:
                try:
                    self.aws("secretsmanager", "delete-secret", "--secret-id", arn, "--force-delete-without-recovery")
                except Failed:
                    # The delete may have committed. Let Go check without replaying it.
                    pass
                break
        # Go distinguishes absence or pending deletion from permission errors.
        self.reference("secretsmanager")

    def ec2_observations(self, action, *filters):
        # Only read operations can be retried while ownership propagates.
        deadline = time.monotonic() + 60
        for attempt in range(8):
            if attempt:
                time.sleep(3)
            self.checkpoint()
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                break
            try:
                page = self.aws("ec2", action, "--filters", *filters, timeout=min(15, remaining))
            except Failed:
                continue
            if page.get("NextToken"):
                raise Failed("incomplete EC2 ownership lookup")
            yield page

    def group(self, vpc, group, cleanup):
        for page in self.ec2_observations("describe-security-groups", f"Name=vpc-id,Values={vpc}",
                                          f"Name=group-name,Values={self.name}"):
            groups = page["SecurityGroups"]
            if not groups:
                continue
            if len(groups) != 1:
                raise Failed("ambiguous disposable group")
            row = groups[0]
            if (row["OwnerId"] != self.account or row["VpcId"] != vpc or row["GroupName"] != self.name
                    or (group is not None and row["GroupId"] != group)):
                raise Failed("group ownership mismatch")
            group = row["GroupId"]
            if not re.fullmatch(r"sg-(?:[0-9a-f]{8}|[0-9a-f]{17})", group):
                raise Failed("invalid disposable group")
            if not row.get("Tags"):
                continue
            if row["Tags"] != [self.tag]:
                raise Failed("group ownership mismatch")
            try:
                interfaces = self.aws("ec2", "describe-network-interfaces", "--filters",
                                      f"Name=group-id,Values={group}")
            except Failed:
                continue
            if interfaces["NetworkInterfaces"] != [] or interfaces.get("NextToken"):
                raise Failed("cannot confirm group is unattached")
            break
        else:
            raise Failed("cannot identify disposable group")
        rules = row["IpPermissions"]
        if rules:
            if not cleanup or len(rules) != 1 or not any(rules[0] == {
                    "IpProtocol": "tcp", "FromPort": 65535, "ToPort": 65535,
                    "IpRanges": [{"CidrIp": "192.0.2.1/32", "Description": self.name + suffix}],
                    "Ipv6Ranges": [], "UserIdGroupPairs": [], "PrefixListIds": [],
            } for suffix in ("", "-updated")):
                raise Failed("unexpected group permissions")
        return group

    def ingress(self, vpc, *, managed=False):
        networks = self.aws("ec2", "describe-vpcs", "--vpc-ids", vpc)["Vpcs"]
        if (len(networks) != 1 or networks[0]["IsDefault"] or networks[0]["OwnerId"] != self.account
                or {"Key": "BloodAwsTest", "Value": "true"} not in networks[0].get("Tags", [])):
            raise Failed("expected a dedicated non-default test VPC")
        if managed:
            if (networks[0]["VpcId"] != vpc or
                    {"Key": "Namespace", "Value": self.id[:12]} not in networks[0]["Tags"]):
                raise Failed("unexpected VPC namespace")
            # Keep the ownership tag independent of the name, within the IAM prefix.
            self.tag["Value"] = self.id[:12] + self.tag["Value"][12:]
        group = None
        try:
            row = self.aws("ec2", "create-security-group", "--group-name", self.name, "--vpc-id", vpc,
                           "--description", self.name, "--tag-specifications",
                           json.dumps([{"ResourceType": "security-group", "Tags": [self.tag]}]))
            group = row["GroupId"]
            if not re.fullmatch(r"sg-(?:[0-9a-f]{8}|[0-9a-f]{17})", group):
                raise Failed("invalid created group")
            self.blood("ingress", GROUP_ID=self.group(vpc, group, False))
            if managed:
                self.reference("ingress", GROUP_ID=group, VPC_ID=vpc, RUN_TAG=self.tag["Value"])
        finally:
            self.cleaning = True
            owned = self.group(vpc, group, True)
            self.aws("ec2", "delete-security-group", "--group-id", owned)
            if managed:
                self.reference("ingress-deleted", GROUP_ID=owned, VPC_ID=vpc, RUN_TAG=self.tag["Value"])

    def instances(self, fixtures, *, managed=False):
        template, version = fixtures["TEMPLATE_ID"], fixtures["TEMPLATE_VERSION"]
        if not re.fullmatch(r"lt-[a-f0-9]+", template) or not re.fullmatch("[1-9][0-9]*", version):
            raise Failed("expected a pinned launch template")
        subnet = fixtures["SUBNET_ID"]
        if not re.fullmatch(r"subnet-(?:[0-9a-f]{8}|[0-9a-f]{17})", subnet):
            raise Failed("invalid test subnet")
        networks = self.aws("ec2", "describe-subnets", "--subnet-ids", subnet)["Subnets"]
        if (len(networks) != 1 or networks[0]["OwnerId"] != self.account or networks[0]["SubnetId"] != subnet
                or networks[0]["DefaultForAz"] or networks[0]["MapPublicIpOnLaunch"]
                or {"Key": "BloodAwsTest", "Value": "true"} not in networks[0].get("Tags", [])):
            raise Failed("expected a dedicated non-default test subnet")
        # Only use a dedicated operator-provided template with instance tagging.
        info = self.aws("ec2", "describe-launch-template-versions", "--launch-template-id", template,
                        "--versions", version)["LaunchTemplateVersions"]
        if len(info) != 1 or not info[0]["LaunchTemplateName"].startswith("blood-aws-it-"):
            raise Failed("unverified launch template")
        data = info[0]["LaunchTemplateData"]
        if (data.get("DisableApiTermination") or data.get("DisableApiStop")
                # EC2 may return an empty UserData string for an unset launch script.
                or data.get("UserData", "") != ""
                or any(key in data for key in ("IamInstanceProfile", "NetworkInterfaces", "InstanceMarketOptions",
                                               "SecurityGroupIds", "SecurityGroups"))
                or any(b.get("Ebs", {}).get("DeleteOnTermination") is not True for b in data.get("BlockDeviceMappings", []))
                or not any(s["ResourceType"] == "instance" and {"Key": "BloodAwsTest", "Value": "true"} in s["Tags"]
                           for s in data.get("TagSpecifications", []))):
            raise Failed("unsafe launch template")
        if managed:
            ec2_fixture.check_template(self, fixtures, info[0])
            ec2_fixture.check_network(self, fixtures, networks[0])
            ec2_fixture.check_empty(self, fixtures)
            ec2_fixture.dry_run(self, fixtures)
        self.checkpoint()
        try:
            self.blood("launch", **fixtures)
        finally:
            # Resolve by the original client token even if RunInstances lost its reply.
            # Neither a failed comparison nor cancellation may skip termination.
            self.cleaning = True
            instance = self.find_instance(fixtures, managed)
            instance_id = instance["InstanceId"]
            try:
                if managed:
                    self.reference("instance", INSTANCE_ID=instance_id, **fixtures)
            finally:
                self.terminate(instance_id, fixtures, managed)

    def find_instance(self, fixtures, managed):
        expected = dict(ClientToken=self.id, SubnetId=fixtures["SUBNET_ID"])
        tags = {"BloodAwsTest": "true"}
        if managed:
            expected.update(VpcId=fixtures["VPC_ID"], ImageId=fixtures["AMI_ID"], InstanceType="t3.nano")
            tags["Namespace"] = self.id[:12]
        # EC2 can publish the reservation, instance and ownership tags at
        # different times. Retry incomplete observations, never a conflict.
        for page in self.ec2_observations("describe-instances", f"Name=client-token,Values={self.id}"):
            reservations = page.get("Reservations", [])
            if len(reservations) > 1:
                raise Failed("ambiguous launch, reconcile by client token")
            if not reservations:
                continue
            reservation = reservations[0]
            owner = reservation.get("OwnerId")
            instances = reservation.get("Instances", [])
            if (owner is not None and owner != self.account) or len(instances) > 1:
                raise Failed("unverified instance reservation")
            if not instances:
                continue
            instance = instances[0]
            if "InstanceId" in instance:
                # A later response must identify the same instance.
                expected.setdefault("InstanceId", instance["InstanceId"])
            if any(key in instance and instance[key] != value for key, value in expected.items()):
                raise Failed("unverified instance")
            observed = {}
            for tag in instance.get("Tags", []):
                key = tag["Key"]
                if key in tags:
                    if key in observed or tag.get("Value") != tags[key]:
                        raise Failed("unexpected instance ownership")
                    observed[key] = tag["Value"]
            if owner is None or not instance.get("InstanceId") or expected.keys() - instance.keys() or observed != tags:
                continue
            if managed and not re.fullmatch(r"i-[a-f0-9]{17}", instance["InstanceId"]):
                raise Failed("unexpected instance identity")
            return instance
        raise Failed("unconfirmed launch, reconcile by client token")

    def terminate(self, instance_id, fixtures, managed):
        try:
            self.blood("terminate", INSTANCE_ID=instance_id)
        except Failed:
            if not managed:
                raise
            # A failed decoder can obscure a committed termination. Use the
            # same restricted session, and preserve the original test failure.
            current = self.find_instance(fixtures, managed)
            if current["InstanceId"] != instance_id:
                raise Failed("instance changed during cleanup")
            if current["State"]["Name"] not in ("shutting-down", "terminated"):
                self.aws("ec2", "terminate-instances", "--instance-ids", instance_id)
            self.wait_terminated(instance_id, fixtures, managed)
            raise
        self.wait_terminated(instance_id, fixtures, managed)

    def wait_terminated(self, instance_id, fixtures, managed):
        self.aws("ec2", "wait", "instance-terminated", "--instance-ids", instance_id, timeout=300)
        if managed:
            self.reference("instance-terminated", INSTANCE_ID=instance_id)
            ec2_fixture.check_empty(self, fixtures, after=True)


def configure(argv):
    parser = argparse.ArgumentParser(description=__doc__, allow_abbrev=False)
    parser.add_argument("--live", action="store_true")
    parser.add_argument("--scenario", choices=sorted(SCENARIOS), default="inventory")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--warptech-fixtures", action="store_true", help="use a disposable Terraform fixture role")
    mode.add_argument("--warptech", action="store_true", help="use only the pinned restricted deployment")
    for option in ("profile", "region", "account-id", "role", "namespace"):
        parser.add_argument("--" + option)
    parser.add_argument("--allow-writes", action="store_true", help="allow billable disposable writes and cleanup")
    parser.add_argument("--curl-lib-dir", help="absolute trusted directory containing libcurl.so.4 for the Blood probe")
    args = parser.parse_args(argv)
    if not args.live:
        if argv:
            parser.error("scenario execution requires --live")
        return args
    if args.curl_lib_dir is not None:
        path = Path(args.curl_lib_dir)
        if (not path.is_absolute() or re.search(r"[:;$]", args.curl_lib_dir)
                or not (path / "libcurl.so.4").is_file()):
            parser.error("expected one absolute trusted libcurl directory with the curl backend")
    args.managed = None
    args.echo = args.warptech_fixtures and args.scenario == "lambda" and args.allow_writes
    if not args.echo and args.allow_writes != (args.scenario in WRITES):
        parser.error("only write scenarios require --allow-writes")
    if args.warptech_fixtures:
        if (any((args.profile, args.region, args.account_id, args.role, args.namespace))
                or args.scenario not in GROUPS):
            parser.error("fixture runs require a supported scenario, pinned region, role and curl")
        load_deployment(args)
    elif args.warptech:
        if (any((args.profile, args.region, args.account_id, args.role, args.namespace))
                or args.scenario not in ("inventory", "storage")):
            parser.error("Warp Tech supports only curl inventory and storage in the pinned region")
        deployment = Path.home() / ".local/state/blood-aws/warptech/deployment.tfvars.json"
        settings = json.loads(deployment.read_text())
        args.account_id, args.namespace = settings["account_id"], settings["namespace"]
        args.profile, args.region, args.role = "blood-aws-test", "us-west-1", "BloodAwsIntegrationTest"
    elif (not all((args.region, args.account_id, args.role, args.profile))
          or args.profile in ("warptech", "default", "blood-aws-test") or args.role.startswith("AWSReservedSSO_")):
        parser.error("provide a dedicated test --profile, --region, --account-id and --role")
    if not re.fullmatch(r"[0-9]{12}", args.account_id) or not re.fullmatch(r"[A-Za-z0-9+=,.@_-]{1,64}", args.role):
        parser.error("invalid account or role")
    if not re.fullmatch(r"(af|ap|ca|eu|il|me|mx|sa|us)-[a-z]+-[0-9]+", args.region):
        parser.error("expected a commercial region")
    if args.scenario.startswith("storage") and args.region == "us-east-1":
        parser.error("bucket creation disallowed in us-east-1")
    if (args.warptech or args.warptech_fixtures) and not args.namespace:
        parser.error("missing namespace")
    if args.namespace is not None and not re.fullmatch("[a-f0-9]{12}", args.namespace):
        parser.error("invalid namespace")
    return args


def selected(group, scenario):
    return group == scenario or (group == "storage" and scenario == "storage-extended")


def execute(run, scenario, rows, results, *, managed=None, echo=False):
    pending = {}
    for shape, (group, *keys) in rows.items():
        if not selected(group, scenario):
            continue
        if managed is not None:
            if scenario == "lambda" and shape.split("#")[1] in ADVANCED_LAMBDA:
                results[shape] = "skip: advanced Lambda fixture"
                continue
            fixtures = {k: managed.get(k, "") for k in keys}
            if echo and shape == "com.amazonaws.lambda#Invoke":
                fixtures.update(LAMBDA_ECHO=managed["LAMBDA_FUNCTION"], LAMBDA_QUALIFIER=managed["LAMBDA_QUALIFIER"])
        else:
            fixtures = {k: os.environ.get("SDK_FIXTURE_" + k, "") for k in keys}
        missing = [key for key, value in fixtures.items() if not value.strip()]
        if missing:
            results[shape] = "skip: missing " + ", ".join(missing)
        else:
            pending[shape] = fixtures
    if not pending:
        raise Failed("no runnable operations with these fixtures")
    run.inventory("GetCallerIdentity")
    results["com.amazonaws.sts#GetCallerIdentity"] = "pass"
    if scenario in ("inventory", "ec2-inventory", "tables", "lambda"):
        for shape, fixtures in pending.items():
            operation = shape.split("#")[1]
            if operation == "GetCallerIdentity":
                continue
            try:
                if scenario in ("inventory", "ec2-inventory", "tables"):
                    run.inventory(operation)
                else:
                    receipt = run.blood("lambda", OPERATION=operation, **fixtures)
                    if operation == "Invoke" and echo:
                        if receipt != f'"echo-{run.id}"'.encode():
                            raise Failed("missing or incorrect Lambda echo receipt")
                        run.echo_verified = True
                results[shape] = "pass"
            except Failed:
                results[shape] = "fail"
                if run.cancelled:
                    raise
        return

    fixtures = next(iter(pending.values()))
    if scenario.startswith("storage"):
        run.extended = scenario == "storage-extended"
        run.execute()
    elif scenario == "instances":
        if managed is not None:
            fixtures.update({key: managed[key] for key in ("VPC_ID", "AMI_ID", "GROUP_ID", "AZ")})
        run.instances(fixtures, managed=managed is not None)
    elif scenario == "ingress":
        vpc = fixtures["VPC_ID"]
        if not re.fullmatch("vpc-(?:[0-9a-f]{8}|[0-9a-f]{17})", vpc):
            raise Failed("invalid test VPC")
        run.ingress(vpc, managed=managed is not None)
    elif scenario == "kms":
        mac = run.blood("kms", **fixtures)
        run.reference("kms", mac, **fixtures)
    elif scenario == "secretsmanager":
        run.secret()
    elif scenario == "ses":
        run.blood(scenario, **fixtures)
    else:
        run.blood(next(iter(pending)).split("#")[1], **fixtures)
    if run.cancelled:
        raise Failed("cancelled")
    for shape in pending:
        results[shape] = "pass"


def main(argv):
    args = configure(argv)
    rows = registry()
    if not args.live:
        print(f"Registered {len(rows) - len(SYNTHETIC)} live operations and {len(SYNTHETIC)} synthetic operations. No AWS calls.")
        return 0
    backend = "curl"
    (ROOT / "target").mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=ROOT / "target") as directory:
        return run_live(args, rows, backend, Path(directory))


def run_live(args, rows, backend, directory):
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    dirty = bool(subprocess.check_output(["git", "status", "--porcelain"], cwd=ROOT))
    build_id = verified_build(ROOT, backend, directory)
    run = Live(args.region, args.account_id, backend, session(args), args.namespace or "")
    run.probe_dir = directory
    run.curl_lib_dir = args.curl_lib_dir
    for sig in (signal.SIGINT, signal.SIGTERM, signal.SIGHUP):
        signal.signal(sig, run.cancel)
    results = {shape: "skip: scenario not selected" for shape in rows}
    report = ROOT / "target" / f"conformance-{args.scenario}-{run.id}.json"
    print(f"{args.scenario} run {run.id} in {args.region} using {backend}", flush=True)
    try:
        execute(run, args.scenario, rows, results, managed=args.managed, echo=args.echo)
    except (Failed, KeyError, IndexError, ValueError, TypeError) as exc:
        for shape, row in rows.items():
            if selected(row[0], args.scenario) and results[shape].startswith("skip: scenario"):
                results[shape] = "fail: scenario incomplete"
        if isinstance(exc, Failed):
            if args.scenario == "ses" and str(exc) == "SES MessageRejected":
                results["com.amazonaws.ses#SendEmail"] = "fail: SES MessageRejected"
            print(str(exc), file=sys.stderr)
        else:
            print("Malformed fixture or service response", file=sys.stderr)
        return 1
    finally:
        report.write_text(json.dumps(dict(commit=revision, dirty=dirty, region=args.region, backend=backend,
                                          build_id=build_id, scenario=args.scenario, echo_verified=run.echo_verified,
                                          results=results), indent=2) + "\n")
        print(f"{sum(status == 'pass' for status in results.values())}/{len(rows)} operations passed this run. {report}")
    return int(run.cancelled or any(status.startswith("fail") for status in results.values()))


if __name__ == "__main__":
    try:
        sys.exit(main(sys.argv[1:]))
    except (Failed, OSError, ValueError, KeyError, subprocess.SubprocessError) as exc:
        sys.exit(str(exc) if isinstance(exc, Failed) else "Conformance configuration failed")
