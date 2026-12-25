"""Resolve a public AL2023 AMI and a standard t3.nano zone. Never launch anything."""
import json
import os
import re
import subprocess
from pathlib import Path

from bootstrap import STATE

REGION = "us-west-1"
PARAMETER = "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-x86_64"


def aws(*args):
    env = dict(HOME=str(Path.home()), PATH=os.environ["PATH"], AWS_IGNORE_CONFIGURED_ENDPOINT_URLS="true",
               AWS_EC2_METADATA_DISABLED="true", AWS_PAGER="")
    return json.loads(subprocess.check_output(["aws", "--profile", "warptech", "--region", REGION,
                                               *args, "--output", "json"], env=env))


def main():
    os.umask(0o077)
    pins = json.loads((STATE / "deployment.tfvars.json").read_text())
    caller = aws("sts", "get-caller-identity")
    if caller["Account"] != pins["account_id"] or caller["UserId"] != pins["source_user_id"]:
        raise SystemExit("Unexpected provisioning identity.")
    path = STATE / "instance.tfvars.json"
    # Preserve the image pin across setup, retries and teardown.
    current = json.loads(path.read_text()) if path.exists() else None
    image = current["instance_ami"] if current else aws("ssm", "get-parameter", "--name", PARAMETER)["Parameter"]["Value"]
    if not re.fullmatch(r"ami-[0-9a-f]{17}", image):
        raise SystemExit("Invalid image ID.")
    images = aws("ec2", "describe-images", "--owners", "amazon", "--image-ids", image)["Images"]
    if len(images) != 1:
        raise SystemExit("Expected a single Amazon-owned AMI.")
    ami = images[0]
    devices = ami["BlockDeviceMappings"]
    if (ami["ImageId"] != image or ami["State"] != "available" or not ami["Public"]
            or ami["Architecture"] != "x86_64" or not ami["Name"].startswith("al2023-ami-")
            or ami.get("ProductCodes") or ami["RootDeviceName"] != "/dev/xvda" or len(devices) != 1
            or devices[0]["DeviceName"] != ami["RootDeviceName"] or devices[0]["Ebs"]["VolumeSize"] != 8
            or not devices[0]["Ebs"]["DeleteOnTermination"]):
        raise SystemExit("Expected a public AL2023 x86_64 AMI with one disposable 8 GiB root disk.")
    if aws("ec2", "get-ebs-default-kms-key-id")["KmsKeyId"] != "alias/aws/ebs":
        raise SystemExit("The fixture requires the AWS-managed EBS key.")
    zones = aws("ec2", "describe-instance-type-offerings", "--location-type", "availability-zone",
                "--filters", "Name=instance-type,Values=t3.nano")["InstanceTypeOfferings"]
    choices = sorted(z["Location"] for z in zones if re.fullmatch(r"us-west-1[a-z]", z["Location"]))
    if not choices or (current and current["instance_az"] not in choices):
        raise SystemExit("No matching t3.nano availability zone.")
    if not current:
        with path.open("x") as out:
            json.dump({"instance_ami": image, "instance_az": choices[0]}, out)
    print("Verified the Amazon Linux image, root disk and t3.nano availability zone.")


if __name__ == "__main__":
    main()
