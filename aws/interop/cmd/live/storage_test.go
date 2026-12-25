package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestExtendedBucket(t *testing.T) {
	const account = "123456789012"
	t.Setenv("SDK_DISPOSABLE_ACCOUNT", account)
	prefix := strings.Repeat("a", 31)
	for _, tc := range []struct{ last, other, fault string }{
		{"0", "1", ""}, {"f", "0", ""}, {"0", "1", "body"}, {"0", "1", "upload"}, {"0", "1", "truncated"},
	} {
		id := prefix + tc.last
		calls := 0
		cfg := config(func(req *http.Request) string {
			calls++
			if req.Method != "GET" || req.Header.Get("X-Amz-Expected-Bucket-Owner") != account {
				t.Fatal("expected owner-pinned read")
			}
			switch {
			case req.URL.Query().Has("uploads"):
				body := "<IsTruncated>false</IsTruncated>"
				switch tc.fault {
				case "upload":
					body += "<Upload><Key>leftover</Key></Upload>"
				case "truncated":
					body = "<IsTruncated>true</IsTruncated>"
				}
				return "<ListMultipartUploadsResult>" + body + "</ListMultipartUploadsResult>"
			case req.URL.Path == "/"+id:
				return id
			case req.URL.Path == "/"+prefix+tc.other:
				if tc.fault == "body" {
					return "unexpected"
				}
				return id
			}
			t.Fatal("unexpected storage request")
			return ""
		})
		_, err := reference(context.Background(), cfg, "s3-extended", id)
		if (err == nil) != (tc.fault == "") || (err == nil && calls != 3) {
			t.Fatalf("fault %q: %d requests, error %v", tc.fault, calls, err)
		}
	}
}

func TestExtendedTable(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, body := range []string{
		`{"Count":0,"ScannedCount":0}`,
		`{"Count":1,"ScannedCount":1}`,
		`{"Count":0,"ScannedCount":0,"LastEvaluatedKey":{"pk":{"S":"other"}}}`,
	} {
		cfg := config(func(req *http.Request) string {
			var input struct {
				TableName, Select string
				ConsistentRead    bool
				Limit             int
			}
			if req.Header.Get("X-Amz-Target") != "DynamoDB_20120810.Scan" || json.NewDecoder(req.Body).Decode(&input) != nil ||
				input.TableName != "blood-aws-it-"+id || !input.ConsistentRead || input.Limit != 1 || input.Select != "COUNT" {
				t.Fatal("expected bounded consistent scan")
			}
			return body
		})
		_, err := reference(context.Background(), cfg, "dynamodb-extended", id)
		if (err == nil) != (body == `{"Count":0,"ScannedCount":0}`) {
			t.Fatalf("unexpected scan result for %s: %v", body, err)
		}
	}
}
