package main

import (
	"context"
	"fmt"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

func inventoryCases(ctx context.Context, client *ec2.Client, mock *mockHTTPClient, record func(string, string, string, map[string]any)) error {
	reply := func(body string) { mock.resp = makeMockResp(200, nil, []byte(body)) }
	reply(`<DescribeVpcsResponse><vpcSet><item><vpcId>vpc-1</vpcId><cidrBlock>10.0.0.0/16</cidrBlock><isDefault>false</isDefault><tagSet><item><key>Name</key><value>one &amp; two</value></item></tagSet></item></vpcSet><nextToken>a&amp;b</nextToken></DescribeVpcsResponse>`)
	vpcs, err := client.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{
		Filters:    []types.Filter{{Name: aws.String("tag:Name"), Values: []string{"one & two", "three+"}}},
		MaxResults: aws.Int32(10), NextToken: aws.String("old+/="), DryRun: aws.Bool(false),
	})
	if err != nil {
		return err
	}
	if len(vpcs.Vpcs) != 1 || len(vpcs.Vpcs[0].Tags) != 1 {
		return fmt.Errorf("expected one tagged VPC")
	}
	vpc := vpcs.Vpcs[0]
	record("ec2", "DescribeVpcs", "vpcs", map[string]any{"id": aws.ToString(vpc.VpcId), "cidr": aws.ToString(vpc.CidrBlock), "default": strconv.FormatBool(aws.ToBool(vpc.IsDefault)), "name": aws.ToString(vpc.Tags[0].Value), "next": aws.ToString(vpcs.NextToken)})

	reply(`<DescribeSubnetsResponse><subnetSet><item><subnetId>subnet-2</subnetId><vpcId>vpc-1</vpcId><availableIpAddressCount>42</availableIpAddressCount><mapPublicIpOnLaunch>true</mapPublicIpOnLaunch></item></subnetSet></DescribeSubnetsResponse>`)
	subnets, err := client.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{SubnetIds: []string{"subnet-1", "subnet-2"}})
	if err != nil {
		return err
	}
	if len(subnets.Subnets) != 1 {
		return fmt.Errorf("expected one subnet")
	}
	subnet := subnets.Subnets[0]
	record("ec2", "DescribeSubnets", "subnets", map[string]any{"id": aws.ToString(subnet.SubnetId), "vpc": aws.ToString(subnet.VpcId), "count": fmt.Sprint(aws.ToInt32(subnet.AvailableIpAddressCount)), "public": strconv.FormatBool(aws.ToBool(subnet.MapPublicIpOnLaunch))})

	reply(`<DescribeNetworkInterfacesResponse><networkInterfaceSet><item><networkInterfaceId>eni-1</networkInterfaceId><attachment><instanceId>i-2</instanceId><deviceIndex>0</deviceIndex></attachment><association><publicIp>192.0.2.1</publicIp></association><groupSet><item><groupId>sg-1</groupId></item></groupSet><privateIpAddressesSet><item><privateIpAddress>10.0.0.4</privateIpAddress><primary>true</primary></item></privateIpAddressesSet></item></networkInterfaceSet></DescribeNetworkInterfacesResponse>`)
	interfaces, err := client.DescribeNetworkInterfaces(ctx, &ec2.DescribeNetworkInterfacesInput{NetworkInterfaceIds: []string{"eni-1"}, IncludeManagedResources: aws.Bool(true)})
	if err != nil {
		return err
	}
	if len(interfaces.NetworkInterfaces) != 1 {
		return fmt.Errorf("expected one interface")
	}
	eni := interfaces.NetworkInterfaces[0]
	if eni.Attachment == nil || eni.Association == nil || len(eni.Groups) != 1 || len(eni.PrivateIpAddresses) != 1 {
		return fmt.Errorf("missing network interface details")
	}
	record("ec2", "DescribeNetworkInterfaces", "interfaces", map[string]any{"id": aws.ToString(eni.NetworkInterfaceId), "instance": aws.ToString(eni.Attachment.InstanceId), "public": aws.ToString(eni.Association.PublicIp), "group": aws.ToString(eni.Groups[0].GroupId), "private": aws.ToString(eni.PrivateIpAddresses[0].PrivateIpAddress)})

	reply(`<DescribeRouteTablesResponse><routeTableSet><item><routeTableId>rtb-1</routeTableId><routeSet><item><destinationIpv6CidrBlock>::/0</destinationIpv6CidrBlock><gatewayId>igw-1</gatewayId><state>active</state></item></routeSet><associationSet><item><main>true</main></item></associationSet></item></routeTableSet></DescribeRouteTablesResponse>`)
	tables, err := client.DescribeRouteTables(ctx, &ec2.DescribeRouteTablesInput{RouteTableIds: []string{"rtb-1"}})
	if err != nil {
		return err
	}
	if len(tables.RouteTables) != 1 || len(tables.RouteTables[0].Associations) != 1 || len(tables.RouteTables[0].Routes) != 1 {
		return fmt.Errorf("missing route table details")
	}
	table := tables.RouteTables[0]
	route := table.Routes[0]
	record("ec2", "DescribeRouteTables", "routes", map[string]any{"id": aws.ToString(table.RouteTableId), "main": strconv.FormatBool(aws.ToBool(table.Associations[0].Main)), "gateway": aws.ToString(route.GatewayId), "destination": aws.ToString(route.DestinationIpv6CidrBlock), "state": string(route.State)})

	reply(`<DescribeVolumesResponse><volumeSet><item><volumeId>vol-1</volumeId><status>in-use</status><size>128</size><encrypted>true</encrypted><attachmentSet><item><instanceId>i-2</instanceId><device>/dev/sdf</device><status>attached</status><deleteOnTermination>false</deleteOnTermination></item></attachmentSet></item></volumeSet></DescribeVolumesResponse>`)
	volumes, err := client.DescribeVolumes(ctx, &ec2.DescribeVolumesInput{VolumeIds: []string{"vol-1"}, IncludeManagedResources: aws.Bool(false)})
	if err != nil {
		return err
	}
	if len(volumes.Volumes) != 1 || len(volumes.Volumes[0].Attachments) != 1 {
		return fmt.Errorf("missing volume attachment")
	}
	volume := volumes.Volumes[0]
	a := volume.Attachments[0]
	record("ec2", "DescribeVolumes", "volumes", map[string]any{"id": aws.ToString(volume.VolumeId), "state": string(volume.State), "size": fmt.Sprint(aws.ToInt32(volume.Size)), "instance": aws.ToString(a.InstanceId), "attachment": string(a.State), "device": aws.ToString(a.Device)})
	return nil
}
