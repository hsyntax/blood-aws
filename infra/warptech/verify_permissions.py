"""Simulate the deployed role's grants and explicit denies without issuing writes."""
from concurrent.futures import ThreadPoolExecutor
import json
import os
import subprocess

from bootstrap import STATE
from test_role import REGION, ROLE


def main():
    settings = json.loads((STATE / "deployment.tfvars.json").read_text())
    account = settings["account_id"]
    run = settings["namespace"] + "a" * 20
    role = f"arn:aws:iam::{account}:role/{ROLE}"
    bucket = f"arn:aws:s3:::blood-aws-it-{run}"
    table = f"arn:aws:dynamodb:{REGION}:{account}:table/blood-aws-it-{run}"
    own = {"s3:ResourceAccount": account}
    tag = {"aws:RequestTag/BloodAwsRun": "f" * 32, "aws:TagKeys": ["BloodAwsRun"]}
    actions = ["lambda:ListFunctions", "ec2:DescribeInstances"]
    cases = [
        (True, actions, "*", {}),
        (False, actions, "*", {"aws:RequestedRegion": "us-east-1"}),
        (False, ["iam:PassRole", "sts:AssumeRole", "ec2:RunInstances", "ses:SendEmail",
                 "secretsmanager:GetSecretValue", "lambda:InvokeFunction"], "*", {}),
        (True, ["s3:CreateBucket", "s3:TagResource"], bucket, {**tag, "s3:LocationConstraint": REGION}),
        (False, ["s3:CreateBucket"], bucket, {"s3:LocationConstraint": REGION}),
        (False, ["s3:CreateBucket"], bucket, {**tag, "s3:LocationConstraint": "us-east-2"}),
        (True, ["s3:GetBucketTagging", "s3:ListBucket", "s3:DeleteBucket"], bucket, own),
        (False, ["s3:DeleteBucket"], bucket, {"s3:ResourceAccount": "000000000000"}),
        (False, ["s3:DeleteBucket"], "arn:aws:s3:::unrelated", own),
        (True, ["s3:GetObject", "s3:PutObject", "s3:DeleteObject"], f"{bucket}/{run}", own),
        (False, ["s3:PutObject", "s3:DeleteObject"], f"{bucket}/other", own),
        (True, ["dynamodb:CreateTable", "dynamodb:TagResource"], table, tag),
        (False, ["dynamodb:CreateTable"], table, {}),
        (True, ["dynamodb:DescribeTable", "dynamodb:ListTagsOfResource", "dynamodb:Scan", "dynamodb:DeleteTable"], table, {}),
        (False, ["dynamodb:DeleteTable", "dynamodb:Scan"], table.replace(run, "other"), {}),
        (True, ["dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:DeleteItem"], table, {"dynamodb:LeadingKeys": [run]}),
        (False, ["dynamodb:PutItem"], table, {"dynamodb:LeadingKeys": ["other"]}),
    ]

    def check(case):
        allow, actions, resource, values = case
        context = [{"ContextKeyName": k, "ContextKeyValues": v if isinstance(v, list) else [v],
                    "ContextKeyType": "stringList" if isinstance(v, list) else "string"}
                   for k, v in {"aws:RequestedRegion": REGION, **values}.items()]
        result = subprocess.check_output([
            "aws", "--profile", "warptech", "iam", "simulate-principal-policy",
            "--policy-source-arn", role, "--action-names", *actions, "--resource-arns", resource,
            "--context-entries", json.dumps(context), "--output", "json",
        ], text=True)
        rows = json.loads(result)["EvaluationResults"]
        if len(rows) != len(actions) or any((r["EvalDecision"] == "allowed") != allow for r in rows):
            raise SystemExit(f"Unexpected decisions for {actions} (expected allow={allow}): "
                             f"{[r['EvalDecision'] for r in rows]}")
        return len(rows)

    os.environ["AWS_IGNORE_CONFIGURED_ENDPOINT_URLS"] = "true"
    with ThreadPoolExecutor(max_workers=3) as pool:
        print(f"Verified {sum(pool.map(check, cases))} simulated permission decisions")


if __name__ == "__main__":
    main()
