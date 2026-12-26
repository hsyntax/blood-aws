package main

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/smithy-go"
)

// Retry only a known transitional state. A permission failure or unexpected
// resource must not be interpreted as eventual consistency or deletion.
func pollEC2(ctx context.Context, read func() (bool, error)) error {
	for attempt := 0; attempt < 12; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(2 * time.Second):
			}
		}
		if done, err := read(); done || err != nil {
			return err
		}
	}
	return invalid
}

func verifyGroup(ctx context.Context, cfg aws.Config, id string, deleted bool) error {
	client := ec2.NewFromConfig(cfg)
	account, vpc := os.Getenv("SDK_DISPOSABLE_ACCOUNT"), os.Getenv("SDK_FIXTURE_VPC_ID")
	group, tag := os.Getenv("SDK_FIXTURE_GROUP_ID"), os.Getenv("SDK_FIXTURE_RUN_TAG")
	if len(id) != 32 || account == "" || vpc == "" || group == "" || tag == "" {
		return invalid
	}
	return pollEC2(ctx, func() (bool, error) {
		page, err := client.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{GroupIds: []string{group}})
		var api smithy.APIError
		if deleted && errors.As(err, &api) && api.ErrorCode() == "InvalidGroup.NotFound" {
			return true, nil
		}
		if err != nil || len(page.SecurityGroups) != 1 || aws.ToString(page.NextToken) != "" {
			return false, invalid
		}
		g := page.SecurityGroups[0]
		if aws.ToString(g.GroupId) != group || aws.ToString(g.OwnerId) != account || aws.ToString(g.VpcId) != vpc ||
			aws.ToString(g.GroupName) != "blood-aws-it-"+id || len(g.Tags) != 1 ||
			aws.ToString(g.Tags[0].Key) != "BloodAwsRun" || aws.ToString(g.Tags[0].Value) != tag {
			return false, invalid
		}
		if deleted || len(g.IpPermissions) != 0 {
			return false, nil
		}
		interfaces, err := client.DescribeNetworkInterfaces(ctx, &ec2.DescribeNetworkInterfacesInput{
			Filters: []types.Filter{{Name: aws.String("group-id"), Values: []string{group}}},
		})
		if err != nil || aws.ToString(interfaces.NextToken) != "" || len(interfaces.NetworkInterfaces) != 0 {
			return false, invalid
		}
		return true, nil
	})
}

func verifyInstance(ctx context.Context, cfg aws.Config, id string, terminated bool) error {
	client := ec2.NewFromConfig(cfg)
	account, instance := os.Getenv("SDK_DISPOSABLE_ACCOUNT"), os.Getenv("SDK_FIXTURE_INSTANCE_ID")
	if len(id) != 32 || account == "" || instance == "" {
		return invalid
	}
	return pollEC2(ctx, func() (bool, error) {
		page, err := client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{InstanceIds: []string{instance}})
		if err != nil || len(page.Reservations) != 1 || aws.ToString(page.NextToken) != "" {
			return false, invalid
		}
		r := page.Reservations[0]
		if aws.ToString(r.OwnerId) != account || len(r.Instances) != 1 {
			return false, invalid
		}
		exact := r.Instances[0]
		if aws.ToString(exact.InstanceId) != instance || aws.ToString(exact.ClientToken) != id || exact.State == nil {
			return false, invalid
		}
		// EC2 may already have removed the network and disk fields on termination.
		if terminated {
			return exact.State.Name == types.InstanceStateNameTerminated, nil
		}
		return verifyLaunch(exact, id)
	})
}

