package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
)

const (
	ec2Run   = "0123456789ab0123456789ab01234567"
	groupXML = `<DescribeSecurityGroupsResponse><securityGroupInfo><item>
        <ownerId>123456789012</ownerId><groupId>sg-fixture</groupId><vpcId>vpc-fixture</vpcId>
        <groupName>blood-aws-it-` + ec2Run + `</groupName><ipPermissions/>
        <tagSet><item><key>BloodAwsRun</key><value>tag</value></item></tagSet>
        </item></securityGroupInfo></DescribeSecurityGroupsResponse>`
	interfacesXML = `<DescribeNetworkInterfacesResponse><networkInterfaceSet/></DescribeNetworkInterfacesResponse>`
	missingXML    = `<Response><Errors><Error><Code>InvalidGroup.NotFound</Code></Error></Errors></Response>`
	instanceStart = `<DescribeInstancesResponse><reservationSet><item><ownerId>123456789012</ownerId>
        <instancesSet><item><instanceId>i-fixture</instanceId><clientToken>` + ec2Run + `</clientToken>`
	instanceEnd   = `</item></instancesSet></item></reservationSet></DescribeInstancesResponse>`
	terminatedXML = instanceStart + `<instanceState><name>terminated</name></instanceState>` + instanceEnd
	instanceXML   = instanceStart + `<instanceState><name>pending</name></instanceState>
        <instanceType>t3.nano</instanceType><imageId>ami-fixture</imageId>
        <metadataOptions><httpEndpoint>disabled</httpEndpoint></metadataOptions>
        <subnetId>subnet-fixture</subnetId><vpcId>vpc-fixture</vpcId>
        <groupSet><item><groupId>sg-fixture</groupId></item></groupSet>
        <tagSet>
        <item><key>Namespace</key><value>0123456789ab</value></item>
        <item><key>BloodAwsTest</key><value>true</value></item>
        <item><key>aws:ec2launchtemplate:id</key><value>lt-fixture</value></item>
        <item><key>aws:ec2launchtemplate:version</key><value>3</value></item></tagSet>
        <blockDeviceMapping><item><ebs><volumeId>vol-fixture</volumeId>
        <deleteOnTermination>true</deleteOnTermination></ebs></item></blockDeviceMapping>
        <networkInterfaceSet><item><networkInterfaceId>eni-fixture</networkInterfaceId>
        <subnetId>subnet-fixture</subnetId><vpcId>vpc-fixture</vpcId>
        <groupSet><item><groupId>sg-fixture</groupId></item></groupSet>
        <attachment><deleteOnTermination>true</deleteOnTermination></attachment>
        </item></networkInterfaceSet>` + instanceEnd
)

type ec2Transport struct {
	t         *testing.T
	responses []string
	calls     int
}

func (f *ec2Transport) Do(req *http.Request) (*http.Response, error) {
	if f.calls >= len(f.responses) || req.ParseForm() != nil {
		f.t.Fatal("unexpected request")
	}
	xml := f.responses[f.calls]
	f.calls++
	status := http.StatusOK
	switch req.PostForm.Get("Action") {
	case "DescribeSecurityGroups":
		if req.PostForm.Get("GroupId.1") != "sg-fixture" {
			f.t.Fatal("expected scoped group read")
		}
		if strings.HasPrefix(xml, "<Response>") {
			status = http.StatusBadRequest
		}
	case "DescribeNetworkInterfaces":
		if req.PostForm.Get("Filter.1.Name") != "group-id" || req.PostForm.Get("Filter.1.Value.1") != "sg-fixture" {
			f.t.Fatal("expected group filter")
		}
	case "DescribeInstances":
		if req.PostForm.Get("InstanceId.1") != "i-fixture" {
			f.t.Fatal("expected scoped instance read")
		}
	default:
		f.t.Fatal("unexpected EC2 action")
	}
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(xml))}, nil
}

