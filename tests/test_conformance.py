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
                                 ["--warptech"], ["--scenario", "instances"]]:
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
            run = Mock(cancelled=False)
            results = {}
            with patch.dict(os.environ, SDK_FIXTURE_LAMBDA_FUNCTION="foreign", SDK_FIXTURE_LAMBDA_ECHO="foreign"):
                c.execute(run, "lambda", self.rows, results, managed=fixtures, echo=echo)
            self.assertEqual(run.blood.call_count, 29)
            self.assertEqual(sum(s.startswith("skip: advanced") for s in results.values()), 9)
            for request in run.blood.call_args_list:
                self.assertNotIn("foreign", str(request))
                self.assertEqual("LAMBDA_ECHO" in request.kwargs, echo and request.kwargs["OPERATION"] == "Invoke")
        with patch.dict(os.environ, SDK_FIXTURE_SES_SOURCE="foreign"), self.assertRaises(c.Failed):
            c.execute(run, "ses", self.rows, {}, managed={})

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

    def test_summary_counts_unique_results_and_preserves_failures(self):
        identity = "com.amazonaws.sts#GetCallerIdentity"
        invoke = "com.amazonaws.lambda#Invoke"
        results = dict.fromkeys(self.rows, "skip: scenario not selected")
        results[identity] = "pass"
        report = dict(commit="abc", dirty=False, region=REGION, backend="curl", scenario="inventory", results=results)
        echo = dict(report, scenario="lambda", echo=True, results={**results, invoke: "pass"})
        summary = summarize([report, echo])
        self.assertEqual(summary["counts"]["pass"], 2)
        self.assertTrue(summary["echo_passed"])
        failed = dict(report, results={**results, identity: "fail"})
        self.assertEqual(summarize([failed, report])["counts"]["fail"], 1)
        for other in (dict(report, region="us-east-2"), dict(echo, scenario="inventory"), dict(report, results={})):
            with self.assertRaises(c.Failed):
                summarize([report, other])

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