func verifyLaunch(i types.Instance, id string) (bool, error) {
	vpc, subnet := os.Getenv("SDK_FIXTURE_VPC_ID"), os.Getenv("SDK_FIXTURE_SUBNET_ID")
	group, image := os.Getenv("SDK_FIXTURE_GROUP_ID"), os.Getenv("SDK_FIXTURE_AMI_ID")
	if vpc == "" || subnet == "" || group == "" || image == "" ||
		aws.ToString(i.VpcId) != vpc || aws.ToString(i.SubnetId) != subnet || aws.ToString(i.ImageId) != image ||
		i.InstanceType != types.InstanceTypeT3Nano || i.IamInstanceProfile != nil || aws.ToString(i.PublicIpAddress) != "" ||
		i.MetadataOptions == nil || i.MetadataOptions.HttpEndpoint != types.InstanceMetadataEndpointStateDisabled ||
		aws.ToString(i.Ipv6Address) != "" || len(i.SecurityGroups) != 1 || aws.ToString(i.SecurityGroups[0].GroupId) != group ||
		(i.State.Name != types.InstanceStateNamePending && i.State.Name != types.InstanceStateNameRunning) {
		return false, invalid
	}
	// DescribeInstances exposes the pinned template as AWS-managed tags.
	tags := map[string]string{
		"BloodAwsTest":                  "true",
		"Namespace":                     id[:12],
		"aws:ec2launchtemplate:id":      os.Getenv("SDK_FIXTURE_TEMPLATE_ID"),
		"aws:ec2launchtemplate:version": os.Getenv("SDK_FIXTURE_TEMPLATE_VERSION"),
	}
	seen := make(map[string]bool)
	for _, tag := range i.Tags {
		key := aws.ToString(tag.Key)
		if seen[key] {
			return false, invalid
		}
		seen[key] = true
		if expected, ok := tags[key]; ok {
			if expected == "" || aws.ToString(tag.Value) != expected {
				return false, invalid
			}
			delete(tags, key)
		}
	}
	// An early pending instance can predate its root volume or interface.
	if len(tags) != 0 || len(i.BlockDeviceMappings) == 0 || len(i.NetworkInterfaces) == 0 {
		return false, nil
	}
	if len(i.BlockDeviceMappings) != 1 || len(i.NetworkInterfaces) != 1 {
		return false, invalid
	}
	disk, nic := i.BlockDeviceMappings[0].Ebs, i.NetworkInterfaces[0]
	if disk == nil || !aws.ToBool(disk.DeleteOnTermination) || aws.ToString(disk.VolumeId) == "" ||
		nic.Attachment == nil || !aws.ToBool(nic.Attachment.DeleteOnTermination) || aws.ToString(nic.NetworkInterfaceId) == "" ||
		nic.Association != nil || len(nic.Ipv6Addresses) != 0 || aws.ToString(nic.VpcId) != vpc || aws.ToString(nic.SubnetId) != subnet ||
		len(nic.Groups) != 1 || aws.ToString(nic.Groups[0].GroupId) != group {
		return false, invalid
	}
	return true, nil
}

func ec2Inventory(ctx context.Context, client *ec2.Client, operation string) ([]string, error) {
	var token *string
	var rows []string
	for range 20 {
		previous := aws.ToString(token)
		switch operation {
		case "DescribeNetworkInterfaces":
			page, err := client.DescribeNetworkInterfaces(ctx, &ec2.DescribeNetworkInterfacesInput{MaxResults: aws.Int32(5), NextToken: token})
			if err != nil {
				return nil, err
			}
			for _, item := range page.NetworkInterfaces {
				rows = append(rows, aws.ToString(item.NetworkInterfaceId)+" "+aws.ToString(item.SubnetId)+" "+aws.ToString(item.VpcId))
			}
			token = page.NextToken
		case "DescribeRouteTables":
			page, err := client.DescribeRouteTables(ctx, &ec2.DescribeRouteTablesInput{MaxResults: aws.Int32(5), NextToken: token})
			if err != nil {
				return nil, err
			}
			for _, item := range page.RouteTables {
				rows = append(rows, aws.ToString(item.RouteTableId)+" "+aws.ToString(item.VpcId)+" "+aws.ToString(item.OwnerId))
			}
			token = page.NextToken
		case "DescribeSubnets":
			page, err := client.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{MaxResults: aws.Int32(5), NextToken: token})
			if err != nil {
				return nil, err
			}
			for _, item := range page.Subnets {
				rows = append(rows, aws.ToString(item.SubnetId)+" "+aws.ToString(item.VpcId)+" "+aws.ToString(item.AvailabilityZone))
			}
			token = page.NextToken
		case "DescribeVolumes":
			page, err := client.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{MaxResults: aws.Int32(5), NextToken: token})
			if err != nil {
				return nil, err
			}
			for _, item := range page.Volumes {
				rows = append(rows, aws.ToString(item.VolumeId)+" "+aws.ToString(item.AvailabilityZone)+" "+string(item.VolumeType))
			}
			token = page.NextToken
		case "DescribeVpcs":
			page, err := client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{MaxResults: aws.Int32(5), NextToken: token})
			if err != nil {
				return nil, err
			}
			for _, item := range page.Vpcs {
				rows = append(rows, aws.ToString(item.VpcId)+" "+aws.ToString(item.CidrBlock)+" "+aws.ToString(item.OwnerId))
			}
			token = page.NextToken
		default:
			return nil, invalid
		}
		if aws.ToString(token) == "" {
			return rows, nil
		}
		if *token == previous {
			return nil, invalid
		}
	}
	return nil, invalid
}
