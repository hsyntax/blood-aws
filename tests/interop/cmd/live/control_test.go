package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
)

type secretTransport func(*http.Request) (int, string)

func (request secretTransport) Do(req *http.Request) (*http.Response, error) {
	status, body := request(req)
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestSecretCleanup(t *testing.T) {
	t.Setenv("SDK_DISPOSABLE_ACCOUNT", "123456789012")
	id := strings.Repeat("a", 32)
	name := "blood-aws-it-" + id
	base := `{"Name":"` + name + `","ARN":"arn:aws:secretsmanager:us-west-1:123456789012:secret:` + name + `-Abc123"`
	scheduled := base + `,"DeletedDate":1700000000}`
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		calls   int
		success bool
	}{
		{"gone", 400, `{"__type":"ResourceNotFoundException"}`, 1, true},
		{"pending", 200, scheduled, 1, true},
		{"eventual", 400, `{"__type":"ResourceNotFoundException"}`, 3, true},
		{"denied", 400, `{"__type":"AccessDeniedException"}`, 1, false},
		{"wrong account", 200, strings.ReplaceAll(scheduled, "123456789012", "000000000000"), 1, false},
		{"still present", 200, base + "}", 8, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				calls := 0
				cfg := config(nil)
				cfg.HTTPClient = secretTransport(func(req *http.Request) (int, string) {
					calls++
					body, err := io.ReadAll(req.Body)
					if err != nil || string(body) != `{"SecretId":"`+name+`"}` || req.Header.Get("X-Amz-Target") != "secretsmanager.DescribeSecret" {
						t.Fatal("expected only a describe of the test secret")
					}
					if calls < tc.calls {
						return 200, base + "}"
					}
					return tc.status, tc.body
				})
				_, err := reference(context.Background(), cfg, "secretsmanager", id)
				if (err == nil) != tc.success || calls != tc.calls {
					t.Fatalf("unexpected cleanup result after %d requests: %v", calls, err)
				}
			})
		})
	}
}