func TestEC2Reference(t *testing.T) {
	t.Setenv("SDK_DISPOSABLE_ACCOUNT", "123456789012")
	for k, v := range map[string]string{
		"GROUP_ID": "sg-fixture", "RUN_TAG": "tag", "VPC_ID": "vpc-fixture",
		"SUBNET_ID": "subnet-fixture", "INSTANCE_ID": "i-fixture", "AMI_ID": "ami-fixture",
		"TEMPLATE_ID": "lt-fixture", "TEMPLATE_VERSION": "3",
	} {
		t.Setenv("SDK_FIXTURE_"+k, v)
	}
	stale := strings.Replace(groupXML, "<ipPermissions/>", "<ipPermissions><item><ipProtocol>tcp</ipProtocol></item></ipPermissions>", 1)
	attached := strings.Replace(interfacesXML, "<networkInterfaceSet/>", "<networkInterfaceSet><item><networkInterfaceId>eni</networkInterfaceId></item></networkInterfaceSet>", 1)
	for _, tc := range []struct {
		name, command string
		success       bool
		pages         []string
	}{
		{"revoked", "ingress", true, []string{stale, groupXML, interfacesXML}},
		{"foreign group", "ingress", false, []string{strings.Replace(groupXML, "tag</value>", "other</value>", 1)}},
		{"attached", "ingress", false, []string{groupXML, attached}},
		{"gone too soon", "ingress", false, []string{missingXML}},
		{"deletion confirmed", "ingress-deleted", true, []string{groupXML, missingXML}},
		{"deletion denied", "ingress-deleted", false, []string{strings.Replace(missingXML, "InvalidGroup.NotFound", "UnauthorizedOperation", 1)}},
		{"empty page", "ingress-deleted", false, []string{"<DescribeSecurityGroupsResponse/>"}},
		{"pending", "instance", true, []string{instanceXML}},
		{"duplicate tag", "instance", false, []string{strings.Replace(instanceXML, "</tagSet>", "<item><key>Namespace</key><value>other</value></item></tagSet>", 1)}},
		{"metadata enabled", "instance", false, []string{strings.Replace(instanceXML, "disabled", "enabled", 1)}},
		{"persistent interface", "instance", false, []string{strings.Replace(instanceXML, "<attachment><deleteOnTermination>true", "<attachment><deleteOnTermination>false", 1)}},
		{"wrong owner", "instance", false, []string{strings.Replace(instanceXML, "123456789012", "111111111111", 1)}},
		{"wrong version", "instance", false, []string{strings.Replace(instanceXML, "<value>3", "<value>4", 1)}},
		{"wrong group", "instance", false, []string{strings.Replace(instanceXML, "sg-fixture", "sg-foreign", 1)}},
		{"persistent volume", "instance", false, []string{strings.Replace(instanceXML, "<deleteOnTermination>true", "<deleteOnTermination>false", 1)}},
		{"public address", "instance", false, []string{strings.Replace(instanceXML, "<instanceType>", "<ipAddress>192.0.2.1</ipAddress><instanceType>", 1)}},
		{"role attached", "instance", false, []string{strings.Replace(instanceXML, "<instanceType>", "<iamInstanceProfile><id>role</id></iamInstanceProfile><instanceType>", 1)}},
		{"termination confirmed", "instance-terminated", true, []string{instanceXML, terminatedXML}},
		{"wrong token", "instance-terminated", false, []string{strings.Replace(terminatedXML, ec2Run, "foreign", 1)}},
		{"lost reservation", "instance-terminated", false, []string{"<DescribeInstancesResponse/>"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				transport := &ec2Transport{t: t, responses: tc.pages}
				cfg := config(nil)
				cfg.HTTPClient = transport
				_, err := reference(context.Background(), cfg, tc.command, ec2Run)
				if (err == nil) != tc.success || transport.calls != len(tc.pages) {
					t.Fatalf("unexpected result after %d calls: %v", transport.calls, err)
				}
			})
		})
	}
}

func TestEC2Inventory(t *testing.T) {
	for _, tc := range []struct{ operation, wrapper, fields, row string }{
		{"DescribeVpcs", "vpcSet", "<vpcId>vpc-1</vpcId><cidrBlock>10.0.0.0/16</cidrBlock><ownerId>owner</ownerId>", "vpc-1 10.0.0.0/16 owner"},
		{"DescribeSubnets", "subnetSet", "<subnetId>subnet-1</subnetId><vpcId>vpc-1</vpcId><availabilityZone>zone</availabilityZone>", "subnet-1 vpc-1 zone"},
		{"DescribeNetworkInterfaces", "networkInterfaceSet", "<networkInterfaceId>eni-1</networkInterfaceId><subnetId>subnet-1</subnetId><vpcId>vpc-1</vpcId>", "eni-1 subnet-1 vpc-1"},
		{"DescribeRouteTables", "routeTableSet", "<routeTableId>rtb-1</routeTableId><vpcId>vpc-1</vpcId><ownerId>owner</ownerId>", "rtb-1 vpc-1 owner"},
		{"DescribeVolumes", "volumeSet", "<volumeId>vol-1</volumeId><availabilityZone>zone</availabilityZone><volumeType>gp3</volumeType>", "vol-1 zone gp3"},
	} {
		t.Run(tc.operation, func(t *testing.T) {
			calls := 0
			cfg := config(func(req *http.Request) string {
				calls++
				if req.ParseForm() != nil || req.PostForm.Get("Action") != tc.operation || req.PostForm.Get("MaxResults") != "5" {
					t.Fatal("wrong inventory request")
				}
				start, end := "<"+tc.operation+"Response>", "</"+tc.operation+"Response>"
				if calls == 1 {
					return start + "<" + tc.wrapper + "/><nextToken>p+</nextToken>" + end
				}
				if req.PostForm.Get("NextToken") != "p+" {
					t.Fatal("missing cursor")
				}
				return start + "<" + tc.wrapper + "><item>" + tc.fields + "</item></" + tc.wrapper + ">" + end
			})
			rows, err := reference(context.Background(), cfg, tc.operation, "")
			if err != nil || calls != 2 || len(rows) != 1 || rows[0] != tc.row {
				t.Fatalf("unexpected rows %v %v", rows, err)
			}
		})
	}
}
