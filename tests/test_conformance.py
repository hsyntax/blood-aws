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

    def test_group_ownership_and_cleanup_after_lost_grant(self):
        for fault in ("lost", "foreign", "attached", "other rule"):
            run = c.Live(REGION, ACCOUNT, "curl", {})
            row = dict(GroupName=run.name, OwnerId=ACCOUNT, VpcId=VPC, Tags=[run.tag], GroupId=GROUP, IpPermissions=[])
            deleted = []
            def aws(service, op, *args):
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
            with self.assertRaises(c.Failed):
                run.ingress(VPC)
            self.assertEqual(deleted, [GROUP] if fault == "lost" else [])

    def test_lost_launch_never_terminates_foreign_instance(self):
        for fault in ("lost", "tag", "token", "multiple", "account", "subnet", "default", "protected"):
            run = c.Live(REGION, ACCOUNT, "curl", {})
            tags = [dict(Key="BloodAwsTest", Value="true")]
            subnet = dict(SubnetId="subnet-12345678", DefaultForAz=fault == "default", MapPublicIpOnLaunch=False,
                          OwnerId=ACCOUNT, Tags=tags)
            template = dict(LaunchTemplateName="blood-aws-it-probe",
                            LaunchTemplateData=dict(DisableApiTermination=fault == "protected", TagSpecifications=[dict(ResourceType="instance", Tags=tags)]))
            instance = dict(SubnetId="other" if fault == "subnet" else subnet["SubnetId"],
                            InstanceId="i-123", ClientToken="other" if fault == "token" else run.id,
                            Tags=[] if fault == "tag" else tags)
            reply = dict(OwnerId="other" if fault == "account" else ACCOUNT,
                         Instances=[instance] * (2 if fault == "multiple" else 1))
            run.aws = Mock(side_effect=[{"Subnets": [subnet]}, {"LaunchTemplateVersions": [template]}, {"Reservations": [reply]}, {}])
            run.blood = Mock(side_effect=[c.Failed("lost"), None])
            with self.assertRaises(c.Failed):
                run.instances(dict(TEMPLATE_ID="lt-abc", TEMPLATE_VERSION="2", SUBNET_ID=subnet["SubnetId"]))
            self.assertEqual(run.blood.call_count, {"lost": 2, "default": 0, "protected": 0}.get(fault, 1))

    def test_report_is_sanitized_and_fails_closed(self):
        with tempfile.TemporaryDirectory() as tmp, patch.object(c, "ROOT", Path(tmp)), \
                patch.object(c, "registry", return_value=self.rows), patch.object(c, "session", return_value={}), \
                patch.object(c.os, "access", return_value=True), patch.object(c.signal, "signal"), \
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
