package main

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

// Keep the synthetic responses independent of the generated Blood decoders.
func lambdaDurableCases(ctx context.Context, client *lambda.Client, mock *mockHTTPClient, record func(string, string, string, map[string]any)) error {
	const function = "arn:aws:lambda:us-east-2:123456789012:function:sample"
	const durable = function + ":7/durable-execution/checkout/run-42"
	const execution = `"DurableExecutionArn":"` + durable + `","DurableExecutionName":"checkout","FunctionArn":"` + function + `:7","StartTimestamp":1700000000.125,"Status":"RUNNING"`
	const capacity = "arn:aws:lambda:us-east-2:123456789012:capacity-provider:workers"
	const provider = `{"CapacityProviderArn":"` + capacity + `","State":"Active","VpcConfig":{"SubnetIds":["subnet-1234abcd"],"SecurityGroupIds":[]},"PermissionsConfig":{"CapacityProviderOperatorRoleArn":"arn:aws:iam::123456789012:role/workers"},"PropagateTags":{"Mode":"Explicit","ExplicitTags":{"team":"ops"}}}`
	reply := func(body string) { mock.resp = makeMockResp(200, nil, []byte(body)) }
	page := func(field, row string) { reply(`{"` + field + `":[` + row + `],"NextMarker":"more+/="}`) }
	save := func(name string, fields map[string]any) { record("lambda", name, name, fields) }
	marker := aws.String("a+/=")

	reply(`{` + execution + `,"ExecutionDataIncluded":false}`)
	get, err := client.GetDurableExecution(ctx, &lambda.GetDurableExecutionInput{
		DurableExecutionArn: aws.String(durable), IncludeExecutionData: aws.Bool(false),
	})
	if err != nil {
		return err
	}
	if get.StartTimestamp == nil || get.ExecutionDataIncluded == nil {
		return fmt.Errorf("missing execution timestamp or data flag")
	}
	save("GetDurableExecution", map[string]any{
		"arn": aws.ToString(get.DurableExecutionArn), "status": string(get.Status),
		"ns": fmt.Sprint(get.StartTimestamp.UnixNano()), "data": fmt.Sprint(*get.ExecutionDataIncluded),
	})

	page("Operations", `{"Id":"step-1","Type":"STEP","Status":"SUCCEEDED","StartTimestamp":1700000000.25,"StepDetails":{"Attempt":2,"Result":"paid"}}`)
	state, err := client.GetDurableExecutionState(ctx, &lambda.GetDurableExecutionStateInput{
		DurableExecutionArn: aws.String(durable), CheckpointToken: aws.String("YSsvPQ=="), Marker: marker, MaxItems: 5,
	})
	if err != nil {
		return err
	}
	if len(state.Operations) != 1 || state.Operations[0].StepDetails == nil {
		return fmt.Errorf("expected one step")
	}
	step := state.Operations[0]
	save("GetDurableExecutionState", map[string]any{
		"id": aws.ToString(step.Id), "status": string(step.Status), "attempt": fmt.Sprint(step.StepDetails.Attempt),
		"result": aws.ToString(step.StepDetails.Result), "next": aws.ToString(state.NextMarker),
	})

	page("DurableExecutions", "{"+execution+"}")
	list, err := client.ListDurableExecutionsByFunction(ctx, &lambda.ListDurableExecutionsByFunctionInput{
		FunctionName: aws.String("sample"), Qualifier: aws.String("7"), DurableExecutionName: aws.String("checkout"),
		Statuses:     []types.ExecutionStatus{types.ExecutionStatusRunning, types.ExecutionStatusSucceeded},
		StartedAfter: aws.Time(time.Unix(1699999900, 125000000).UTC()), StartedBefore: aws.Time(time.Unix(1700000100, 0).UTC()),
		ReverseOrder: aws.Bool(false), Marker: marker, MaxItems: 5,
	})
	if err != nil {
		return err
	}
	if len(list.DurableExecutions) != 1 {
		return fmt.Errorf("expected one execution")
	}
	save("ListDurableExecutionsByFunction", map[string]any{
		"name":     aws.ToString(list.DurableExecutions[0].DurableExecutionName),
		"function": aws.ToString(list.DurableExecutions[0].FunctionArn), "next": aws.ToString(list.NextMarker),
	})

	page("Events", `{"EventType":"ExecutionStarted","EventId":1,"EventTimestamp":1700000000.125,"ExecutionStartedDetails":{"ExecutionTimeout":900,"Input":{"Payload":"order","Truncated":false}}}`)
	history, err := client.GetDurableExecutionHistory(ctx, &lambda.GetDurableExecutionHistoryInput{
		DurableExecutionArn: aws.String(durable), IncludeExecutionData: aws.Bool(true), ReverseOrder: aws.Bool(true), Marker: marker, MaxItems: 5,
	})
	if err != nil {
		return err
	}
	if len(history.Events) != 1 || history.Events[0].ExecutionStartedDetails == nil || history.Events[0].ExecutionStartedDetails.Input == nil {
		return fmt.Errorf("expected execution start details")
	}
	event := history.Events[0]
	save("GetDurableExecutionHistory", map[string]any{
		"id": fmt.Sprint(aws.ToInt32(event.EventId)), "type": string(event.EventType),
		"payload": aws.ToString(event.ExecutionStartedDetails.Input.Payload), "next": aws.ToString(history.NextMarker),
	})

	page("Versions", `{"FunctionName":"sample","Version":"7","CodeSize":4294967296,"AcceleratorConfig":{"AcceleratorMemorySize":12}}`)
	versions, err := client.ListVersionsByFunction(ctx, &lambda.ListVersionsByFunctionInput{
		FunctionName: aws.String(function), Marker: marker, MaxItems: aws.Int32(5),
	})
	if err != nil {
		return err
	}
	if len(versions.Versions) != 1 || versions.Versions[0].AcceleratorConfig == nil {
		return fmt.Errorf("expected one accelerated function version")
	}
	version := versions.Versions[0]
	save("ListVersionsByFunction", map[string]any{
		"version": aws.ToString(version.Version), "size": fmt.Sprint(version.CodeSize),
		"memory": fmt.Sprint(version.AcceleratorConfig.AcceleratorMemorySize), "next": aws.ToString(versions.NextMarker),
	})

	reply(`{"CapacityProvider":` + provider + `}`)
	details, err := client.GetCapacityProvider(ctx, &lambda.GetCapacityProviderInput{CapacityProviderName: aws.String(capacity)})
	if err != nil {
		return err
	}
	p := details.CapacityProvider
	if p == nil || p.VpcConfig == nil || len(p.VpcConfig.SubnetIds) != 1 || p.PropagateTags == nil {
		return fmt.Errorf("missing capacity provider settings")
	}
	save("GetCapacityProvider", map[string]any{
		"arn": aws.ToString(p.CapacityProviderArn), "subnet": p.VpcConfig.SubnetIds[0], "team": p.PropagateTags.ExplicitTags["team"],
	})

	page("CapacityProviders", provider)
	providers, err := client.ListCapacityProviders(ctx, &lambda.ListCapacityProvidersInput{
		State: types.CapacityProviderStateActive, Marker: marker, MaxItems: aws.Int32(5),
	})
	if err != nil {
		return err
	}
	if len(providers.CapacityProviders) != 1 || providers.CapacityProviders[0].PermissionsConfig == nil {
		return fmt.Errorf("missing capacity provider permissions")
	}
	save("ListCapacityProviders", map[string]any{
		"state": string(providers.CapacityProviders[0].State),
		"role":  aws.ToString(providers.CapacityProviders[0].PermissionsConfig.CapacityProviderOperatorRoleArn),
		"next":  aws.ToString(providers.NextMarker),
	})
	return nil
}
