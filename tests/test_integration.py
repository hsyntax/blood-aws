"""Offline launcher tests. Intercept every child, including the AWS CLI and both SDKs."""
from contextlib import redirect_stderr, redirect_stdout
from io import StringIO
import json
import os
import subprocess
import unittest
from unittest.mock import patch

import integration


ACCOUNT = "123456789012"
REGION = "us-west-2"
ARGS = ["--region", REGION, "--account-id", ACCOUNT, "--create-disposable-resources"]
CREDS = {key: f"synthetic-{key}" for key in integration.KEYS}


class Harness(unittest.TestCase):
    def setUp(self):
        self.output = StringIO()
        self.calls = []
        self.fault = lambda action: None
        self.table = self.bucket = None
        self.status = "ACTIVE"
        self.table_id = "created"
        self.run = integration.Run(REGION, ACCOUNT, "curl", CREDS)
        for context in (
            patch.object(subprocess, "run", side_effect=self.child),
            patch.object(integration.time, "sleep"),
            patch.object(integration.shutil, "which", return_value="/bin/aws"),
            patch.object(integration.os, "access", return_value=True),
            patch.object(integration.signal, "signal"),
            patch.dict(os.environ, dict(CREDS, AWS_ENDPOINT_URL="https://invalid",
                                        AWS_ENDPOINT_URL_S3="https://invalid", AWS_PROFILE="other",
                                        SDK_TEST_PORT="123", AWS_CONTAINER_CREDENTIALS_RELATIVE_URI="/other")),
            redirect_stdout(self.output), redirect_stderr(self.output),
        ):
            context.__enter__()
            self.addCleanup(context.__exit__, None, None, None)

    def child(self, cmd, *, env, timeout, **options):
        self.assertTrue(options["capture_output"] and options["start_new_session"] and options["check"])
        self.assertTrue(0 < timeout <= 90)
        for key, value in CREDS.items():
            self.assertEqual(env[key], value)
            self.assertNotIn(value, str(cmd))
        self.assertEqual(env["AWS_EC2_METADATA_DISABLED"], "true")
        self.assertEqual(env["AWS_CONFIG_FILE"], os.devnull)
        self.assertFalse(set(env) & {"AWS_ENDPOINT_URL", "AWS_ENDPOINT_URL_S3", "AWS_PROFILE",
                                     "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI", "SDK_TEST_PORT"})
        if cmd[0] != "aws":
            self.assertEqual(cmd[0].name, "integration-" + env["SDK_DISPOSABLE_BACKEND"])
            self.assertEqual(env["SDK_DISPOSABLE_ACCOUNT"], ACCOUNT)
            self.assertEqual(env["SDK_DISPOSABLE_RUN"], self.run.id)
            action = env["SDK_DISPOSABLE_PHASE"]
        else:
            action = cmd[2]
            if cmd[1] == "s3api":
                self.assertEqual(cmd[cmd.index("--bucket") + 1], self.run.name)
                if action != "create-bucket":
                    self.assertEqual(cmd[cmd.index("--expected-bucket-owner") + 1], ACCOUNT)
            elif action == "list-tags-of-resource":
                self.assertEqual(cmd[cmd.index("--resource-arn") + 1], self.run.arn)
            else:
                self.assertEqual(cmd[cmd.index("--table-name") + 1], self.run.name)
        self.calls.append(action)
        if action == "create-table":
            self.table = json.loads(cmd[cmd.index("--tags") + 1])
        if action == "create-bucket":
            config = json.loads(cmd[cmd.index("--create-bucket-configuration") + 1])
            self.assertEqual(config["LocationConstraint"], REGION)
            self.bucket = config["Tags"]
        self.fault(action)
        table = {"TableStatus": self.status, "TableId": self.table_id, "TableArn": self.run.arn}
        reply = {
            "create-table": {"TableDescription": table},
            "describe-table": {"Table": table},
            "list-tags-of-resource": {"Tags": self.table},
            "get-bucket-tagging": {"TagSet": self.bucket},
        }.get(action, {})
        return subprocess.CompletedProcess(cmd, 0, json.dumps(reply).encode())

    def test_reject_before_child(self):
        for args in [ARGS + ["--namespace", "abcd*"], ARGS[:-1], ARGS[:-1] + ["--create"], ARGS + ["--region", "us-east-1"],
                     ARGS + ["--account-id", "abc"], ARGS + ["--bucket", "mine"]]:
            with self.assertRaises(SystemExit):
                integration.main(args)
        for key in CREDS:
            with patch.dict(os.environ, {key: ""}), self.assertRaises(SystemExit):
                integration.main(ARGS)
        self.assertEqual(self.calls, [])

    def test_role_namespace_preserves_unique_run_and_independent_tag(self):
        namespace = "abcdef012345"
        self.run = integration.Run(REGION, ACCOUNT, "curl", CREDS, namespace)
        self.assertRegex(self.run.id, "^" + namespace + "[0-9a-f]{20}$")
        with patch.object(integration.secrets, "token_hex", side_effect=[self.run.id[12:], "tag"]) as token:
            self.assertEqual(integration.main(ARGS + ["--namespace", namespace]), 0)
            self.assertEqual([c.args for c in token.call_args_list], [(10,), (16,)])
        self.assertIn("delete-bucket", self.calls)
        self.assertIn("delete-table", self.calls)

    def test_backend_selection_and_isolation(self):
        for args, backend in [(ARGS, "curl"), (ARGS + ["--experimental-native"], "experimental-native")]:
            self.calls.clear()
            with patch.object(integration.secrets, "token_hex", side_effect=[self.run.id, "tag"]):
                self.assertEqual(integration.main(args), 0)
            self.assertIn(f"using {backend}", self.output.getvalue())
            self.assertEqual(self.calls, [
                "identity", "create-table", "create-bucket", "get-bucket-tagging", "s3",
                "describe-table", "list-tags-of-resource", "dynamodb", "get-bucket-tagging",
                "clean-s3", "get-bucket-tagging", "delete-bucket", "describe-table",
                "list-tags-of-resource", "delete-table", "wait",
            ])

    def test_no_fallback_or_secret_diagnostics(self):
        def fail(action):
            if action == "identity":
                raise subprocess.CalledProcessError(1, ["child"], stderr=str(CREDS))
        self.fault = fail
        with patch.object(integration.secrets, "token_hex", side_effect=[self.run.id, "tag"]):
            self.assertEqual(integration.main(ARGS + ["--experimental-native"]), 1)
        self.assertEqual(self.calls, ["identity"])
        self.assertNotIn("synthetic", self.output.getvalue())

    def test_model_lost_reply_or_cancellation_at_each_boundary(self):
        # Replay the real orchestration. A dispatched create takes effect even if its reply is lost.
        self.run.execute()
        success = self.calls.copy()
        for event in ("cancel", "timeout"):
            for index, operation in enumerate(success):
                with self.subTest(event=event, index=index, operation=operation):
                    self.calls.clear()
                    self.run = integration.Run(REGION, ACCOUNT, "curl", CREDS)
                    def interrupt(action):
                        if len(self.calls) == index + 1:
                            if event == "cancel":
                                self.run.cancel()
                            else:
                                raise subprocess.TimeoutExpired(action, 1)
                    self.fault = interrupt
                    with self.assertRaises(integration.Failed):
                        self.run.execute()
                    issued = success[:index + 1]
                    self.assertEqual(self.calls[:index + 1], issued)
                    for op in ("create-table", "create-bucket", "s3", "dynamodb"):
                        self.assertEqual(self.calls.count(op), int(op in issued))
                    cleanup_fault = event == "timeout" and "dynamodb" in issued
                    table_blocked = cleanup_fault and operation in ("describe-table", "list-tags-of-resource")
                    bucket_blocked = cleanup_fault and operation in ("get-bucket-tagging", "clean-s3")
                    object_blocked = bucket_blocked and "clean-s3" not in issued
                    self.assertEqual(self.calls.count("delete-table"), int("create-table" in issued and not table_blocked))
                    self.assertEqual(self.calls.count("delete-bucket"), int("create-bucket" in issued and not bucket_blocked))
                    self.assertEqual(self.calls.count("clean-s3"), int("s3" in issued and not object_blocked))

    def test_foreign_tags_never_authorize_cleanup_even_after_lost_create(self):
        for op in ("create-table", "create-bucket"):
            self.calls.clear()
            self.run = integration.Run(REGION, ACCOUNT, "curl", CREDS)
            def collision(action):
                if action == op:
                    self.bucket = self.table = [{"Key": "BloodAwsRun", "Value": "someone-else"}]
                    raise subprocess.TimeoutExpired(op, 1)
            self.fault = collision
            with self.assertRaises(integration.Failed):
                self.run.execute()
            self.assertFalse(set(self.calls) & {"dynamodb", "s3", "clean-s3", "delete-table", "delete-bucket"})
            self.assertIn("manually", self.output.getvalue())

    def test_replacement_before_cleanup(self):
        def replace(action):
            if action == "dynamodb":
                self.table_id = "different"
                self.bucket = []
        self.fault = replace
        with self.assertRaises(integration.Failed):
            self.run.execute()
        self.assertFalse(set(self.calls) & {"clean-s3", "delete-table", "delete-bucket"})

    def test_readiness_bounded_and_independent_cleanup(self):
        self.status = "CREATING"
        with self.assertRaises(integration.Failed):
            self.run.execute()
        self.assertEqual(self.calls.count("describe-table"), 2 * integration.POLL_COUNT)
        self.assertIn("delete-bucket", self.calls)
        self.assertNotIn("delete-table", self.calls)
        self.assertNotIn("dynamodb", self.calls)

    def test_eventual_table_and_tag_visibility(self):
        def delay(action):
            if action == "describe-table" and self.calls.count(action) == 1:
                raise subprocess.CalledProcessError(1, ["aws"])
            if action == "list-tags-of-resource":
                self.table = [] if self.calls.count(action) == 1 else [self.run.tag]
        self.fault = delay
        self.run.execute()
        self.assertEqual(self.calls.count("describe-table"), 4)


if __name__ == "__main__":
    unittest.main()
