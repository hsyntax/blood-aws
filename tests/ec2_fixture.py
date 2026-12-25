"""Safety checks for the dedicated Terraform EC2 lifecycle fixture."""
import subprocess
import time

from integration import Failed


def tagged(resource, namespace):
    tags = resource.get("Tags", [])
    return all({"Key": key, "Value": value} in tags for key, value in
               (("BloodAwsTest", "true"), ("Namespace", namespace)))


def check_template(run, fixtures, version):
    data = version["LaunchTemplateData"]
    namespace = run.id[:12]
    disks = data.get("BlockDeviceMappings", [])
    if (version["LaunchTemplateName"] != f"blood-aws-it-{namespace}-launch"
            or version["LaunchTemplateId"] != fixtures["TEMPLATE_ID"]
            or str(version["VersionNumber"]) != fixtures["TEMPLATE_VERSION"]
            or data["ImageId"] != fixtures["AMI_ID"] or data["InstanceType"] != "t3.nano"
            or data.get("KeyName") or data.get("Placement") or data.get("HibernationOptions")
            or data["MetadataOptions"]["HttpEndpoint"] != "disabled"
            or data["InstanceInitiatedShutdownBehavior"] != "terminate"
            or data["CreditSpecification"]["CpuCredits"] != "standard"
            or len(disks) != 1 or disks[0]["DeviceName"] != "/dev/xvda"):
        raise Failed("unexpected launch template configuration")
    disk = disks[0]["Ebs"]
    if (disk["Encrypted"] is not True or disk["DeleteOnTermination"] is not True
            or disk["VolumeType"] != "gp3" or disk["VolumeSize"] != 8
            or disk["Iops"] != 3000 or disk["Throughput"] != 125 or disk.get("KmsKeyId") or disk.get("SnapshotId")):
        raise Failed("unexpected root disk configuration")
    specs = data["TagSpecifications"]
    if ({s["ResourceType"] for s in specs} != {"instance", "volume"} or len(specs) != 2
            or not all(tagged(s, namespace) for s in specs)):
        raise Failed("missing fixture ownership tags")


def check_network(run, fixtures, subnet):
    vpc, group = fixtures["VPC_ID"], fixtures["GROUP_ID"]
    namespace = run.id[:12]
    if (subnet["VpcId"] != vpc or subnet["AvailabilityZone"] != fixtures["AZ"]
            or subnet["AssignIpv6AddressOnCreation"] or not tagged(subnet, namespace)):
        raise Failed("unexpected fixture subnet")
    networks = run.aws("ec2", "describe-vpcs", "--vpc-ids", vpc)["Vpcs"]
    if (len(networks) != 1 or networks[0]["VpcId"] != vpc or networks[0]["OwnerId"] != run.account
            or networks[0]["IsDefault"] or not tagged(networks[0], namespace)):
        raise Failed("unexpected fixture VPC")
    groups = run.aws("ec2", "describe-security-groups", "--group-ids", group)["SecurityGroups"]
    if (len(groups) != 1 or groups[0]["GroupId"] != group or groups[0]["OwnerId"] != run.account
            or groups[0]["GroupName"] != "default" or groups[0]["VpcId"] != vpc
            or groups[0]["IpPermissions"] or groups[0]["IpPermissionsEgress"] or not tagged(groups[0], namespace)):
        raise Failed("expected an isolated fixture security group")
    tables = run.aws("ec2", "describe-route-tables", "--filters", f"Name=vpc-id,Values={vpc}")["RouteTables"]
    if (len(tables) != 1 or tables[0]["VpcId"] != vpc or len(tables[0]["Routes"]) != 1
            or tables[0]["Routes"][0].get("GatewayId") != "local"
            or tables[0]["Routes"][0].get("DestinationCidrBlock") != networks[0]["CidrBlock"]):
        raise Failed("expected only the local route")


def check_empty(run, fixtures, *, after=False):
    # Check the entire disposable subnet and all tagged disks, including
    # those which may already have detached. Never infer absence from denial.
    for attempt in range(10 if after else 1):
        if attempt:
            time.sleep(3)
        interfaces = run.aws("ec2", "describe-network-interfaces", "--filters",
                             "Name=subnet-id,Values=" + fixtures["SUBNET_ID"])
        volumes = run.aws("ec2", "describe-volumes", "--filters", "Name=tag:Namespace,Values=" + run.id[:12])
        if (interfaces["NetworkInterfaces"] == [] and not interfaces.get("NextToken") and
                volumes["Volumes"] == [] and not volumes.get("NextToken")):
            return
    raise Failed("fixture network interface or volume still present")


def dry_run(run, fixtures):
    # Check permissions for the same launch shape. Only the documented
    # DryRunOperation response is a positive result. Do not retry the launch.
    run.checkpoint()
    cmd = ["aws", "ec2", "run-instances", "--dry-run", "--count", "1", "--region", run.region,
           "--launch-template", f'LaunchTemplateId={fixtures["TEMPLATE_ID"]},Version={fixtures["TEMPLATE_VERSION"]}',
           "--network-interfaces", "DeviceIndex=0,AssociatePublicIpAddress=false,DeleteOnTermination=true,"
           f'SubnetId={fixtures["SUBNET_ID"]},Groups=[{fixtures["GROUP_ID"]}]',
           "--client-token", run.id, "--no-cli-pager"]
    try:
        result = subprocess.run(cmd, env=run.env, capture_output=True, timeout=30, start_new_session=True)
    except (OSError, subprocess.SubprocessError):
        raise Failed("EC2 permission check failed") from None
    if result.returncode != 254 or b"(DryRunOperation)" not in result.stderr:
        raise Failed("EC2 launch dry run did not confirm permission")
