package main

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

// Preserve both a modeled and a future endpoint type in the recorded response.
func lambdaMappingCases(ctx context.Context, client *lambda.Client, mock *mockHTTPClient, record func(string, string, string, map[string]any)) error {
	const uuid = "00112233-4455-6677-8899-aabbccddeeff"
	const event = "arn:aws:kinesis:us-east-2:123456789012:stream/events"
	const body = `{"UUID":"` + uuid + `","SelfManagedEventSource":{"Endpoints":{"KAFKA_BOOTSTRAP_SERVERS":["broker.test:9092"],"FUTURE":["future.test:1234"]}}}`
	mock.resp = makeMockResp(200, nil, []byte(body))
	mapping, err := client.GetEventSourceMapping(ctx, &lambda.GetEventSourceMappingInput{UUID: aws.String(uuid)})
	if err != nil {
		return err
	}
	if mapping.SelfManagedEventSource == nil {
		return fmt.Errorf("expected self-managed event source")
	}
	endpoints := mapping.SelfManagedEventSource.Endpoints
	kafka := endpoints[string(types.EndPointTypeKafkaBootstrapServers)]
	future := endpoints["FUTURE"]
	if len(kafka) != 1 || len(future) != 1 {
		return fmt.Errorf("missing event source endpoints")
	}
	record("lambda", "GetEventSourceMapping", "GetEventSourceMapping", map[string]any{
		"uuid": aws.ToString(mapping.UUID), "kafka": kafka[0], "future": future[0],
	})

	const page = `{"EventSourceMappings":[{"EventSourceArn":"` + event + `","MaximumRetryAttempts":-1,"MaximumRecordAgeInSeconds":-1}],"NextMarker":"more+/="}`
	mock.resp = makeMockResp(200, nil, []byte(page))
	result, err := client.ListEventSourceMappings(ctx, &lambda.ListEventSourceMappingsInput{
		FunctionName: aws.String("team.sample"), EventSourceArn: aws.String(event),
		Marker: aws.String("a+/="), MaxItems: aws.Int32(5),
	})
	if err != nil {
		return err
	}
	if len(result.EventSourceMappings) != 1 {
		return fmt.Errorf("expected one event source mapping")
	}
	item := result.EventSourceMappings[0]
	record("lambda", "ListEventSourceMappings", "ListEventSourceMappings", map[string]any{
		"arn": aws.ToString(item.EventSourceArn), "next": aws.ToString(result.NextMarker),
		"retries": fmt.Sprint(aws.ToInt32(item.MaximumRetryAttempts)), "age": fmt.Sprint(aws.ToInt32(item.MaximumRecordAgeInSeconds)),
	})
	return nil
}
