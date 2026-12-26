package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
)

type localClient func(*http.Request) string

func (respond localClient) Do(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(respond(req)))}, nil
}

func config(respond localClient) aws.Config {
	return aws.Config{Region: "us-west-1", RetryMaxAttempts: 1, HTTPClient: respond,
		Credentials: credentials.NewStaticCredentialsProvider("test", "test", "session")}
}

func TestIdentityRequiresExpectedAccount(t *testing.T) {
	cfg := config(func(*http.Request) string {
		return "<GetCallerIdentityResponse><GetCallerIdentityResult><Account>123456789012</Account><Arn>arn</Arn><UserId>user</UserId></GetCallerIdentityResult></GetCallerIdentityResponse>"
	})
	t.Setenv("SDK_DISPOSABLE_ACCOUNT", "123456789012")
	rows, err := reference(context.Background(), cfg, "GetCallerIdentity", "")
	if err != nil || len(rows) != 1 || rows[0] != "123456789012 arn user" {
		t.Fatalf("unexpected identity %v %v", rows, err)
	}
	t.Setenv("SDK_DISPOSABLE_ACCOUNT", "000000000000")
	if _, err := reference(context.Background(), cfg, "GetCallerIdentity", ""); !errors.Is(err, invalid) {
		t.Fatalf("wrong account accepted: %v", err)
	}
}

func TestLambdaPages(t *testing.T) {
	calls := 0
	cfg := config(func(req *http.Request) string {
		calls++
		if req.URL.Query().Get("MaxItems") != "5" {
			t.Fatal("missing page limit")
		}
		if calls == 1 {
			return `{"Functions":[{"FunctionArn":"arn1","FunctionName":"one","Version":"1"}],"NextMarker":"next"}`
		}
		if req.URL.Query().Get("Marker") != "next" {
			t.Fatal("missing cursor")
		}
		return `{"Functions":[{"FunctionArn":"arn2","FunctionName":"two","Version":"2"}]}`
	})
	rows, err := reference(context.Background(), cfg, "ListFunctions", "")
	if err != nil || calls != 2 || strings.Join(rows, "\n") != "arn1 one 1\narn2 two 2" {
		t.Fatalf("unexpected pages %v %v", rows, err)
	}
}

func TestRejectPartialInventory(t *testing.T) {
	calls := 0
	cfg := config(func(*http.Request) string {
		calls++
		return `{"NextMarker":"more"}`
	})
	if _, err := reference(context.Background(), cfg, "ListFunctions", ""); !errors.Is(err, invalid) || calls != 20 {
		t.Fatalf("accepted incomplete inventory after %d pages: %v", calls, err)
	}
}

func TestStorageRejectsUnexpectedState(t *testing.T) {
	id := strings.Repeat("a", 32)
	cfg := config(func(req *http.Request) string {
		if req.Method == "GET" {
			return id + "x"
		}
		body, err := io.ReadAll(req.Body)
		if err != nil || !strings.Contains(string(body), `"ConsistentRead":true`) {
			t.Fatal("missing consistent read")
		}
		return `{"Item":{"pk":{"S":"still-present"}}}`
	})
	for _, op := range []string{"s3", "dynamodb", "unknown"} {
		if _, err := reference(context.Background(), cfg, op, id); !errors.Is(err, invalid) {
			t.Fatalf("%s: expected invalid state, got %v", op, err)
		}
	}
}

func TestListTablePages(t *testing.T) {
	calls := 0
	cfg := config(func(req *http.Request) string {
		calls++
		body, err := io.ReadAll(req.Body)
		if err != nil || !strings.Contains(string(body), `"Limit":5`) || req.Header.Get("X-Amz-Target") != "DynamoDB_20120810.ListTables" {
			t.Fatal("unexpected ListTables request")
		}
		if calls == 1 {
			return `{"TableNames":["demo"],"LastEvaluatedTableName":"demo"}`
		}
		if !strings.Contains(string(body), `"ExclusiveStartTableName":"demo"`) {
			t.Fatal("missing table cursor")
		}
		return `{"TableNames":["other"]}`
	})
	rows, err := reference(context.Background(), cfg, "ListTables", "")
	if err != nil || calls != 2 || strings.Join(rows, "\n") != "demo\nother" {
		t.Fatalf("unexpected tables %v %v", rows, err)
	}
}
