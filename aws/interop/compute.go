package main

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/smithy-go/middleware"
)

func buildComputeCases() (map[string]*ProtocolFixtureFile, error) {
	ctx := context.Background()
	cases := map[string]*ProtocolFixtureFile{
		"ec2":    {Generator: "aws-sdk-go-v2/service/ec2"},
		"lambda": {Generator: "aws-sdk-go-v2/service/lambda"},
	}
	mock := &mockHTTPClient{}
	signer := fixedTimeSigner{inner: v4.NewSigner(), now: time.Unix(defaultUnixTime, 0).UTC()}
	creds := credentials.NewStaticCredentialsProvider(testAccessKey, testSecretKey, "")
	instances := ec2.New(ec2.Options{
		Region: "us-east-2", Credentials: creds, HTTPClient: mock, HTTPSignerV4: signer,
		RetryMaxAttempts: 1, DisableClockSkewCorrection: true,
	})
	functions := lambda.New(lambda.Options{
		Region: "us-east-2", Credentials: creds, HTTPClient: mock, HTTPSignerV4: signer,
		RetryMaxAttempts: 1, DisableClockSkewCorrection: true,
	})
	record := func(service, operation, name string, fields map[string]any) {
		fixture := cases[service]
		fixture.Cases = append(fixture.Cases, ProtocolCase{
			Name: name, Operation: operation, Region: "us-east-2",
			AccessKey: testAccessKey, SecretKey: testSecretKey,
			Request: *mock.captured, Response: mock.resp, Decoded: fields,
		})
		mock.captured = nil
	}
	failure := func(service, operation, name string, err error) error {
		fields := extractAPIError(err)
		if fields["code"] == nil || fields["message"] == nil || fields["status"] != mock.resp.Status {
			return fmt.Errorf("%s expected service error, got %v", name, err)
		}
		record(service, operation, name, map[string]any{"code": fields["code"].(string), "message": fields["message"].(string)})
		return nil
	}

	mock.resp = makeMockResp(200, nil, []byte(`<DescribeInstancesResponse><reservationSet><item><instancesSet><item><instanceId>i-123</instanceId><instanceState><name>running</name></instanceState><instanceType>t3.micro</instanceType><subnetId>subnet-1</subnetId></item></instancesSet></item></reservationSet><nextToken>next&amp;+</nextToken></DescribeInstancesResponse>`))
	page, err := instances.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		NextToken: aws.String("a+/="), MaxResults: aws.Int32(5),
		Filters: []ec2types.Filter{{Name: aws.String("tag:Name"), Values: []string{"a & b", "c+d"}}},
	})
	if err != nil {
		return nil, err
	}
	if len(page.Reservations) != 1 || len(page.Reservations[0].Instances) != 1 {
		return nil, fmt.Errorf("expected one described instance")
	}
	first := page.Reservations[0].Instances[0]
	record("ec2", "DescribeInstances", "describe", map[string]any{"id": aws.ToString(first.InstanceId), "type": string(first.InstanceType), "state": string(first.State.Name), "subnet": aws.ToString(first.SubnetId), "next": aws.ToString(page.NextToken)})

	for _, token := range []string{"stable+/=", ""} {
		input := &ec2.RunInstancesInput{
			MinCount: aws.Int32(1), MaxCount: aws.Int32(1),
			LaunchTemplate:    &ec2types.LaunchTemplateSpecification{LaunchTemplateId: aws.String("lt-abc"), Version: aws.String("$Latest")},
			NetworkInterfaces: []ec2types.InstanceNetworkInterfaceSpecification{{DeviceIndex: aws.Int32(0), SubnetId: aws.String("subnet-1"), AssociatePublicIpAddress: aws.Bool(false), Groups: []string{"sg-1", "sg-2"}}},
		}
		name := "launch_with_token"
		var options []func(*ec2.Options)
		if token != "" {
			input.ClientToken = &token
		} else {
			// Blood delegates the decision to supply a token to the caller. Disable
			// just Go's UUID injection so its serializer also sees a missing token.
			name = "launch_without_token"
			options = append(options, func(o *ec2.Options) {
				o.APIOptions = append(o.APIOptions, func(s *middleware.Stack) error {
					_, err := s.Initialize.Remove("OperationIdempotencyTokenAutoFill")
					return err
				})
			})
		}
		mock.resp = makeMockResp(200, nil, []byte(`<RunInstancesResponse><instancesSet><item><instanceId>i-456</instanceId></item></instancesSet></RunInstancesResponse>`))
		launched, err := instances.RunInstances(ctx, input, options...)
		if err != nil {
			return nil, err
		}
		if len(launched.Instances) != 1 {
			return nil, fmt.Errorf("expected one launched instance")
		}
		record("ec2", "RunInstances", name, map[string]any{"id": aws.ToString(launched.Instances[0].InstanceId)})
	}

	targets := &ec2.TerminateInstancesInput{InstanceIds: []string{"i-456"}}
	mock.resp = makeMockResp(200, nil, []byte(`<TerminateInstancesResponse><instancesSet><item><instanceId>i-456</instanceId><currentState><name>shutting-down</name></currentState><previousState><name>running</name></previousState></item></instancesSet></TerminateInstancesResponse>`))
	ended, err := instances.TerminateInstances(ctx, targets)
	if err != nil {
		return nil, err
	}
	if len(ended.TerminatingInstances) != 1 {
		return nil, fmt.Errorf("expected one terminated instance")
	}
	state := ended.TerminatingInstances[0]
	record("ec2", "TerminateInstances", "terminate", map[string]any{"id": aws.ToString(state.InstanceId), "state": string(state.CurrentState.Name)})
	mock.resp = makeMockResp(400, nil, []byte(`<Response><Errors><Error><Code>InvalidInstanceID.NotFound</Code><Message>instance missing</Message></Error></Errors></Response>`))
	_, err = instances.TerminateInstances(ctx, targets)
	if err = failure("ec2", "TerminateInstances", "terminate_error", err); err != nil {
		return nil, err
	}

	mock.resp = makeMockResp(200, nil, []byte(`{"Functions":[{"FunctionName":"sample","FunctionArn":"arn:aws:lambda:us-east-2:123456789012:function:sample","Version":"7","Runtime":"provided.al2023"}],"NextMarker":"next+/="}`))
	listed, err := functions.ListFunctions(ctx, &lambda.ListFunctionsInput{Marker: aws.String("a+/="), MaxItems: aws.Int32(2)})
	if err != nil {
		return nil, err
	}
	if len(listed.Functions) != 1 {
		return nil, fmt.Errorf("expected one listed function")
	}
	f := listed.Functions[0]
	record("lambda", "ListFunctions", "list", map[string]any{"name": aws.ToString(f.FunctionName), "arn": aws.ToString(f.FunctionArn), "version": aws.ToString(f.Version), "runtime": string(f.Runtime), "next": aws.ToString(listed.NextMarker)})

	const functionARN = "arn:aws:lambda:us-east-2:123456789012:function:sample"
	mock.resp = makeMockResp(200, nil, []byte(`{"ReservedConcurrentExecutions":0}`))
	concurrency, err := functions.GetFunctionConcurrency(ctx, &lambda.GetFunctionConcurrencyInput{FunctionName: aws.String(functionARN)})
	if err != nil {
		return nil, err
	}
	if concurrency.ReservedConcurrentExecutions == nil {
		return nil, fmt.Errorf("expected an explicit zero concurrency")
	}
	record("lambda", "GetFunctionConcurrency", "concurrency", map[string]any{"reserved": strconv.Itoa(int(*concurrency.ReservedConcurrentExecutions))})

	mock.resp = makeMockResp(200, nil, []byte(`{"Tags":{"team":"one/two","empty":""}}`))
	tags, err := functions.ListTags(ctx, &lambda.ListTagsInput{Resource: aws.String(functionARN)})
	if err != nil {
		return nil, err
	}
	record("lambda", "ListTags", "tags", map[string]any{"team": tags.Tags["team"], "empty": tags.Tags["empty"]})

	mock.resp = makeMockResp(200, nil, []byte(`{"Layers":[{"LayerName":"tools","LatestMatchingVersion":{"Version":9,"CompatibleRuntimes":["python3.12"],"CompatibleArchitectures":["arm64"]}}],"NextMarker":"another+/="}`))
	layers, err := functions.ListLayers(ctx, &lambda.ListLayersInput{
		CompatibleArchitecture: "arm64", CompatibleRuntime: "python3.12", Marker: aws.String("a+/="), MaxItems: aws.Int32(2),
	})
	if err != nil {
		return nil, err
	}
	if len(layers.Layers) != 1 || layers.Layers[0].LatestMatchingVersion == nil {
		return nil, fmt.Errorf("expected one layer with a matching version")
	}
	layer := layers.Layers[0]
	version := layer.LatestMatchingVersion
	record("lambda", "ListLayers", "layers", map[string]any{
		"name": aws.ToString(layer.LayerName), "version": strconv.FormatInt(version.Version, 10),
		"runtime": string(version.CompatibleRuntimes[0]), "arch": string(version.CompatibleArchitectures[0]), "next": aws.ToString(layers.NextMarker),
	})

	invoke := &lambda.InvokeInput{FunctionName: aws.String("sample"), Qualifier: aws.String("v1"), InvocationType: lambdatypes.InvocationTypeRequestResponse, LogType: lambdatypes.LogTypeTail, Payload: []byte{0, 255, 1}}
	mock.resp = makeMockResp(200, []HeaderPair{{"X-Amz-Function-Error", "Handled"}, {"X-Amz-Executed-Version", "7"}, {"X-Amz-Log-Result", "bG9n"}}, []byte{255, 0, 1})
	called, err := functions.Invoke(ctx, invoke)
	if err != nil {
		return nil, err
	}
	record("lambda", "Invoke", "invoke", map[string]any{"status": strconv.Itoa(int(called.StatusCode)), "function_error": aws.ToString(called.FunctionError), "version": aws.ToString(called.ExecutedVersion), "log": aws.ToString(called.LogResult), "payload": hex.EncodeToString(called.Payload)})
	mock.resp = makeMockResp(429, []HeaderPair{{"X-Amzn-Errortype", "TooManyRequestsException:detail"}}, []byte(`{"message":"slow down"}`))
	_, err = functions.Invoke(ctx, invoke)
	if err = failure("lambda", "Invoke", "invoke_error", err); err != nil {
		return nil, err
	}
	return cases, nil
}
