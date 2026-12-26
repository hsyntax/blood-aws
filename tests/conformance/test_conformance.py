"""Offline tests for registration, session isolation, reconciliation and reporting."""
from contextlib import redirect_stderr, redirect_stdout
from io import StringIO
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import Mock, call, patch

import conformance as c
import conformance_build as build
from conformance_report import summarize

ACCOUNT = "123456789012"
REGION = "us-west-1"
ARGS = ["--live", "--account-id", ACCOUNT, "--role", "Test", "--profile", "test", "--region", REGION]
VPC = "vpc-12345678"
GROUP = "sg-12345678"


class Conformance(unittest.TestCase):
    def setUp(self):
        self.run_fixture = c.Live(REGION, ACCOUNT, "curl", {"PATH": "/bin"})
        self.rows = c.registry()

    def test_registry_drift_and_duplicate_ids_fail(self):
        with self.assertRaises(c.Failed):
            c.unique([("same", []), ("same", [])])
        for change in ("missing", "stale", "misbound", "fixture", "dispatch"):
            rows = self.rows.copy()
            if change == "missing":
                rows.pop(next(iter(rows)))
            elif change == "stale":
                rows["demo#Missing"] = ["storage"]
            elif change == "fixture":
                rows["com.amazonaws.lambda#GetAlias"] = ["lambda", "LAMBDA_FUNCTION"]
            elif change == "dispatch":
                rows["com.amazonaws.ec2#TerminateInstances"] = ["inventory"]
            else:
                rows["com.amazonaws.kms#GenerateMac"] = ["inventory"]
            with patch.object(c, "REGISTRY", Mock(read_text=lambda: json.dumps(rows))), self.assertRaises(c.Failed):
                c.registry()

    def test_ec2_inventory_is_separate_and_read_only(self):
        run = self.run_fixture
        run.inventory = Mock()
        results = {}
        c.execute(run, "ec2-inventory", self.rows, results)
        operations = ["DescribeNetworkInterfaces", "DescribeRouteTables", "DescribeSubnets",
                      "DescribeVolumes", "DescribeVpcs"]
        self.assertEqual(run.inventory.call_args_list, [call("GetCallerIdentity"), *map(call, operations)])
        self.assertEqual(results, {"com.amazonaws.sts#GetCallerIdentity": "pass",
                                   **{"com.amazonaws.ec2#" + op: "pass" for op in operations}})
        with redirect_stderr(StringIO()), self.assertRaises(SystemExit):
            c.configure(["--live", "--warptech", "--scenario", "ec2-inventory"])

    def test_ssm_synthetic_probes_match_the_offline_go_client(self):
        cases = json.loads((c.ROOT / "tests/interop/fixtures/ssm_protocol_vectors.json").read_text())["cases"]
        registered = {key for key in self.rows if key.startswith("com.amazonaws.ssm#")}
        self.assertEqual(registered, {"com.amazonaws.ssm#" + case["operation"] for case in cases})
        for shape in registered:
            self.assertEqual(self.rows[shape], ["synthetic"])
        with redirect_stderr(StringIO()), self.assertRaises(SystemExit):
            c.configure(ARGS + ["--scenario", "ssm", "--allow-writes"])

    def test_offline_default_and_write_guards(self):
        with patch.object(c, "session") as credentials, redirect_stderr(StringIO()), redirect_stdout(StringIO()):
            self.assertEqual(c.main([]), 0)
            for args in (["--scenario", "storage"], ARGS + ["--allow-writes"],
                         ["--live", "--warptech", "--experimental-native"],
                         ["--live", "--warptech", "--region", "us-east-1"],
                         ["--live", "--warptech", "--scenario", "storage-extended", "--allow-writes"],
                         ARGS + ["--role", "AWSReservedSSO_AdministratorAccess_test"],
                         ARGS + ["--scenario", "storage", "--region", "us-east-1", "--allow-writes"]):
                with self.assertRaises(SystemExit):
                    c.main(args)
            for scenario in c.WRITES:
                with self.assertRaises(SystemExit):
                    c.main(ARGS + ["--scenario", scenario])
            credentials.assert_not_called()

    def test_temporary_credentials_and_exact_role_only(self):
        creds = dict(AccessKeyId="key", SecretAccessKey="secret", SessionToken="temporary")
        for role in ["Test", "TestOther"]:
            arn = f"arn:aws:sts::{ACCOUNT}:assumed-role/{role}/session"
            with patch.dict(os.environ, AWS_ENDPOINT_URL="foreign", AWS_PROFILE="admin", AWS_ACCESS_KEY_ID="admin"), \
                    patch.object(c, "invoke", side_effect=[json.dumps(creds), json.dumps({"Arn": arn})]) as child:
                if role == "Test":
                    self.assertEqual(c.session(c.configure(ARGS))["AWS_SESSION_TOKEN"], "temporary")
                else:
                    with self.assertRaises(c.Failed):
                        c.session(c.configure(ARGS))
                for request in child.call_args_list:
                    self.assertNotIn("admin", str(request))
                    self.assertNotIn("foreign", str(request))
                    self.assertNotIn("secret", str(request.args[1]))
        with patch.object(c, "invoke", return_value="{}"), self.assertRaises(c.Failed):
            c.session(c.configure(ARGS))

    def test_managed_roles_are_pinned(self):
        namespace = "a" * 12
        args = ["--live", "--warptech-fixtures", "--scenario", "storage-extended", "--allow-writes"]
        role = f"BloodAws-{namespace}-storage"
        pins = dict(namespace=namespace, account_id=ACCOUNT)
        meta = dict(**pins, fixtures={}, roles={"storage": f"arn:aws:iam::{ACCOUNT}:role/{role}"}, region=REGION)
        with patch.object(Path, "read_text", return_value=json.dumps(pins)), redirect_stderr(StringIO()):
            for wrong in [dict(namespace="b" * 12), dict(account_id="1" * 12), dict(region="us-east-1"), dict(roles={})]:
                with patch.object(c, "invoke", return_value=json.dumps({**meta, **wrong})), self.assertRaises(c.Failed):
                    c.configure(args)
            with patch.object(c, "invoke", return_value=json.dumps(meta)):
                for override in [["--profile", "admin"], ["--region", REGION], ["--experimental-native"],
                                 ["--warptech"], ["--scenario", "inventory"]]:
                    with self.assertRaises(SystemExit):
                        c.configure(args + override)
                configuration = c.configure(args)
        creds = dict(AccessKeyId="key", SecretAccessKey="secret", SessionToken="temporary")
        for session in ("blood-aws-storage", "other"):
            identity = dict(Arn=f"arn:aws:sts::{ACCOUNT}:assumed-role/{role}/{session}")
            with patch.object(c, "invoke", side_effect=[json.dumps(creds), json.dumps(identity)]) as child:
                if session == "other":
                    with self.assertRaises(c.Failed):
                        c.session(configuration)
                else:
                    env = c.session(configuration)
                    self.assertNotIn("AWS_PROFILE", env)
                    self.assertIn("assume-role", child.call_args_list[0].args[1])
                    self.assertEqual(env["AWS_SESSION_TOKEN"], "temporary")

    def test_managed_fixtures_ignore_environment_and_isolate_echo(self):
        fixtures = {k: "fixture" for row in self.rows.values() if row[0] == "lambda" for k in row[1:]}
        for echo in (True, False):
            run = Mock(cancelled=False, id="a" * 32, echo_verified=False)
            run.blood.side_effect = lambda phase, **kw: f'"echo-{run.id}"'.encode() if "LAMBDA_ECHO" in kw else b""
            results = {}
            with patch.dict(os.environ, SDK_FIXTURE_LAMBDA_FUNCTION="foreign", SDK_FIXTURE_LAMBDA_ECHO="foreign"):
                c.execute(run, "lambda", self.rows, results, managed=fixtures, echo=echo)
            self.assertEqual(run.blood.call_count, 31)
            self.assertEqual(run.echo_verified, echo)
            self.assertEqual(results["com.amazonaws.lambda#Invoke"], "pass")
            self.assertEqual(sum(s.startswith("skip: advanced") for s in results.values()), 10)
            self.assertIn("skip: advanced", results["com.amazonaws.lambda#GetLayer"])
            for request in run.blood.call_args_list:
                self.assertNotIn("foreign", str(request))
                self.assertEqual("LAMBDA_ECHO" in request.kwargs, echo and request.kwargs["OPERATION"] == "Invoke")
        with patch.dict(os.environ, SDK_FIXTURE_SES_SOURCE="foreign"), self.assertRaises(c.Failed):
            c.execute(run, "ses", self.rows, {}, managed={})

    def test_echo_requires_exact_receipt_from_this_run(self):
        for receipt in (b"", b'"echo-other"', b'"echo-' + b"a" * 32 + b'"\n'):
            run = Mock(cancelled=False, id="a" * 32, echo_verified=False)
            run.blood.return_value = receipt
            results = {}
            c.execute(run, "lambda", self.rows, results, echo=True,
                      managed={"LAMBDA_FUNCTION": "sample", "LAMBDA_QUALIFIER": "probe"})
            self.assertEqual(results["com.amazonaws.lambda#Invoke"], "fail")
            self.assertFalse(run.echo_verified)

    def test_curl_override_stays_with_blood(self):
        with tempfile.TemporaryDirectory() as directory, redirect_stderr(StringIO()):
            (Path(directory) / "libcurl.so.4").touch()
            for path in ["", ".", directory + ":/tmp", directory + ";/tmp"]:
                with self.assertRaises(SystemExit):
                    c.configure(ARGS + ["--curl-lib-dir", path])
            with self.assertRaises(SystemExit):
                c.configure(ARGS + ["--experimental-native", "--curl-lib-dir", directory])
            run = self.run_fixture
            run.curl_lib_dir = c.configure(ARGS + ["--curl-lib-dir", directory]).curl_lib_dir
            self.assertEqual(run.probe_environment("s3")["LD_LIBRARY_PATH"], directory)
            self.assertNotIn("LD_LIBRARY_PATH", run.env)
            with patch.object(c.subprocess, "run") as reference:
                run.reference("s3")
                self.assertNotIn("LD_LIBRARY_PATH", reference.call_args.kwargs["env"])

    def test_ses_rejection_is_redacted_and_fails(self):
        for stderr, expected in [(b"sender@example.org", "ses failed"),
                                 (b"sender@example.org\nSES MessageRejected\n", "SES MessageRejected")]:
            error = c.subprocess.CalledProcessError(1, ["probe"], stderr=stderr)
            with patch.object(c.subprocess, "run", side_effect=error), self.assertRaises(c.Failed) as caught:
                self.run_fixture.blood("ses", SES_SOURCE="sender@example.org")
            self.assertEqual(str(caught.exception), expected)

    def test_inventory_mismatch_or_missing_output_fails(self):
        run = self.run_fixture
        run.blood = Mock(return_value=b"a" * 64 + b"\n")
        run.reference = Mock(return_value=b"b" * 64 + b"\n")
        with self.assertRaises(c.Failed):
            run.inventory("ListFunctions")
        run.blood.return_value = run.reference.return_value = b""
        with self.assertRaises(c.Failed):
            run.inventory("ListFunctions")

    def test_lambda_skip_and_failure_are_distinct(self):
        run = Mock(cancelled=False)
        run.blood.side_effect = lambda phase, **kw: self.reject() if kw["OPERATION"] == "ListLayers" else None
        results = {}
        with patch.dict(os.environ, {}, clear=True):
            c.execute(run, "lambda", self.rows, results)
        self.assertEqual(results["com.amazonaws.lambda#ListLayers"], "fail")
        self.assertEqual(results["com.amazonaws.lambda#ListEventSourceMappings"], "pass")
        self.assertIn("missing LAMBDA_FUNCTION", results["com.amazonaws.lambda#GetAlias"])
        self.assertFalse(any(req.kwargs["OPERATION"] == "Invoke" for req in run.blood.call_args_list))

    def reject(self):
        raise c.Failed("ambiguous dispatch")

    def test_tables_inventory_is_separate_from_restricted_storage_and_default_inventory(self):
        run = Mock(cancelled=False)
        results = {}
        c.execute(run, "tables", self.rows, results)
        self.assertEqual(run.inventory.call_args_list, [call("GetCallerIdentity"), call("ListTables")])
        self.assertEqual(results["com.amazonaws.dynamodb#ListTables"], "pass")
        for scenario in ("inventory", "storage", "storage-extended"):
            self.assertFalse(c.selected("tables", scenario))

    def test_extended_table_checks_creation_receipt_and_ownership_before_removal(self):
        run = self.run_fixture
        run.extended = True
        table_id = "11111111-2222-3333-4444-555555555555"
        run.blood = Mock(return_value=b"malformed")
        with self.assertRaises(c.Failed):
            run.create_table()
        self.assertIsNone(run.table_id)
        run.blood.return_value = (table_id + "\n").encode()
        run.create_table()
        run.blood.assert_called_with("create-table", TABLE_TAG=run.tag["Value"])
        self.assertEqual(run.table_id, table_id)
        run.blood.reset_mock()
        run.check_table = Mock(side_effect=c.Failed("unverified"))
        run.aws = Mock()
        with self.assertRaises(c.Failed):
            run.delete_table()
        run.blood.assert_not_called()
        run.aws.assert_not_called()
        run.check_table = Mock()
        run.delete_table()
        run.blood.assert_called_once_with("delete-table", TABLE_TAG=run.tag["Value"], TABLE_ID=table_id)
        run.aws.assert_called_once_with("dynamodb", "wait", "table-not-exists", "--table-name", run.name, timeout=90)

    def test_bucket_lifecycle_keeps_an_independent_ownership_check(self):
        run = self.run_fixture
        run.blood = Mock()
        run.aws = Mock(return_value={"TagSet": []})
        run.create_bucket()
        with self.assertRaises(c.Failed):
            run.delete_bucket()
        run.blood.assert_called_once_with("create-bucket", BUCKET_TAG=run.tag["Value"])
        run.aws.assert_called_once_with("s3api", "get-bucket-tagging", "--bucket", run.name,
                                        "--expected-bucket-owner", ACCOUNT)
        run.aws.return_value = {"TagSet": [run.tag]}
        run.delete_bucket()
        run.blood.assert_called_with("delete-bucket", BUCKET_TAG=run.tag["Value"])

    def test_storage_reconciliation_order_and_cleanup_failure(self):
        run = self.run_fixture
        run.extended = True
        run.reference = Mock()
        run.check_bucket = Mock()
        run.aws = Mock(return_value={"IsTruncated": False})
        run.blood = Mock(side_effect=c.Failed("lost reply"))
        with patch.object(c.Run, "sdk"), patch.object(c.Run, "delete_bucket") as delete:
            with self.assertRaises(c.Failed):
                run.sdk("s3")
            with self.assertRaises(c.Failed):
                run.delete_bucket()
            delete.assert_not_called()
            self.assertEqual(run.blood.call_args_list, [call("s3-extended"), call("clean-s3-extended")])
            self.assertEqual(run.check_bucket.call_count, 2)

    def test_missing_multipart_permission_still_allows_basic_cleanup(self):
        run = self.run_fixture
        run.extended = True
        run.reference = run.check_bucket = Mock()
        run.aws = Mock(side_effect=c.Failed("denied"))
        run.blood = Mock()
        with patch.object(c.Run, "sdk"), patch.object(c.Run, "delete_bucket") as delete:
            with self.assertRaises(c.Failed):
                run.sdk("s3")
            run.delete_bucket()
            run.blood.assert_not_called()
            delete.assert_called_once()

    def secret_fixture(self):
        run = self.run_fixture
        arn = f"arn:aws:secretsmanager:{REGION}:{ACCOUNT}:secret:{run.name}-Abc123"
        info = dict(Name=run.name, ARN=arn, VersionIdsToStages={run.id: ["AWSCURRENT"]})
        saved = dict(Name=run.name, ARN=arn, VersionId=run.id, VersionStages=["AWSCURRENT"],
                     SecretString=run.name + " π")
        return info, saved

    def test_secret_timeout_recovers_exact_version_once_and_preserves_failure(self):
        run = self.run_fixture
        info, saved = self.secret_fixture()
        arn = info["ARN"]
        run.inventory = Mock()

        def timeout(phase):
            self.assertEqual(phase, "secretsmanager")
            run.cancel()
            raise c.Failed("probe timed out")

        run.blood = Mock(side_effect=timeout)
        run.aws = Mock(side_effect=[c.Failed("not yet visible"), dict(info, VersionIdsToStages={}),
                                    info, c.Failed("read timeout"), info, saved, c.Failed("lost deletion")])
        run.reference = Mock()
        results = {}
        with patch.object(c.time, "sleep"), self.assertRaisesRegex(c.Failed, "probe timed out"):
            c.execute(run, "secretsmanager", self.rows, results)
        self.assertTrue(run.cleaning)
        self.assertNotIn("com.amazonaws.secretsmanager#CreateSecret", results)
        run.blood.assert_called_once_with("secretsmanager")
        describe = call("secretsmanager", "describe-secret", "--secret-id", run.name)
        pinned = call("secretsmanager", "describe-secret", "--secret-id", arn)
        read = call("secretsmanager", "get-secret-value", "--secret-id", arn,
                    "--version-id", run.id, "--version-stage", "AWSCURRENT")
        delete = call("secretsmanager", "delete-secret", "--secret-id", arn, "--force-delete-without-recovery")
        self.assertEqual(run.aws.call_args_list, [describe, describe, pinned, read, pinned, read, delete])
        run.reference.assert_called_once_with("secretsmanager")

    def test_secret_recovery_after_lost_put_requires_both_pinned_values(self):
        run = self.run_fixture
        info, saved = self.secret_fixture()
        next_id = run.id + "-next"
        info["VersionIdsToStages"] = {run.id: ["AWSPREVIOUS"], next_id: ["AWSCURRENT"]}
        previous = dict(saved, VersionStages=["AWSPREVIOUS"])
        current = dict(saved, VersionId=next_id, SecretString=run.name + " π next")
        run.reference = Mock()
        for replies in ([info, saved], [info, previous, dict(current, SecretString="foreign")],
                        [info, previous, dict(current, VersionId=run.id)]):
            run.aws = Mock(side_effect=replies)
            with self.assertRaisesRegex(c.Failed, "unverified test secret"):
                run.recover_secret()
            self.assertFalse(any(req.args[1] == "delete-secret" for req in run.aws.call_args_list))
        run.aws = Mock(side_effect=[info, previous, current, {}])
        run.recover_secret()
        arn = info["ARN"]
        self.assertEqual(run.aws.call_args_list, [
            call("secretsmanager", "describe-secret", "--secret-id", run.name),
            call("secretsmanager", "get-secret-value", "--secret-id", arn,
                 "--version-id", run.id, "--version-stage", "AWSPREVIOUS"),
            call("secretsmanager", "get-secret-value", "--secret-id", arn,
                 "--version-id", next_id, "--version-stage", "AWSCURRENT"),
            call("secretsmanager", "delete-secret", "--secret-id", arn, "--force-delete-without-recovery"),
        ])
        run.reference.assert_called_once_with("secretsmanager")

    def test_secret_recovery_refuses_ambiguous_or_foreign_secrets(self):
        run = self.run_fixture
        info, saved = self.secret_fixture()
        other = info["ARN"][:-6] + "Xyz789"
        run.blood = Mock(side_effect=c.Failed("probe failed"))
        run.reference = Mock()
        for replies in ([dict(info, Name="foreign")], [dict(info, ARN=info["ARN"].replace(ACCOUNT, "123"))],
                        [dict(info, ARN=info["ARN"] + "x")], [dict(info, VersionIdsToStages={"other": ["AWSCURRENT"]})],
                        [dict(info, VersionIdsToStages={run.id: ["AWSCURRENT"], "other": ["AWSPREVIOUS"]})],
                        [dict(info, VersionIdsToStages={}), dict(info, ARN=other)],
                        [info, dict(saved, ARN=other)], [info, dict(saved, VersionId="other")],
                        [info, dict(saved, VersionStages=["AWSPREVIOUS"])], [info, dict(saved, SecretBinary="other")],
                        [info, dict(saved, SecretString="private")]):
            run.aws = Mock(side_effect=replies)
            with patch.object(c.time, "sleep"), redirect_stderr(StringIO()) as err, \
                    self.assertRaisesRegex(c.Failed, "probe failed"):
                run.secret()
            self.assertIn("cleanup unconfirmed", err.getvalue())
            self.assertNotIn("private", err.getvalue())
            self.assertFalse(any(req.args[1] == "delete-secret" for req in run.aws.call_args_list))
        run.reference.assert_not_called()

    def test_secret_cleanup_checks_absence_without_replaying_deletion(self):
        info, _ = self.secret_fixture()
        for failed, deleted, denied in [(False, False, False), (True, True, False), (True, False, False),
                                        (True, False, True)]:
            run = self.run_fixture
            run.blood = Mock(side_effect=c.Failed("lost") if failed else None)
            run.aws = Mock(return_value=dict(info, DeletedDate="pending"),
                           side_effect=None if deleted else c.Failed("lookup failed"))
            run.reference = Mock(side_effect=c.Failed("denied") if denied else None)
            with patch.object(c.time, "sleep"), redirect_stderr(StringIO()) as err:
                if failed:
                    with self.assertRaisesRegex(c.Failed, "lost"):
                        run.secret()
                else:
                    run.secret()
                    run.aws.assert_not_called()
            self.assertEqual("cleanup unconfirmed" in err.getvalue(), denied)
            self.assertTrue(all(req.args[1] == "describe-secret" for req in run.aws.call_args_list))
            run.reference.assert_called_once_with("secretsmanager")

    def test_group_ownership_and_cleanup_after_lost_grant(self):
        for fault in ("lost", "foreign", "attached", "other rule"):
            run = c.Live(REGION, ACCOUNT, "curl", {})
            row = dict(GroupName=run.name, OwnerId=ACCOUNT, VpcId=VPC, Tags=[run.tag], GroupId=GROUP, IpPermissions=[])
            deleted = []
            def aws(service, op, *args, **kwargs):
                if op == "describe-vpcs":
                    return {"Vpcs": [dict(OwnerId=ACCOUNT, IsDefault=False, Tags=[dict(Key="BloodAwsTest", Value="true")])]}
                if op == "create-security-group":
                    return {"GroupId": GROUP}
                if op == "describe-security-groups":
                    if run.cleaning and fault == "foreign":
                        row["Tags"] = []
                    if run.cleaning and fault == "other rule":
                        row["IpPermissions"] = [{"IpProtocol": "-1"}]
                    return {"SecurityGroups": [row]}
                if op == "describe-network-interfaces":
                    return {"NetworkInterfaces": [{}] if run.cleaning and fault == "attached" else []}
                self.assertEqual(op, "delete-security-group")
                deleted.append(args[-1])
            run.aws = aws
            run.blood = Mock(side_effect=c.Failed("lost"))
            with patch.object(c.time, "sleep"), self.assertRaises(c.Failed):
                run.ingress(VPC)
            self.assertEqual(deleted, [GROUP] if fault == "lost" else [])

    def test_lost_group_create_retries_missing_tags_and_pins_first_id(self):
        for changed in (False, True):
            run = c.Live(REGION, ACCOUNT, "curl", {})
            vpc = dict(OwnerId=ACCOUNT, IsDefault=False, Tags=[dict(Key="BloodAwsTest", Value="true")])
            row = dict(GroupName=run.name, OwnerId=ACCOUNT, VpcId=VPC, GroupId=GROUP, IpPermissions=[])
            complete = dict(row, Tags=[run.tag], GroupId="sg-87654321" if changed else GROUP)
            run.aws = Mock(side_effect=[{"Vpcs": [vpc]}, c.Failed("lost create"), c.Failed("timeout"),
                                        {"SecurityGroups": []}, {"SecurityGroups": [row]},
                                        {"SecurityGroups": [complete]}, {"NetworkInterfaces": []}, {}])
            with patch.object(c.time, "sleep"), self.assertRaisesRegex(c.Failed, "mismatch" if changed else "lost create"):
                run.ingress(VPC)
            deletes = [req for req in run.aws.call_args_list if req.args[1] == "delete-security-group"]
            self.assertEqual(deletes, [] if changed else [call("ec2", "delete-security-group", "--group-id", GROUP)])

    def test_managed_ingress_always_verifies_deletion(self):
        for fail in (False, True):
            run = c.Live(REGION, ACCOUNT, "curl", {}, "0123456789ab")
            vpc = dict(VpcId=VPC, OwnerId=ACCOUNT, IsDefault=False,
                       Tags=[dict(Key="BloodAwsTest", Value="true"), dict(Key="Namespace", Value=run.id[:12])])
            run.aws = Mock(side_effect=[{"Vpcs": [vpc]}, {"GroupId": GROUP}, {}])
            run.group = Mock(return_value=GROUP)
            run.blood = Mock()
            run.reference = Mock(side_effect=[c.Failed("unexpected state") if fail else None, None])
            if fail:
                with self.assertRaises(c.Failed):
                    run.ingress(VPC, managed=True)
            else:
                run.ingress(VPC, managed=True)
            self.assertEqual(run.tag["Value"][:12], run.id[:12])
            self.assertNotEqual(run.tag["Value"], run.id)
            refs = dict(GROUP_ID=GROUP, VPC_ID=VPC, RUN_TAG=run.tag["Value"])
            self.assertEqual(run.reference.call_args_list, [call("ingress", **refs), call("ingress-deleted", **refs)])
            run.aws.assert_called_with("ec2", "delete-security-group", "--group-id", GROUP)

    def test_managed_network_rejects_external_routes_and_group_rules(self):
        run = self.run_fixture
        tags = [dict(Key="BloodAwsTest", Value="true"), dict(Key="Namespace", Value=run.id[:12])]
        fixtures = dict(VPC_ID=VPC, GROUP_ID=GROUP, AZ="us-west-1a")
        subnet = dict(VpcId=VPC, Tags=tags, AvailabilityZone=fixtures["AZ"], AssignIpv6AddressOnCreation=False)
        vpc = dict(VpcId=VPC, OwnerId=ACCOUNT, IsDefault=False, Tags=tags, CidrBlock="10.254.254.0/28")
        local = dict(GatewayId="local", DestinationCidrBlock=vpc["CidrBlock"])
        for fault in ("none", "egress", "ingress", "route", "foreign"):
            with self.subTest(fault=fault):
                group = dict(GroupId=GROUP, GroupName="default", VpcId=VPC, OwnerId=ACCOUNT,
                             Tags=[] if fault == "foreign" else tags,
                             IpPermissions=[{}] if fault == "ingress" else [],
                             IpPermissionsEgress=[{}] if fault == "egress" else [])
                routes = [local, dict(GatewayId="igw-other")] if fault == "route" else [local]
                run.aws = Mock(side_effect=[{"Vpcs": [vpc]}, {"SecurityGroups": [group]},
                                            {"RouteTables": [dict(VpcId=VPC, Routes=routes)]}])
                if fault == "none":
                    c.ec2_fixture.check_network(run, fixtures, subnet)
                else:
                    with self.assertRaises(c.Failed):
                        c.ec2_fixture.check_network(run, fixtures, subnet)

    def test_managed_template_checks_pins_and_single_disposable_volume(self):
        run = self.run_fixture
        tags = [dict(Key="BloodAwsTest", Value="true"), dict(Key="Namespace", Value=run.id[:12])]
        fixtures = dict(TEMPLATE_ID="lt-abc", TEMPLATE_VERSION="1", AMI_ID="ami-abc")
        disk = dict(Encrypted=True, DeleteOnTermination=True, VolumeType="gp3", VolumeSize=8,
                    Iops=3000, Throughput=125)
        mapping = dict(DeviceName="/dev/xvda", Ebs=disk)
        data = dict(ImageId="ami-abc", InstanceType="t3.nano", MetadataOptions=dict(HttpEndpoint="disabled"),
                    CreditSpecification=dict(CpuCredits="standard"), InstanceInitiatedShutdownBehavior="terminate",
                    BlockDeviceMappings=[mapping],
                    TagSpecifications=[dict(ResourceType=t, Tags=tags) for t in ("instance", "volume")])
        version = dict(LaunchTemplateId="lt-abc", VersionNumber=1, LaunchTemplateData=data,
                       LaunchTemplateName=f"blood-aws-it-{run.id[:12]}-launch")
        c.ec2_fixture.check_template(run, fixtures, version)
        with self.assertRaises(c.Failed):
            c.ec2_fixture.check_template(run, fixtures, dict(version, VersionNumber=2))
        for change in (dict(ImageId="ami-other"), dict(MetadataOptions=dict(HttpEndpoint="enabled")),
                       dict(TagSpecifications=data["TagSpecifications"][:1]),
                       dict(BlockDeviceMappings=[mapping, mapping]),
                       dict(BlockDeviceMappings=[dict(mapping, Ebs=dict(disk, Encrypted=False))]),
                       dict(BlockDeviceMappings=[dict(mapping, Ebs=dict(disk, DeleteOnTermination=False))])):
            with self.subTest(change=change), self.assertRaises(c.Failed):
                c.ec2_fixture.check_template(run, fixtures, dict(version, LaunchTemplateData=dict(data, **change)))

    def test_managed_cleanup_requires_empty_interfaces_and_volumes(self):
        run = self.run_fixture
        fixtures = dict(SUBNET_ID="subnet-12345678")
        empty = [{"NetworkInterfaces": []}, {"Volumes": []}]
        for response in ([{"NetworkInterfaces": [{}]}, empty[1]], [empty[0], {"Volumes": [{}]}],
                         [empty[0], {"Volumes": [], "NextToken": "more"}]):
            run.aws = Mock(side_effect=response)
            with self.assertRaises(c.Failed):
                c.ec2_fixture.check_empty(run, fixtures)
            run.aws = Mock(side_effect=response + empty)
            with patch.object(c.ec2_fixture.time, "sleep") as sleep:
                c.ec2_fixture.check_empty(run, fixtures, after=True)
                sleep.assert_called_once()
        run.aws = Mock(side_effect=c.Failed("denied"))
        with self.assertRaisesRegex(c.Failed, "denied"):
            c.ec2_fixture.check_empty(run, fixtures, after=True)

    def test_launch_dry_run_accepts_only_documented_result(self):
        fixtures = dict(TEMPLATE_ID="lt-abc", TEMPLATE_VERSION="1", SUBNET_ID="subnet-12345678", GROUP_ID=GROUP)
        for code, error in [(0, b""), (254, b"(UnauthorizedOperation)"), (254, b"(DryRunOperation)")]:
            with patch.object(c.subprocess, "run", return_value=Mock(returncode=code, stderr=error)) as cli:
                if error == b"(DryRunOperation)":
                    c.ec2_fixture.dry_run(self.run_fixture, fixtures)
                else:
                    with self.assertRaises(c.Failed):
                        c.ec2_fixture.dry_run(self.run_fixture, fixtures)
                cmd = cli.call_args.args[0]
                self.assertIn("--dry-run", cmd)
                self.assertEqual(cmd[cmd.index("--count") + 1], "1")
                self.assertIn("AssociatePublicIpAddress=false", cmd[cmd.index("--network-interfaces") + 1])

    def test_managed_instance_reference_failure_still_terminates_owned_instance(self):
        run = self.run_fixture
        instance_id = "i-0123456789abcdef0"
        tags = [dict(Key="BloodAwsTest", Value="true"), dict(Key="Namespace", Value=run.id[:12])]
        fixtures = dict(TEMPLATE_ID="lt-abc", TEMPLATE_VERSION="1", SUBNET_ID="subnet-12345678",
                        AMI_ID="ami-abc", GROUP_ID=GROUP, VPC_ID=VPC, AZ="us-west-1a")
        data = dict(UserData="", TagSpecifications=[dict(ResourceType="instance", Tags=tags)])
        template = dict(LaunchTemplateName="blood-aws-it-probe", LaunchTemplateData=data)
        subnet = dict(SubnetId=fixtures["SUBNET_ID"], OwnerId=ACCOUNT, Tags=tags,
                      DefaultForAz=False, MapPublicIpOnLaunch=False)
        instance = dict(InstanceId=instance_id, ClientToken=run.id, SubnetId=fixtures["SUBNET_ID"],
                        VpcId=VPC, ImageId=fixtures["AMI_ID"], InstanceType="t3.nano", Tags=tags)

        def page(row):
            return {"Reservations": [dict(OwnerId=ACCOUNT, Instances=[row])]}

        run.aws = Mock(side_effect=[{"Subnets": [subnet]}, {"LaunchTemplateVersions": [template]},
                                    c.Failed("transient"), {"Reservations": []}, page({"InstanceId": instance_id}),
                                    page(dict(instance, Tags=[])),
                                    page(dict(instance, Tags=tags[:1])), page(instance), {}])
        run.blood = Mock()
        run.reference = Mock(side_effect=[c.Failed("comparison"), None])
        with patch.object(c.ec2_fixture, "check_template"), patch.object(c.ec2_fixture, "check_network"), \
                patch.object(c.ec2_fixture, "check_empty") as empty, patch.object(c.ec2_fixture, "dry_run"), \
                patch.object(c.time, "sleep"), self.assertRaisesRegex(c.Failed, "comparison"):
            run.instances(fixtures, managed=True)
        self.assertEqual(run.blood.call_args_list, [call("launch", **fixtures), call("terminate", INSTANCE_ID=instance_id)])
        run.reference.assert_called_with("instance-terminated", INSTANCE_ID=instance_id)
        empty.assert_called_with(run, fixtures, after=True)

    def test_managed_lookup_rejects_conflicting_observations(self):
        run = self.run_fixture
        fixtures = dict(SUBNET_ID="subnet-12345678", AMI_ID="ami-abc", VPC_ID=VPC)
        tags = [dict(Key="BloodAwsTest", Value="true"), dict(Key="Namespace", Value=run.id[:12])]
        instance = dict(InstanceId="i-0123456789abcdef0", ClientToken=run.id, SubnetId=fixtures["SUBNET_ID"],
                        VpcId=VPC, ImageId=fixtures["AMI_ID"], InstanceType="t3.nano", Tags=tags)

        def page(**changes):
            return {"Reservations": [dict(OwnerId=ACCOUNT, Instances=[dict(instance, **changes)])]}

        for conflict in (dict(page(), NextToken="more"), page(InstanceId="i-11111111111111111"),
                         page(Tags=tags + tags), page(Tags=[tags[0], dict(Key="Namespace", Value="other")]),
                         page(VpcId="other"), page(ImageId="other"), page(InstanceType="t3.large")):
            run.aws = Mock(side_effect=[page(Tags=[]), conflict, page()])
            with patch.object(c.time, "sleep"), self.assertRaises(c.Failed):
                run.find_instance(fixtures, True)
            self.assertEqual(run.aws.call_count, 2)
        run.aws = Mock(return_value=page(Tags=[]))
        with patch.object(c.time, "sleep"), self.assertRaisesRegex(c.Failed, "unconfirmed launch"):
            run.find_instance(fixtures, True)
        self.assertEqual(run.aws.call_count, 8)

    def test_termination_failure_reconciles_same_instance_without_masking_failure(self):
        for state in ("running", "shutting-down", "terminated", "different"):
            run = c.Live(REGION, ACCOUNT, "curl", {})
            run.blood = Mock(side_effect=c.Failed("lost"))
            run.find_instance = Mock(return_value=dict(InstanceId="other" if state == "different" else "i-1",
                                                       State=dict(Name=state)))
            run.aws = Mock()
            run.wait_terminated = Mock()
            with self.assertRaises(c.Failed):
                run.terminate("i-1", {}, True)
            if state == "running":
                run.aws.assert_called_once_with("ec2", "terminate-instances", "--instance-ids", "i-1")
            else:
                run.aws.assert_not_called()
            self.assertEqual(run.wait_terminated.call_count, int(state != "different"))

    def test_lost_launch_never_terminates_foreign_instance(self):
        for fault in ("lost", "tag", "token", "multiple", "account", "subnet", "default", "protected", "script"):
            run = c.Live(REGION, ACCOUNT, "curl", {})
            tags = [dict(Key="BloodAwsTest", Value="true")]
            subnet = dict(SubnetId="subnet-12345678", DefaultForAz=fault == "default", MapPublicIpOnLaunch=False,
                          OwnerId=ACCOUNT, Tags=tags)
            template = dict(LaunchTemplateName="blood-aws-it-probe",
                            LaunchTemplateData=dict(DisableApiTermination=fault == "protected", TagSpecifications=[dict(ResourceType="instance", Tags=tags)]))
            template["LaunchTemplateData"]["UserData"] = "data" if fault == "script" else ""
            instance = dict(SubnetId="other" if fault == "subnet" else subnet["SubnetId"],
                            InstanceId="i-123", ClientToken="other" if fault == "token" else run.id,
                            Tags=[dict(Key="BloodAwsTest", Value="false")] if fault == "tag" else tags)
            reply = dict(OwnerId="other" if fault == "account" else ACCOUNT,
                         Instances=[instance] * (2 if fault == "multiple" else 1))
            run.aws = Mock(side_effect=[{"Subnets": [subnet]}, {"LaunchTemplateVersions": [template]}, {"Reservations": [reply]}, {}])
            run.blood = Mock(side_effect=[c.Failed("lost"), None])
            with self.assertRaises(c.Failed):
                run.instances(dict(TEMPLATE_ID="lt-abc", TEMPLATE_VERSION="2", SUBNET_ID=subnet["SubnetId"]))
            self.assertEqual(run.blood.call_count, {"lost": 2, "default": 0, "protected": 0, "script": 0}.get(fault, 1))

    def test_summary_counts_unique_results_and_preserves_failures(self):
        identity = "com.amazonaws.sts#GetCallerIdentity"
        invoke = "com.amazonaws.lambda#Invoke"
        results = dict.fromkeys(self.rows, "skip: scenario not selected")
        results[identity] = "pass"
        report = dict(commit="abc", dirty=False, region=REGION, backend="curl", build_id="a" * 64,
                      scenario="inventory", results=results)
        echo = dict(report, scenario="lambda", echo_verified=True, results={**results, invoke: "pass"})
        summary = summarize([report, echo])
        self.assertEqual(summary["counts"]["pass"], 2)
        self.assertTrue(summary["echo_passed"])
        legacy = dict(echo, echo=True)
        del legacy["build_id"], legacy["echo_verified"]
        self.assertFalse(summarize([legacy])["echo_passed"])
        failed = dict(report, results={**results, identity: "fail"})
        self.assertEqual(summarize([failed, report])["counts"]["fail"], 1)
        for other in (dict(report, region="us-east-2"), dict(echo, scenario="inventory"), dict(report, results={}),
                      legacy, dict(report, build_id="b" * 64)):
            with self.assertRaises(c.Failed):
                summarize([report, other])

    def test_build_provenance_precedes_credentials_and_pins_run_binaries(self):
        def compile_probe(cmd, *, cwd, check):
            output = cwd / cmd[cmd.index("-o") + 1]
            output.write_bytes(b"fresh " + output.name.encode())
            output.chmod(0o700)

        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for path in ("package.lock", "workspace.blood", "models/models.lock", "sdk/aws/client.blood",
                         "tests/conformance/conformance.json", "tests/conformance/conformance.py", "tests/conformance/integration.py",
                         "tests/conformance/ec2_fixture.py", "tests/conformance/conformance_build.py", "tests/interop/cmd/live/main.go"):
                (root / path).parent.mkdir(parents=True, exist_ok=True)
                (root / path).touch()
            with patch.object(build.subprocess, "run", side_effect=compile_probe):
                build.build(root)
            snapshot = root / "snapshot"
            snapshot.mkdir()
            self.assertRegex(build.verified_build(root, "curl", snapshot), "^[a-f0-9]{64}$")
            for path in ("sdk/aws/client.blood", "tests/interop/cmd/live/main.go", "target/live-oracle",
                         "target/integration-curl", "target/" + build.MANIFEST):
                original = (root / path).read_bytes()
                (root / path).write_bytes(b"stale")
                with self.subTest(path=path), patch.object(c, "ROOT", root), patch.object(c, "session") as session, \
                        patch.object(c, "registry", return_value=self.rows), \
                        patch.object(c.subprocess, "check_output", side_effect=["abc", b""]), self.assertRaises(c.Failed):
                    c.main(ARGS)
                session.assert_not_called()
                self.assertEqual((snapshot / "integration-curl").read_bytes(), b"fresh integration-curl")
                (root / path).write_bytes(original)
            with patch.object(build.subprocess, "run", side_effect=compile_probe), \
                    patch.object(build, "sources", side_effect=["before", "after"]), self.assertRaises(c.Failed):
                build.build(root)

    def test_report_is_sanitized_and_fails_closed(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(c, "ROOT", Path(tmp)), \
                patch.object(c, "registry", return_value=self.rows), patch.object(c, "session", return_value={}), \
                patch.object(c, "verified_build", return_value="a" * 64), patch.object(c.signal, "signal"), \
                patch.object(c.subprocess, "check_output", side_effect=["abc", b""]), \
                patch.object(c.Live, "inventory"), patch.object(c.Live, "execute", side_effect=c.Failed("cleanup failed")), \
                redirect_stderr(StringIO()), redirect_stdout(StringIO()):
            (Path(tmp) / "target").mkdir()
            self.assertEqual(c.main(ARGS + ["--scenario", "storage-extended", "--allow-writes"]), 1)
            data = next((Path(tmp) / "target").glob("*.json")).read_text()
            self.assertNotIn(ACCOUNT, data)
            report = json.loads(data)
            self.assertEqual(len(report["results"]), len(self.rows))
            for key in ["com.amazonaws.s3#GetObject", "com.amazonaws.dynamodb#TransactWriteItems"]:
                self.assertTrue(report["results"][key].startswith("fail"))


if __name__ == "__main__":
    unittest.main()
