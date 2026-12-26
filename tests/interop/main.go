// Command awsinterop generates deterministic offline differential fixtures from
// the official AWS SDK for Go v2 pinned in go.mod.
//
// It performs zero network I/O and uses strictly synthetic non-AWS credentials.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	ddbtypes "github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	"github.com/aws/smithy-go/encoding/httpbinding"
	"github.com/aws/smithy-go/logging"
	"github.com/aws/smithy-go/middleware"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

const (
	testAccessKey    = "TESTACCESSKEY0000001"
	testSecretKey    = "test-secret-key-000000000000000000000001"
	testSessionToken = "test-session-token-+/=0001"
	fixedInvocation  = "00000000-0000-4000-8000-000000000001"
	defaultUnixTime  = int64(1700000000) // 2023-11-14T22:13:20Z
)

// HeaderPair preserves duplicate header/query entries in deterministic order.
type HeaderPair struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// SigV4Vector captures inputs and official Go SDK v2 SigV4 outputs.
type SigV4Vector struct {
	Name                   string       `json:"name"`
	Service                string       `json:"service"`
	Method                 string       `json:"method"`
	Host                   string       `json:"host"`
	Region                 string       `json:"region"`
	UnixSeconds            uint64       `json:"unix_seconds"`
	AccessKey              string       `json:"access_key"`
	SecretKey              string       `json:"secret_key"`
	SessionToken           string       `json:"session_token"`
	DisableURIPathEscaping bool         `json:"disable_uri_path_escaping"`
	Path                   string       `json:"path"`
	Query                  []HeaderPair `json:"query"`
	Headers                []HeaderPair `json:"headers"`
	BodyHex                string       `json:"body_hex"`
	ExpectedTarget         string       `json:"expected_target"`
	ExpectedHost           string       `json:"expected_host"`
	ExpectedAmzDate        string       `json:"expected_amz_date"`
	ExpectedPayloadSHA256  string       `json:"expected_payload_sha256"`
	ExpectedSecurityToken  string       `json:"expected_security_token"`
	ExpectedAuthorization  string       `json:"expected_authorization"`
	ExpectedCanonicalReq   string       `json:"expected_canonical_request"`
	ExpectedStringToSign   string       `json:"expected_string_to_sign"`
}

type SigV4FixtureFile struct {
	Generator string        `json:"generator"`
	Vectors   []SigV4Vector `json:"vectors"`
}

type CapturedWireRequest struct {
	Method        string       `json:"method"`
	Host          string       `json:"host"`
	EscapedPath   string       `json:"escaped_path"`
	RawQuery      string       `json:"raw_query"`
	Target        string       `json:"target"`
	Headers       []HeaderPair `json:"headers"`
	BodyHex       string       `json:"body_hex"`
	BodyText      string       `json:"body_text,omitempty"`
	UnixSeconds   uint64       `json:"unix_seconds"`
	Authorization string       `json:"authorization"`
	AmzDate       string       `json:"amz_date"`
	ContentSHA256 string       `json:"content_sha256,omitempty"`
}

type MockWireResponse struct {
	Status   int          `json:"status"`
	Headers  []HeaderPair `json:"headers"`
	BodyHex  string       `json:"body_hex"`
	BodyText string       `json:"body_text,omitempty"`
}

type ProtocolCase struct {
	Name         string              `json:"name"`
	Operation    string              `json:"operation"`
	Region       string              `json:"region"`
	AccessKey    string              `json:"access_key"`
	SecretKey    string              `json:"secret_key"`
	SessionToken string              `json:"session_token"`
	Request      CapturedWireRequest `json:"request"`
	Response     MockWireResponse    `json:"response"`
	Decoded      map[string]any      `json:"decoded"`
}

type ProtocolFixtureFile struct {
	Generator string         `json:"generator"`
	Cases     []ProtocolCase `json:"cases"`
}

// logCapture intercepts v4.SignerOptions.LogSigning debug messages to extract
// the exact canonical request and string-to-sign produced by AWS Go SDK v2.
type logCapture struct {
	canonicalRequest string
	stringToSign     string
}

func (l *logCapture) Logf(_ logging.Classification, format string, v ...any) {
	if len(v) >= 2 {
		if s, ok := v[0].(string); ok {
			l.canonicalRequest = s
		}
		if s, ok := v[1].(string); ok {
			l.stringToSign = s
		}
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func encodeQueryComponent(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func buildRawQuery(pairs []HeaderPair) string {
	if len(pairs) == 0 {
		return ""
	}
	var b strings.Builder
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(encodeQueryComponent(p.Name))
		b.WriteByte('=')
		b.WriteString(encodeQueryComponent(p.Value))
	}
	return b.String()
}

type sigV4Spec struct {
	name         string
	service      string
	method       string
	host         string
	region       string
	unixSeconds  uint64
	accessKey    string
	secretKey    string
	sessionToken string
	path         string
	query        []HeaderPair
	headers      []HeaderPair
	body         []byte
}

func signSpecWithGoSDK(spec sigV4Spec) (SigV4Vector, error) {
	rawPath := spec.path
	if rawPath == "" {
		rawPath = "/"
	}
	escapedPath := httpbinding.EscapePath(rawPath, false)
	if escapedPath == "" {
		escapedPath = "/"
	}

	rawQuery := buildRawQuery(spec.query)
	req, err := http.NewRequest(spec.method, "https://"+spec.host, bytes.NewReader(spec.body))
	if err != nil {
		return SigV4Vector{}, fmt.Errorf("%s: new request: %w", spec.name, err)
	}
	req.Host = spec.host
	req.URL.Host = spec.host
	req.URL.Path = rawPath
	// Per AWS Go SDK v2 v4 package docs, URL.Opaque = "//<host><escapedPath>"
	// avoids net/url re-escaping differences and passes exact escaped path to signer.
	req.URL.Opaque = "//" + spec.host + escapedPath
	req.URL.RawQuery = rawQuery
	// Explicitly clear ContentLength unless caller passed a Content-Length header,
	// because Go's v4.Signer signs req.ContentLength if > 0, whereas Blood's
	// aws.sign only signs headers present in Request.headers plus synthesized ones.
	req.ContentLength = 0

	hasContentSHA256 := false
	for _, h := range spec.headers {
		if strings.EqualFold(h.Name, "content-length") {
			n, convErr := strconv.ParseInt(strings.TrimSpace(h.Value), 10, 64)
			if convErr == nil && n > 0 {
				req.ContentLength = n
			}
		}
		if strings.EqualFold(h.Name, "x-amz-content-sha256") {
			hasContentSHA256 = true
		}
		req.Header.Add(h.Name, h.Value)
	}

	payloadHash := sha256Hex(spec.body)
	if hasContentSHA256 {
		for _, h := range spec.headers {
			if strings.EqualFold(h.Name, "x-amz-content-sha256") {
				payloadHash = strings.TrimSpace(h.Value)
				break
			}
		}
	} else if spec.service == "s3" {
		req.Header.Set("X-Amz-Content-Sha256", payloadHash)
	}

	// AWS SigV4 rule: S3 single-encodes the URI path (DisableURIPathEscaping = true);
	// other AWS services double-encode path segments in the canonical request.
	disableEscape := spec.service == "s3"
	capture := &logCapture{}
	signer := v4.NewSigner(func(o *v4.SignerOptions) {
		o.DisableURIPathEscaping = disableEscape
		o.LogSigning = true
		o.Logger = capture
	})

	creds := aws.Credentials{
		AccessKeyID:     spec.accessKey,
		SecretAccessKey: spec.secretKey,
		SessionToken:    spec.sessionToken,
	}
	signTime := time.Unix(int64(spec.unixSeconds), 0).UTC()
	if err := signer.SignHTTP(context.Background(), creds, req, payloadHash, spec.service, spec.region, signTime); err != nil {
		return SigV4Vector{}, fmt.Errorf("%s: sign: %w", spec.name, err)
	}

	target := escapedPath
	if req.URL.RawQuery != "" {
		target = escapedPath + "?" + req.URL.RawQuery
	}

	expectedHost := req.Host
	if expectedHost == "" {
		expectedHost = req.URL.Host
	}

	return SigV4Vector{
		Name:                   spec.name,
		Service:                spec.service,
		Method:                 spec.method,
		Host:                   spec.host,
		Region:                 spec.region,
		UnixSeconds:            spec.unixSeconds,
		AccessKey:              spec.accessKey,
		SecretKey:              spec.secretKey,
		SessionToken:           spec.sessionToken,
		DisableURIPathEscaping: disableEscape,
		Path:                   spec.path,
		Query:                  nonNilPairs(spec.query),
		Headers:                nonNilPairs(spec.headers),
		BodyHex:                hex.EncodeToString(spec.body),
		ExpectedTarget:         target,
		ExpectedHost:           expectedHost,
		ExpectedAmzDate:        req.Header.Get("X-Amz-Date"),
		ExpectedPayloadSHA256:  payloadHash,
		ExpectedSecurityToken:  req.Header.Get("X-Amz-Security-Token"),
		ExpectedAuthorization:  req.Header.Get("Authorization"),
		ExpectedCanonicalReq:   capture.canonicalRequest,
		ExpectedStringToSign:   capture.stringToSign,
	}, nil
}

func nonNilPairs(ps []HeaderPair) []HeaderPair {
	if ps == nil {
		return []HeaderPair{}
	}
	return ps
}

func buildSigV4Vectors() (SigV4FixtureFile, error) {
	binaryBody := []byte{0x00, 0x01, 0x02, 0x7f, 0x80, 0xfe, 0xff, 'E', 'T', 'H', 'C', 0x0a, 0x0d}
	jsonGetItem := []byte(`{"TableName":"example-items","Key":{"PK":{"S":"PROJECT#demo"},"SK":{"S":"HEAD"}},"ConsistentRead":true}`)
	jsonUTF8 := []byte(`{"TableName":"example-items","Item":{"PK":{"S":"ITEM#café"},"SK":{"S":"VER#🚀"},"Label":{"S":"日本語テスト"}}}`)
	xmlDelete := []byte(`<?xml version="1.0" encoding="UTF-8"?><Delete><Quiet>true</Quiet><Object><Key>a/b &amp; c.bin</Key></Object></Delete>`)

	specs := []sigV4Spec{
		{
			name:        "s3_get_basic_empty_body",
			service:     "s3",
			method:      "GET",
			host:        "s3.us-east-2.amazonaws.com",
			region:      "us-east-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/example-bucket/projects/sample-1/reports/up-1/0",
		},
		{
			name:        "s3_put_binary_if_none_match",
			service:     "s3",
			method:      "PUT",
			host:        "127.0.0.1:9000",
			region:      "us-east-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/example-bucket/reports/bin-001.bin",
			headers: []HeaderPair{
				{Name: "Content-Type", Value: "application/octet-stream"},
				{Name: "If-None-Match", Value: "*"},
			},
			body: binaryBody,
		},
		{
			name:        "s3_get_range_header",
			service:     "s3",
			method:      "GET",
			host:        "127.0.0.1:9000",
			region:      "us-east-1",
			unixSeconds: 1440938160, // 2015-08-30T12:36:00Z
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/example-bucket/projects/sample-1/reports/up-2/7",
			headers: []HeaderPair{
				{Name: "Range", Value: "bytes=4096-12287"},
			},
		},
		{
			name:         "s3_delete_with_session_token",
			service:      "s3",
			method:       "DELETE",
			host:         "s3.eu-west-1.amazonaws.com",
			region:       "eu-west-1",
			unixSeconds:  1735689599, // 2024-12-31T23:59:59Z
			accessKey:    testAccessKey,
			secretKey:    testSecretKey,
			sessionToken: testSessionToken,
			path:         "/example-bucket/old/object.bin",
		},
		{
			name:        "s3_path_special_chars_and_percent",
			service:     "s3",
			method:      "GET",
			host:        "127.0.0.1:9000",
			region:      "us-east-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/my-bucket/dir with spaces/plus+sign/pct%20literal/star*colon:at@eq=amp&hash#q?end",
		},
		{
			name:        "s3_path_unreserved_chars_preserved",
			service:     "s3",
			method:      "HEAD",
			host:        "s3.us-west-2.amazonaws.com",
			region:      "us-west-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/bucket-01/AZaz09-._~/sub_dir/file.v1~final",
		},
		{
			name:        "s3_path_utf8_multibyte_and_emoji",
			service:     "s3",
			method:      "PUT",
			host:        "s3.ap-northeast-1.amazonaws.com",
			region:      "ap-northeast-1",
			unixSeconds: 1709251199, // 2024-02-29T23:59:59Z (leap day)
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/bucket/café/日本語/🚀/data.txt",
			body:        []byte("utf8-path-body"),
		},
		{
			name:        "s3_path_empty_and_root",
			service:     "s3",
			method:      "GET",
			host:        "127.0.0.1:9000",
			region:      "us-east-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/",
		},
		{
			name:        "s3_list_objects_v2_query_unsorted_and_special",
			service:     "s3",
			method:      "GET",
			host:        "127.0.0.1:9000",
			region:      "us-east-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/example-bucket",
			query: []HeaderPair{
				{Name: "prefix", Value: "projects/sample 1/reports+raw/"},
				{Name: "max-keys", Value: "1000"},
				{Name: "list-type", Value: "2"},
				{Name: "continuation-token", Value: "1ueGcxLPRx1Tr/XYExHnhbYLgveDs2J/wm36Hy4vbOwM="},
				{Name: "delimiter", Value: "/"},
			},
		},
		{
			name:        "s3_query_sort_after_encoding_key_and_value",
			service:     "s3",
			method:      "GET",
			host:        "127.0.0.1:9000",
			region:      "us-east-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/example-bucket",
			// Critical AWS SigV4 rule: sort AFTER URI-encoding!
			// Raw: "a-b" < "a/b" ('-' 0x2D < '/' 0x2F),
			// Encoded: "a%2Fb" < "a-b" ('%' 0x25 < '-' 0x2D).
			query: []HeaderPair{
				{Name: "a-b", Value: "1"},
				{Name: "a/b", Value: "2"},
				{Name: "dup", Value: "a-b"},
				{Name: "dup", Value: "a/b"},
				{Name: "dup", Value: "a b"},
				{Name: "dup", Value: "a+b"},
				{Name: "empty-flag", Value: ""},
			},
		},
		{
			name:        "s3_delete_objects_empty_query_value_and_xml_body",
			service:     "s3",
			method:      "POST",
			host:        "127.0.0.1:9000",
			region:      "us-east-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/example-bucket",
			query: []HeaderPair{
				{Name: "delete", Value: ""},
			},
			headers: []HeaderPair{
				{Name: "Content-Type", Value: "application/xml"},
			},
			body: xmlDelete,
		},
		{
			name:        "s3_headers_case_whitespace_and_duplicates",
			service:     "s3",
			method:      "PUT",
			host:        "127.0.0.1:9000",
			region:      "us-east-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/example-bucket/meta.txt",
			headers: []HeaderPair{
				{Name: "X-Amz-Meta-Zeta", Value: "  alpha   beta   gamma  "},
				{Name: "x-amz-meta-alpha", Value: "first"},
				{Name: "X-Amz-Meta-Alpha", Value: "  second   value "},
				{Name: "Content-Type", Value: "text/plain; charset=utf-8"},
			},
			body: []byte("metadata test"),
		},
		{
			name:        "s3_query_utf8_and_unreserved",
			service:     "s3",
			method:      "GET",
			host:        "s3.us-east-1.amazonaws.com",
			region:      "us-east-1",
			unixSeconds: 1735689600, // 2025-01-01T00:00:00Z
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/example-bucket",
			query: []HeaderPair{
				{Name: "list-type", Value: "2"},
				{Name: "prefix", Value: "café~1_2-3.4/🚀"},
			},
		},
		{
			name:        "dynamodb_post_getitem_loopback",
			service:     "dynamodb",
			method:      "POST",
			host:        "127.0.0.1:8000",
			region:      "us-east-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/",
			headers: []HeaderPair{
				{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
				{Name: "X-Amz-Target", Value: "DynamoDB_20120810.GetItem"},
			},
			body: jsonGetItem,
		},
		{
			name:         "dynamodb_post_putitem_utf8_with_session_token",
			service:      "dynamodb",
			method:       "POST",
			host:         "dynamodb.us-east-2.amazonaws.com",
			region:       "us-east-2",
			unixSeconds:  1735689600,
			accessKey:    testAccessKey,
			secretKey:    testSecretKey,
			sessionToken: testSessionToken,
			path:         "/",
			headers: []HeaderPair{
				{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
				{Name: "X-Amz-Target", Value: "DynamoDB_20120810.PutItem"},
			},
			body: jsonUTF8,
		},
		{
			name:        "dynamodb_post_epoch_timestamp",
			service:     "dynamodb",
			method:      "POST",
			host:        "dynamodb.us-east-1.amazonaws.com",
			region:      "us-east-1",
			unixSeconds: 0, // 1970-01-01T00:00:00Z
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/",
			headers: []HeaderPair{
				{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
				{Name: "X-Amz-Target", Value: "DynamoDB_20120810.Query"},
			},
			body: []byte(`{"TableName":"t"}`),
		},
		{
			name:        "s3_path_raw_slashes_and_dot_segments",
			service:     "s3",
			method:      "GET",
			host:        "127.0.0.1:9000",
			region:      "us-east-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/example-bucket/a//b/./c/../d",
		},
		{
			name:        "s3_put_unsigned_payload_header",
			service:     "s3",
			method:      "PUT",
			host:        "127.0.0.1:9000",
			region:      "us-east-2",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/example-bucket/stream/blob.bin",
			headers: []HeaderPair{
				{Name: "X-Amz-Content-Sha256", Value: "UNSIGNED-PAYLOAD"},
				{Name: "Content-Type", Value: "application/octet-stream"},
			},
			body: binaryBody,
		},
		{
			name:         "s3_presupplied_content_length_and_token",
			service:      "s3",
			method:       "PUT",
			host:         "localhost:9000",
			region:       "us-west-2",
			unixSeconds:  1735689600,
			accessKey:    testAccessKey,
			secretKey:    testSecretKey,
			sessionToken: testSessionToken,
			path:         "/example-bucket/prefix/item~1.bin",
			headers: []HeaderPair{
				{Name: "Content-Length", Value: strconv.Itoa(len(binaryBody))},
				{Name: "Content-Type", Value: "application/octet-stream"},
				{Name: "X-Amz-Meta-Tag", Value: "  v1   release  "},
			},
			body: binaryBody,
		},
		{
			name:        "non_s3_sts_double_escaped_path",
			service:     "sts",
			method:      "GET",
			host:        "sts.us-east-1.amazonaws.com",
			region:      "us-east-1",
			unixSeconds: uint64(defaultUnixTime),
			accessKey:   testAccessKey,
			secretKey:   testSecretKey,
			path:        "/role/name with space/star*val",
			query: []HeaderPair{
				{Name: "Action", Value: "GetCallerIdentity"},
				{Name: "Version", Value: "2011-06-15"},
			},
		},
	}

	vectors := make([]SigV4Vector, 0, len(specs))
	for _, spec := range specs {
		v, err := signSpecWithGoSDK(spec)
		if err != nil {
			return SigV4FixtureFile{}, err
		}
		vectors = append(vectors, v)
	}
	return SigV4FixtureFile{
		Generator: "aws-sdk-go-v2/aws/signer/v4",
		Vectors:   vectors,
	}, nil
}

// fixedTimeSigner wraps the official v4.Signer with a deterministic clock and
// normalizes SDK-internal random invocation IDs so protocol fixtures are 100% reproducible.
type fixedTimeSigner struct {
	inner v4.HTTPSigner
	now   time.Time
}

func canonicalizeJSONBytes(raw []byte) ([]byte, error) {
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

func (s fixedTimeSigner) SignHTTP(
	ctx context.Context,
	creds aws.Credentials,
	r *http.Request,
	payloadHash string,
	service string,
	region string,
	_ time.Time,
	optFns ...func(*v4.SignerOptions),
) error {
	if r.Header.Get("Amz-Sdk-Invocation-Id") != "" {
		r.Header.Set("Amz-Sdk-Invocation-Id", fixedInvocation)
	}
	return s.inner.SignHTTP(ctx, creds, r, payloadHash, service, region, s.now, optFns...)
}

// canonicalizeDynamoDBBody re-encodes the serialized DynamoDB JSON request body
// with sorted keys before payload hashing and SigV4 signing so Go map iteration
// order never introduces non-determinism across fixture regenerations.
func canonicalizeDynamoDBBody(stack *middleware.Stack) error {
	return stack.Build.Add(middleware.BuildMiddlewareFunc(
		"CanonicalizeDynamoDBBody",
		func(ctx context.Context, in middleware.BuildInput, next middleware.BuildHandler) (middleware.BuildOutput, middleware.Metadata, error) {
			if req, ok := in.Request.(*smithyhttp.Request); ok {
				if stream := req.GetStream(); stream != nil {
					raw, err := io.ReadAll(stream)
					if err != nil {
						return middleware.BuildOutput{}, middleware.Metadata{}, err
					}
					canon, err := canonicalizeJSONBytes(raw)
					if err != nil {
						return middleware.BuildOutput{}, middleware.Metadata{}, err
					}
					req, err = req.SetStream(bytes.NewReader(canon))
					if err != nil {
						return middleware.BuildOutput{}, middleware.Metadata{}, err
					}
					in.Request = req
				}
			}
			return next.HandleBuild(ctx, in)
		},
	), middleware.After)
}

type mockHTTPClient struct {
	captured *CapturedWireRequest
	resp     MockWireResponse
}

func (m *mockHTTPClient) Do(req *http.Request) (*http.Response, error) {
	var bodyBytes []byte
	if req.Body != nil {
		var err error
		bodyBytes, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		_ = req.Body.Close()
	}

	headers := flattenSortedHeaders(req.Header, req.ContentLength)
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	escapedPath := req.URL.EscapedPath()
	if len(req.URL.Opaque) > 0 {
		op := req.URL.Opaque
		if idx := strings.Index(op, "?"); idx >= 0 {
			op = op[:idx]
		}
		op = strings.TrimPrefix(op, "//")
		if idx := strings.Index(op, "/"); idx >= 0 {
			escapedPath = op[idx:]
		}
	}
	if escapedPath == "" {
		escapedPath = "/"
	}
	target := escapedPath
	if req.URL.RawQuery != "" {
		target = escapedPath + "?" + req.URL.RawQuery
	}

	amzDate := req.Header.Get("X-Amz-Date")
	var unixSec uint64
	if t, err := time.Parse("20060102T150405Z", amzDate); err == nil {
		unixSec = uint64(t.Unix())
	}

	captured := &CapturedWireRequest{
		Method:        req.Method,
		Host:          host,
		EscapedPath:   escapedPath,
		RawQuery:      req.URL.RawQuery,
		Target:        target,
		Headers:       headers,
		BodyHex:       hex.EncodeToString(bodyBytes),
		UnixSeconds:   unixSec,
		Authorization: req.Header.Get("Authorization"),
		AmzDate:       amzDate,
		ContentSHA256: req.Header.Get("X-Amz-Content-Sha256"),
	}
	if isPrintableUTF8(bodyBytes) {
		captured.BodyText = string(bodyBytes)
	}
	m.captured = captured

	respBody, err := hex.DecodeString(m.resp.BodyHex)
	if err != nil {
		return nil, err
	}
	hdr := make(http.Header, len(m.resp.Headers))
	for _, h := range m.resp.Headers {
		hdr.Add(h.Name, h.Value)
	}
	return &http.Response{
		StatusCode:    m.resp.Status,
		Status:        fmt.Sprintf("%d %s", m.resp.Status, http.StatusText(m.resp.Status)),
		Header:        hdr,
		Body:          io.NopCloser(bytes.NewReader(respBody)),
		ContentLength: int64(len(respBody)),
		Request:       req,
	}, nil
}

func flattenSortedHeaders(h http.Header, contentLength int64) []HeaderPair {
	merged := make(http.Header, len(h)+1)
	for k, vs := range h {
		// Omit User-Agent: ignored by SigV4 and encodes host OS/arch/Go patch version.
		if strings.EqualFold(k, "user-agent") {
			continue
		}
		merged[strings.ToLower(k)] = append([]string(nil), vs...)
	}
	if contentLength > 0 && len(merged["content-length"]) == 0 {
		merged["content-length"] = []string{strconv.FormatInt(contentLength, 10)}
	}
	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]HeaderPair, 0, len(keys))
	for _, k := range keys {
		for _, v := range merged[k] {
			out = append(out, HeaderPair{Name: k, Value: v})
		}
	}
	return out
}

func isPrintableUTF8(b []byte) bool {
	for _, c := range b {
		if c < 0x20 && c != '\n' && c != '\r' && c != '\t' {
			return false
		}
		if c >= 0x7f {
			// allow UTF-8 strings if valid, reject raw binary with high bytes + control bytes
			continue
		}
	}
	return len(b) > 0 && bytes.Equal([]byte(string(b)), b)
}

func makeMockResp(status int, headers []HeaderPair, body []byte) MockWireResponse {
	r := MockWireResponse{
		Status:  status,
		Headers: nonNilPairs(headers),
		BodyHex: hex.EncodeToString(body),
	}
	if isPrintableUTF8(body) {
		r.BodyText = string(body)
	}
	return r
}

func extractAPIError(err error) map[string]any {
	out := map[string]any{"ok": false}
	var respErr *smithyhttp.ResponseError
	if errors.As(err, &respErr) {
		out["status"] = respErr.HTTPStatusCode()
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		out["code"] = apiErr.ErrorCode()
		out["message"] = apiErr.ErrorMessage()
	}
	return out
}

func buildS3ProtocolCases() (ProtocolFixtureFile, error) {
	ctx := context.Background()
	signTime := time.Unix(defaultUnixTime, 0).UTC()
	endpoint := "http://127.0.0.1:9000"
	region := "us-east-2"

	options := s3.Options{
		Region:                     region,
		BaseEndpoint:               aws.String(endpoint),
		UsePathStyle:               true,
		Credentials:                credentials.NewStaticCredentialsProvider(testAccessKey, testSecretKey, ""),
		HTTPSignerV4:               fixedTimeSigner{inner: v4.NewSigner(), now: signTime},
		RetryMaxAttempts:           1,
		DisableClockSkewCorrection: true,
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	}
	newClient := func(mock *mockHTTPClient) *s3.Client {
		return s3.New(options, func(o *s3.Options) { o.HTTPClient = mock })
	}

	var cases []ProtocolCase

	// 1. PutObject with If-None-Match: * and binary payload
	{
		body := []byte{0x45, 0x54, 0x48, 0x43, 0x01, 0x00, 0xff, 0xfe}
		resp := makeMockResp(200, []HeaderPair{
			{Name: "ETag", Value: `"d41d8cd98f00b204e9800998ecf8427e"`},
		}, nil)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		out, err := client.PutObject(ctx, &s3.PutObjectInput{
			Bucket:      aws.String("example-bucket"),
			Key:         aws.String("projects/sample-1/reports/up-1/0"),
			IfNoneMatch: aws.String("*"),
			ContentType: aws.String("application/octet-stream"),
			Body:        bytes.NewReader(body),
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("s3 put_object: %w", err)
		}
		cases = append(cases, ProtocolCase{
			Name:      "s3_put_object_create_only",
			Operation: "PutObject",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded: map[string]any{
				"ok":   true,
				"etag": aws.ToString(out.ETag),
			},
		})
	}

	// 2. PutObject 412 PreconditionFailed error
	{
		errXML := []byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>PreconditionFailed</Code><Message>At least one of the pre-conditions you specified did not hold</Message><Condition>If-None-Match</Condition><RequestId>REQ123</RequestId></Error>`)
		resp := makeMockResp(412, []HeaderPair{
			{Name: "Content-Type", Value: "application/xml"},
		}, errXML)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		_, err := client.PutObject(ctx, &s3.PutObjectInput{
			Bucket:      aws.String("example-bucket"),
			Key:         aws.String("projects/sample-1/reports/up-1/0"),
			IfNoneMatch: aws.String("*"),
			Body:        bytes.NewReader([]byte("dup")),
		})
		if err == nil {
			return ProtocolFixtureFile{}, errors.New("s3 put_object_412: expected error")
		}
		cases = append(cases, ProtocolCase{
			Name:      "s3_put_object_precondition_failed",
			Operation: "PutObject",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded:   extractAPIError(err),
		})
	}

	// 3. GetObject full binary object with special characters in key
	{
		payload := []byte{0x00, 0x01, 0x02, 0x03, 0xde, 0xad, 0xbe, 0xef}
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Length", Value: strconv.Itoa(len(payload))},
			{Name: "ETag", Value: `"0123456789abcdef"`},
			{Name: "Content-Type", Value: "application/octet-stream"},
		}, payload)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		out, err := client.GetObject(ctx, &s3.GetObjectInput{
			Bucket: aws.String("example-bucket"),
			Key:    aws.String("dir with spaces/plus+key/café.bin"),
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("s3 get_object_full: %w", err)
		}
		gotBody, err := io.ReadAll(out.Body)
		_ = out.Body.Close()
		if err != nil {
			return ProtocolFixtureFile{}, err
		}
		cases = append(cases, ProtocolCase{
			Name:      "s3_get_object_full_special_key",
			Operation: "GetObject",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded: map[string]any{
				"ok":             true,
				"body_hex":       hex.EncodeToString(gotBody),
				"content_length": aws.ToInt64(out.ContentLength),
				"etag":           aws.ToString(out.ETag),
			},
		})
	}

	// 4. GetObject ranged 206 Partial Content
	{
		payload := []byte("456789ab")
		resp := makeMockResp(206, []HeaderPair{
			{Name: "Content-Length", Value: "8"},
			{Name: "Content-Range", Value: "bytes 4-11/20"},
			{Name: "ETag", Value: `"rangeetag001"`},
		}, payload)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		out, err := client.GetObject(ctx, &s3.GetObjectInput{
			Bucket: aws.String("example-bucket"),
			Key:    aws.String("projects/sample-1/reports/up-1/0"),
			Range:  aws.String("bytes=4-11"),
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("s3 get_object_range: %w", err)
		}
		gotBody, err := io.ReadAll(out.Body)
		_ = out.Body.Close()
		if err != nil {
			return ProtocolFixtureFile{}, err
		}
		cases = append(cases, ProtocolCase{
			Name:      "s3_get_object_range_206",
			Operation: "GetObject",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded: map[string]any{
				"ok":             true,
				"body_hex":       hex.EncodeToString(gotBody),
				"content_length": aws.ToInt64(out.ContentLength),
				"content_range":  aws.ToString(out.ContentRange),
				"etag":           aws.ToString(out.ETag),
			},
		})
	}

	// 5. GetObject 404 NoSuchKey
	{
		errXML := []byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>The specified key does not exist.</Message><Key>missing/obj</Key><RequestId>REQ404</RequestId></Error>`)
		resp := makeMockResp(404, []HeaderPair{
			{Name: "Content-Type", Value: "application/xml"},
		}, errXML)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		_, err := client.GetObject(ctx, &s3.GetObjectInput{
			Bucket: aws.String("example-bucket"),
			Key:    aws.String("missing/obj"),
		})
		if err == nil {
			return ProtocolFixtureFile{}, errors.New("s3 get_object_404: expected error")
		}
		cases = append(cases, ProtocolCase{
			Name:      "s3_get_object_no_such_key",
			Operation: "GetObject",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded:   extractAPIError(err),
		})
	}

	// 6. GetObject 416 InvalidRange
	{
		errXML := []byte(`<?xml version="1.0" encoding="UTF-8"?><Error><Code>InvalidRange</Code><Message>The requested range is not satisfiable</Message><ActualObjectSize>20</ActualObjectSize></Error>`)
		resp := makeMockResp(416, []HeaderPair{
			{Name: "Content-Type", Value: "application/xml"},
		}, errXML)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		_, err := client.GetObject(ctx, &s3.GetObjectInput{
			Bucket: aws.String("example-bucket"),
			Key:    aws.String("projects/sample-1/reports/up-1/0"),
			Range:  aws.String("bytes=100-199"),
		})
		if err == nil {
			return ProtocolFixtureFile{}, errors.New("s3 get_object_416: expected error")
		}
		cases = append(cases, ProtocolCase{
			Name:      "s3_get_object_invalid_range",
			Operation: "GetObject",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded:   extractAPIError(err),
		})
	}

	// 7. ListObjectsV2 with prefix, continuation token, max-keys, XML entity escaping
	{
		listXML := []byte(`<?xml version="1.0" encoding="UTF-8"?>` +
			`<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">` +
			`<Name>example-bucket</Name>` +
			`<Prefix>projects/sample-1/</Prefix>` +
			`<KeyCount>2</KeyCount>` +
			`<MaxKeys>2</MaxKeys>` +
			`<IsTruncated>true</IsTruncated>` +
			`<NextContinuationToken>tok+next/1==</NextContinuationToken>` +
			`<Contents>` +
			`<Key>projects/sample-1/a &amp; b &lt;1&gt;.bin</Key>` +
			`<LastModified>2023-11-14T22:13:20.000Z</LastModified>` +
			`<ETag>&quot;etag1&quot;</ETag>` +
			`<Size>4096</Size>` +
			`</Contents>` +
			`<Contents>` +
			`<Key>projects/sample-1/c.bin</Key>` +
			`<LastModified>2024-02-29T23:59:59.500Z</LastModified>` +
			`<ETag>&quot;etag2&quot;</ETag>` +
			`<Size>128</Size>` +
			`</Contents>` +
			`</ListBucketResult>`)
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/xml"},
		}, listXML)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		out, err := client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket:            aws.String("example-bucket"),
			Prefix:            aws.String("projects/sample-1/"),
			ContinuationToken: aws.String("tok+prev/0=="),
			MaxKeys:           aws.Int32(2),
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("s3 list_objects_v2: %w", err)
		}
		objs := make([]map[string]any, 0, len(out.Contents))
		for _, c := range out.Contents {
			objs = append(objs, map[string]any{
				"key":              aws.ToString(c.Key),
				"size":             aws.ToInt64(c.Size),
				"last_modified_ms": c.LastModified.UTC().UnixMilli(),
				"etag":             aws.ToString(c.ETag),
			})
		}
		cases = append(cases, ProtocolCase{
			Name:      "s3_list_objects_v2_paginated_xml_entities",
			Operation: "ListObjectsV2",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded: map[string]any{
				"ok":                      true,
				"is_truncated":            aws.ToBool(out.IsTruncated),
				"next_continuation_token": aws.ToString(out.NextContinuationToken),
				"key_count":               aws.ToInt32(out.KeyCount),
				"objects":                 objs,
			},
		})
	}

	// 8. DeleteObject 204
	{
		resp := makeMockResp(204, []HeaderPair{
			{Name: "x-amz-delete-marker", Value: "true"},
			{Name: "x-amz-version-id", Value: "v12345"},
		}, nil)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		out, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{
			Bucket: aws.String("example-bucket"),
			Key:    aws.String("projects/sample-1/reports/up-1/0"),
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("s3 delete_object: %w", err)
		}
		cases = append(cases, ProtocolCase{
			Name:      "s3_delete_object_204",
			Operation: "DeleteObject",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded: map[string]any{
				"ok":            true,
				"delete_marker": aws.ToBool(out.DeleteMarker),
				"version_id":    aws.ToString(out.VersionId),
			},
		})
	}

	// 9. DeleteObjects batch delete with partial per-key errors
	{
		delRespXML := []byte(`<?xml version="1.0" encoding="UTF-8"?>` +
			`<DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">` +
			`<Deleted><Key>a/ok.bin</Key></Deleted>` +
			`<Error><Key>a/denied &amp; locked.bin</Key><Code>AccessDenied</Code><Message>Access Denied</Message></Error>` +
			`</DeleteResult>`)
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/xml"},
		}, delRespXML)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		// Go omits the algorithm header for implicit CRC32. Select it
		// explicitly to capture the signed header Blood sends by default.
		out, err := client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
			Bucket:            aws.String("example-bucket"),
			ChecksumAlgorithm: s3types.ChecksumAlgorithmCrc32,
			Delete: &s3types.Delete{
				Quiet: aws.Bool(false),
				Objects: []s3types.ObjectIdentifier{
					{Key: aws.String("a/ok.bin")},
					{Key: aws.String("a/denied & locked.bin")},
				},
			},
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("s3 delete_objects: %w", err)
		}
		deleted := make([]string, 0, len(out.Deleted))
		for _, d := range out.Deleted {
			deleted = append(deleted, aws.ToString(d.Key))
		}
		errs := make([]map[string]any, 0, len(out.Errors))
		for _, e := range out.Errors {
			errs = append(errs, map[string]any{
				"key":     aws.ToString(e.Key),
				"code":    aws.ToString(e.Code),
				"message": aws.ToString(e.Message),
			})
		}
		cases = append(cases, ProtocolCase{
			Name:      "s3_delete_objects_partial_error",
			Operation: "DeleteObjects",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded: map[string]any{
				"ok":      true,
				"deleted": deleted,
				"errors":  errs,
			},
		})
	}

	// HEAD returns metadata without an object body.
	{
		resp := makeMockResp(200, []HeaderPair{
			{Name: "ETag", Value: `"abc"`},
			{Name: "Content-Type", Value: "text/plain"},
			{Name: "Content-Length", Value: "1234"},
			{Name: "X-Amz-Version-Id", Value: "v+3"},
		}, nil)
		mock := &mockHTTPClient{resp: resp}
		out, err := newClient(mock).HeadObject(ctx, &s3.HeadObjectInput{
			Bucket: aws.String("example-bucket"), Key: aws.String("projects/sample 1.txt"), VersionId: aws.String("v+3"),
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("s3 head_object: %w", err)
		}
		cases = append(cases, ProtocolCase{
			Name: "s3_head_object_version", Operation: "HeadObject", Region: region,
			AccessKey: testAccessKey, SecretKey: testSecretKey, Request: *mock.captured, Response: resp,
			Decoded: map[string]any{
				"etag": aws.ToString(out.ETag), "content_length": aws.ToInt64(out.ContentLength),
				"content_type": aws.ToString(out.ContentType), "version_id": aws.ToString(out.VersionId),
			},
		})
	}

	headerCases, err := s3HeaderCases(ctx, options)
	if err != nil {
		return ProtocolFixtureFile{}, err
	}
	cases = append(cases, headerCases...)

	return ProtocolFixtureFile{
		Generator: "aws-sdk-go-v2/service/s3",
		Cases:     cases,
	}, nil
}

func summarizeAttr(av ddbtypes.AttributeValue) any {
	switch v := av.(type) {
	case *ddbtypes.AttributeValueMemberS:
		return map[string]any{"S": v.Value}
	case *ddbtypes.AttributeValueMemberN:
		return map[string]any{"N": v.Value}
	case *ddbtypes.AttributeValueMemberB:
		return map[string]any{"B": base64.StdEncoding.EncodeToString(v.Value)}
	case *ddbtypes.AttributeValueMemberBOOL:
		return map[string]any{"BOOL": v.Value}
	case *ddbtypes.AttributeValueMemberNULL:
		return map[string]any{"NULL": v.Value}
	case *ddbtypes.AttributeValueMemberSS:
		return map[string]any{"SS": v.Value}
	case *ddbtypes.AttributeValueMemberNS:
		return map[string]any{"NS": v.Value}
	case *ddbtypes.AttributeValueMemberBS:
		xs := make([]string, len(v.Value))
		for i, bs := range v.Value {
			xs[i] = base64.StdEncoding.EncodeToString(bs)
		}
		return map[string]any{"BS": xs}
	case *ddbtypes.AttributeValueMemberL:
		xs := make([]any, len(v.Value))
		for i, elem := range v.Value {
			xs[i] = summarizeAttr(elem)
		}
		return map[string]any{"L": xs}
	case *ddbtypes.AttributeValueMemberM:
		m := make(map[string]any, len(v.Value))
		for k, elem := range v.Value {
			m[k] = summarizeAttr(elem)
		}
		return map[string]any{"M": m}
	default:
		return nil
	}
}

func summarizeItem(item map[string]ddbtypes.AttributeValue) map[string]any {
	if item == nil {
		return nil
	}
	m := make(map[string]any, len(item))
	for k, v := range item {
		m[k] = summarizeAttr(v)
	}
	return m
}

func buildDynamoDBProtocolCases() (ProtocolFixtureFile, error) {
	ctx := context.Background()
	signTime := time.Unix(defaultUnixTime, 0).UTC()
	endpoint := "http://127.0.0.1:8000"
	region := "us-east-2"

	newClient := func(mock *mockHTTPClient) *dynamodb.Client {
		return dynamodb.New(dynamodb.Options{
			Region:                          region,
			BaseEndpoint:                    aws.String(endpoint),
			Credentials:                     credentials.NewStaticCredentialsProvider(testAccessKey, testSecretKey, ""),
			HTTPClient:                      mock,
			HTTPSignerV4:                    fixedTimeSigner{inner: v4.NewSigner(), now: signTime},
			RetryMaxAttempts:                1,
			DisableClockSkewCorrection:      true,
			DisableValidateResponseChecksum: true,
			APIOptions:                      []func(*middleware.Stack) error{canonicalizeDynamoDBBody},
		})
	}

	var cases []ProtocolCase

	// 1. GetItem with ConsistentRead + all 10 AttributeValue types in response
	{
		respBody := []byte(`{"Item":{` +
			`"PK":{"S":"ORDER#101"},` +
			`"SK":{"S":"DETAILS"},` +
			`"Version":{"N":"42"},` +
			`"RawBytes":{"B":"AAEC/w=="},` +
			`"Active":{"BOOL":true},` +
			`"DeletedAt":{"NULL":true},` +
			`"Tags":{"SS":["alpha","beta"]},` +
			`"Scores":{"NS":["1","2.5","-9"]},` +
			`"Blobs":{"BS":["AQID","BAUG"]},` +
			`"List":{"L":[{"S":"nested"},{"N":"7"},{"BOOL":false},{"NULL":true}]},` +
			`"Meta":{"M":{"Owner":{"S":"u1"},"Size":{"N":"1024"}}}` +
			`},"ConsumedCapacity":{"TableName":"example-items","CapacityUnits":1.0}}`)
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, respBody)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		out, err := client.GetItem(ctx, &dynamodb.GetItemInput{
			TableName: aws.String("example-items"),
			Key: map[string]ddbtypes.AttributeValue{
				"PK": &ddbtypes.AttributeValueMemberS{Value: "ORDER#101"},
				"SK": &ddbtypes.AttributeValueMemberS{Value: "DETAILS"},
			},
			ConsistentRead:         aws.Bool(true),
			ReturnConsumedCapacity: ddbtypes.ReturnConsumedCapacityTotal,
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("ddb get_item_all_types: %w", err)
		}
		cases = append(cases, ProtocolCase{
			Name:      "ddb_get_item_all_attribute_types",
			Operation: "GetItem",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded: map[string]any{
				"ok":                true,
				"item":              summarizeItem(out.Item),
				"consumed_capacity": aws.ToFloat64(out.ConsumedCapacity.CapacityUnits),
			},
		})
	}

	// 2. GetItem missing item -> empty JSON {}
	{
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, []byte(`{}`))
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		out, err := client.GetItem(ctx, &dynamodb.GetItemInput{
			TableName: aws.String("example-items"),
			Key: map[string]ddbtypes.AttributeValue{
				"PK": &ddbtypes.AttributeValueMemberS{Value: "MISSING"},
				"SK": &ddbtypes.AttributeValueMemberS{Value: "NONE"},
			},
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("ddb get_item_missing: %w", err)
		}
		cases = append(cases, ProtocolCase{
			Name:      "ddb_get_item_missing",
			Operation: "GetItem",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded: map[string]any{
				"ok":    true,
				"found": len(out.Item) > 0,
			},
		})
	}

	// 3. PutItem with ConditionExpression + ExpressionAttributeNames/Values + binary/nested attrs
	{
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, []byte(`{}`))
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		_, err := client.PutItem(ctx, &dynamodb.PutItemInput{
			TableName: aws.String("example-items"),
			Item: map[string]ddbtypes.AttributeValue{
				"PK":      &ddbtypes.AttributeValueMemberS{Value: "ORDER#101"},
				"SK":      &ddbtypes.AttributeValueMemberS{Value: "DETAILS"},
				"Seq":     &ddbtypes.AttributeValueMemberN{Value: "10"},
				"Digest":  &ddbtypes.AttributeValueMemberB{Value: []byte{0x00, 0x01, 0x02, 0xff}},
				"Active":  &ddbtypes.AttributeValueMemberBOOL{Value: true},
				"Deleted": &ddbtypes.AttributeValueMemberNULL{Value: true},
			},
			ConditionExpression: aws.String("attribute_not_exists(PK) OR #seq = :expected"),
			ExpressionAttributeNames: map[string]string{
				"#seq": "Seq",
			},
			ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{
				":expected": &ddbtypes.AttributeValueMemberN{Value: "9"},
			},
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("ddb put_item: %w", err)
		}
		cases = append(cases, ProtocolCase{
			Name:      "ddb_put_item_conditional",
			Operation: "PutItem",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded:   map[string]any{"ok": true},
		})
	}

	// 4. PutItem 400 ConditionalCheckFailedException
	{
		errBody := []byte(`{"__type":"com.amazonaws.dynamodb.v20120810#ConditionalCheckFailedException","message":"The conditional request failed"}`)
		resp := makeMockResp(400, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, errBody)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		_, err := client.PutItem(ctx, &dynamodb.PutItemInput{
			TableName: aws.String("example-items"),
			Item: map[string]ddbtypes.AttributeValue{
				"PK": &ddbtypes.AttributeValueMemberS{Value: "ORDER#101"},
				"SK": &ddbtypes.AttributeValueMemberS{Value: "DETAILS"},
			},
			ConditionExpression: aws.String("attribute_not_exists(PK)"),
		})
		if err == nil {
			return ProtocolFixtureFile{}, errors.New("ddb put_item_conditional_failed: expected error")
		}
		cases = append(cases, ProtocolCase{
			Name:      "ddb_put_item_conditional_check_failed",
			Operation: "PutItem",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded:   extractAPIError(err),
		})
	}

	// 5. UpdateItem with ReturnValues ALL_NEW
	{
		respBody := []byte(`{"Attributes":{"PK":{"S":"PROJECT#1"},"SK":{"S":"HEAD"},"Revision":{"N":"3"}}}`)
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, respBody)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		out, err := client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
			TableName: aws.String("example-items"),
			Key: map[string]ddbtypes.AttributeValue{
				"PK": &ddbtypes.AttributeValueMemberS{Value: "PROJECT#1"},
				"SK": &ddbtypes.AttributeValueMemberS{Value: "HEAD"},
			},
			UpdateExpression:    aws.String("SET Revision = Revision + :inc"),
			ConditionExpression: aws.String("Revision = :cur"),
			ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{
				":inc": &ddbtypes.AttributeValueMemberN{Value: "1"},
				":cur": &ddbtypes.AttributeValueMemberN{Value: "2"},
			},
			ReturnValues: ddbtypes.ReturnValueAllNew,
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("ddb update_item: %w", err)
		}
		cases = append(cases, ProtocolCase{
			Name:      "ddb_update_item_return_all_new",
			Operation: "UpdateItem",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded: map[string]any{
				"ok":         true,
				"attributes": summarizeItem(out.Attributes),
			},
		})
	}

	// 6. DeleteItem with ConditionExpression
	{
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, []byte(`{}`))
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		_, err := client.DeleteItem(ctx, &dynamodb.DeleteItemInput{
			TableName: aws.String("example-items"),
			Key: map[string]ddbtypes.AttributeValue{
				"PK": &ddbtypes.AttributeValueMemberS{Value: "PROJECT#1"},
				"SK": &ddbtypes.AttributeValueMemberS{Value: "TMP#9"},
			},
			ConditionExpression: aws.String("attribute_exists(PK)"),
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("ddb delete_item: %w", err)
		}
		cases = append(cases, ProtocolCase{
			Name:      "ddb_delete_item_conditional",
			Operation: "DeleteItem",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded:   map[string]any{"ok": true},
		})
	}

	// 7. Query with GSI, Limit, ScanIndexForward=false, ExclusiveStartKey, LastEvaluatedKey
	{
		respBody := []byte(`{"Items":[{"PK":{"S":"PROJECT#1"},"SK":{"S":"TASK#a"},"Work":{"S":"events"}}],"Count":1,"ScannedCount":1,"LastEvaluatedKey":{"PK":{"S":"PROJECT#1"},"SK":{"S":"TASK#a"}}}`)
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, respBody)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		out, err := client.Query(ctx, &dynamodb.QueryInput{
			TableName:              aws.String("example-items"),
			IndexName:              aws.String("Work"),
			KeyConditionExpression: aws.String("#w = :w"),
			ExpressionAttributeNames: map[string]string{
				"#w": "Work",
			},
			ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{
				":w": &ddbtypes.AttributeValueMemberS{Value: "events"},
			},
			Limit:            aws.Int32(10),
			ScanIndexForward: aws.Bool(false),
			ExclusiveStartKey: map[string]ddbtypes.AttributeValue{
				"PK": &ddbtypes.AttributeValueMemberS{Value: "PROJECT#0"},
				"SK": &ddbtypes.AttributeValueMemberS{Value: "TASK#0"},
			},
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("ddb query: %w", err)
		}
		items := make([]map[string]any, 0, len(out.Items))
		for _, it := range out.Items {
			items = append(items, summarizeItem(it))
		}
		cases = append(cases, ProtocolCase{
			Name:      "ddb_query_gsi_paginated",
			Operation: "Query",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded: map[string]any{
				"ok":                 true,
				"count":              out.Count,
				"scanned_count":      out.ScannedCount,
				"items":              items,
				"last_evaluated_key": summarizeItem(out.LastEvaluatedKey),
			},
		})
	}

	// 8. BatchWriteItem with PutRequest + DeleteRequest + UnprocessedItems
	{
		respBody := []byte(`{"UnprocessedItems":{"example-items":[{"DeleteRequest":{"Key":{"PK":{"S":"PROJECT#1"},"SK":{"S":"DEL#2"}}}}]}}`)
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, respBody)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		out, err := client.BatchWriteItem(ctx, &dynamodb.BatchWriteItemInput{
			RequestItems: map[string][]ddbtypes.WriteRequest{
				"example-items": {
					{
						PutRequest: &ddbtypes.PutRequest{
							Item: map[string]ddbtypes.AttributeValue{
								"PK": &ddbtypes.AttributeValueMemberS{Value: "PROJECT#1"},
								"SK": &ddbtypes.AttributeValueMemberS{Value: "PUT#1"},
							},
						},
					},
					{
						DeleteRequest: &ddbtypes.DeleteRequest{
							Key: map[string]ddbtypes.AttributeValue{
								"PK": &ddbtypes.AttributeValueMemberS{Value: "PROJECT#1"},
								"SK": &ddbtypes.AttributeValueMemberS{Value: "DEL#2"},
							},
						},
					},
				},
			},
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("ddb batch_write_item: %w", err)
		}
		cases = append(cases, ProtocolCase{
			Name:      "ddb_batch_write_item_unprocessed",
			Operation: "BatchWriteItem",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded: map[string]any{
				"ok":                      true,
				"unprocessed_table_count": len(out.UnprocessedItems["example-items"]),
			},
		})
	}

	// 9. TransactWriteItems + 400 TransactionCanceledException
	{
		errBody := []byte(`{"__type":"com.amazonaws.dynamodb.v20120810#TransactionCanceledException","Message":"Transaction cancelled, please refer cancellation reasons for specific reasons [None, ConditionalCheckFailed]","CancellationReasons":[{"Code":"None"},{"Code":"ConditionalCheckFailed","Message":"The conditional request failed"}]}`)
		resp := makeMockResp(400, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, errBody)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		_, err := client.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{
			ClientRequestToken: aws.String("req-token-001"),
			TransactItems: []ddbtypes.TransactWriteItem{
				{
					Put: &ddbtypes.Put{
						TableName: aws.String("example-items"),
						Item: map[string]ddbtypes.AttributeValue{
							"PK": &ddbtypes.AttributeValueMemberS{Value: "PROJECT#1"},
							"SK": &ddbtypes.AttributeValueMemberS{Value: "ITEM#1"},
						},
						ConditionExpression: aws.String("attribute_not_exists(PK)"),
					},
				},
				{
					ConditionCheck: &ddbtypes.ConditionCheck{
						TableName: aws.String("example-items"),
						Key: map[string]ddbtypes.AttributeValue{
							"PK": &ddbtypes.AttributeValueMemberS{Value: "PROJECT#1"},
							"SK": &ddbtypes.AttributeValueMemberS{Value: "HEAD"},
						},
						ConditionExpression: aws.String("Revision = :rev"),
						ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{
							":rev": &ddbtypes.AttributeValueMemberN{Value: "5"},
						},
					},
				},
			},
		})
		if err == nil {
			return ProtocolFixtureFile{}, errors.New("ddb transact_write_canceled: expected error")
		}
		decoded := extractAPIError(err)
		var cancelErr *ddbtypes.TransactionCanceledException
		if errors.As(err, &cancelErr) {
			reasons := make([]string, 0, len(cancelErr.CancellationReasons))
			for _, r := range cancelErr.CancellationReasons {
				reasons = append(reasons, aws.ToString(r.Code))
			}
			decoded["cancellation_reasons"] = reasons
		}
		cases = append(cases, ProtocolCase{
			Name:      "ddb_transact_write_items_canceled",
			Operation: "TransactWriteItems",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded:   decoded,
		})
	}

	// 10. ResourceNotFoundException error normalization (uppercase "Message" field & short __type)
	{
		errBody := []byte(`{"__type":"com.amazonaws.dynamodb.v20120810#ResourceNotFoundException","Message":"Requested resource not found: Table: missing-table not found"}`)
		resp := makeMockResp(400, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, errBody)
		mock := &mockHTTPClient{resp: resp}
		client := newClient(mock)
		_, err := client.GetItem(ctx, &dynamodb.GetItemInput{
			TableName: aws.String("missing-table"),
			Key: map[string]ddbtypes.AttributeValue{
				"PK": &ddbtypes.AttributeValueMemberS{Value: "K"},
			},
		})
		if err == nil {
			return ProtocolFixtureFile{}, errors.New("ddb resource_not_found: expected error")
		}
		cases = append(cases, ProtocolCase{
			Name:      "ddb_get_item_resource_not_found",
			Operation: "GetItem",
			Region:    region,
			AccessKey: testAccessKey,
			SecretKey: testSecretKey,
			Request:   *mock.captured,
			Response:  resp,
			Decoded:   extractAPIError(err),
		})
	}

	// BatchGetItem may return both results and unprocessed keys with HTTP 200.
	{
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, []byte(`{"Responses":{"rows":[{"PK":{"S":"a"}}]},"UnprocessedKeys":{"rows":{"Keys":[{"PK":{"S":"b"}}],"ConsistentRead":true}}}`))
		mock := &mockHTTPClient{resp: resp}
		out, err := newClient(mock).BatchGetItem(ctx, &dynamodb.BatchGetItemInput{
			RequestItems: map[string]ddbtypes.KeysAndAttributes{
				"rows": {
					Keys: []map[string]ddbtypes.AttributeValue{
						{"PK": &ddbtypes.AttributeValueMemberS{Value: "a"}},
						{"PK": &ddbtypes.AttributeValueMemberS{Value: "b"}},
					},
					ConsistentRead: aws.Bool(true),
				},
			},
			ReturnConsumedCapacity: ddbtypes.ReturnConsumedCapacityTotal,
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("ddb batch_get_item: %w", err)
		}
		cases = append(cases, ProtocolCase{
			Name: "ddb_batch_get_item_unprocessed", Operation: "BatchGetItem", Region: region,
			AccessKey: testAccessKey, SecretKey: testSecretKey, Request: *mock.captured, Response: resp,
			Decoded: map[string]any{
				"item":            summarizeItem(out.Responses["rows"][0]),
				"unprocessed_key": summarizeItem(out.UnprocessedKeys["rows"].Keys[0]),
			},
		})
	}

	// A filtered parallel scan can return no items and still have another page.
	{
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, []byte(`{"Items":[],"Count":0,"ScannedCount":2,"LastEvaluatedKey":{"PK":{"B":"AP8="}}}`))
		mock := &mockHTTPClient{resp: resp}
		out, err := newClient(mock).Scan(ctx, &dynamodb.ScanInput{
			TableName: aws.String("rows"),
			Segment:   aws.Int32(0), TotalSegments: aws.Int32(3), Limit: aws.Int32(2),
			ConsistentRead: aws.Bool(true),
			ExclusiveStartKey: map[string]ddbtypes.AttributeValue{
				"PK": &ddbtypes.AttributeValueMemberB{Value: []byte{0, 1}},
			},
			FilterExpression:         aws.String("#n > :min"),
			ExpressionAttributeNames: map[string]string{"#n": "Count"},
			ExpressionAttributeValues: map[string]ddbtypes.AttributeValue{
				":min": &ddbtypes.AttributeValueMemberN{Value: "10"},
			},
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("ddb scan: %w", err)
		}
		cases = append(cases, ProtocolCase{
			Name: "ddb_scan_filtered_page", Operation: "Scan", Region: region,
			AccessKey: testAccessKey, SecretKey: testSecretKey, Request: *mock.captured, Response: resp,
			Decoded: map[string]any{
				"count": out.Count, "scanned_count": out.ScannedCount,
				"last_evaluated_key": summarizeItem(out.LastEvaluatedKey),
			},
		})
	}

	// Missing items preserve their position in the transaction response.
	{
		resp := makeMockResp(200, []HeaderPair{
			{Name: "Content-Type", Value: "application/x-amz-json-1.0"},
		}, []byte(`{"Responses":[{},{"Item":{"Count":{"N":"42"}}}],"ConsumedCapacity":[{"TableName":"rows","CapacityUnits":4}]}`))
		mock := &mockHTTPClient{resp: resp}
		out, err := newClient(mock).TransactGetItems(ctx, &dynamodb.TransactGetItemsInput{
			TransactItems: []ddbtypes.TransactGetItem{
				{Get: &ddbtypes.Get{
					TableName: aws.String("rows"),
					Key:       map[string]ddbtypes.AttributeValue{"PK": &ddbtypes.AttributeValueMemberS{Value: "a"}},
				}},
				{Get: &ddbtypes.Get{
					TableName:                aws.String("rows"),
					Key:                      map[string]ddbtypes.AttributeValue{"PK": &ddbtypes.AttributeValueMemberS{Value: "b"}},
					ProjectionExpression:     aws.String("#n"),
					ExpressionAttributeNames: map[string]string{"#n": "Count"},
				}},
			},
			ReturnConsumedCapacity: ddbtypes.ReturnConsumedCapacityTotal,
		})
		if err != nil {
			return ProtocolFixtureFile{}, fmt.Errorf("ddb transact_get_items: %w", err)
		}
		items := make([]map[string]any, 0, len(out.Responses))
		for _, r := range out.Responses {
			items = append(items, summarizeItem(r.Item))
		}
		cases = append(cases, ProtocolCase{
			Name: "ddb_transact_get_missing", Operation: "TransactGetItems", Region: region,
			AccessKey: testAccessKey, SecretKey: testSecretKey, Request: *mock.captured, Response: resp,
			Decoded: map[string]any{
				"items": items, "capacity_units": aws.ToFloat64(out.ConsumedCapacity[0].CapacityUnits),
			},
		})
	}

	return ProtocolFixtureFile{
		Generator: "aws-sdk-go-v2/service/dynamodb",
		Cases:     cases,
	}, nil
}

func writeJSON(path string, v any) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func main() {
	outDir := flag.String("out-dir", ".", "directory where fixture JSON files will be written")
	flag.Parse()

	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "mkdir %s: %v\n", *outDir, err)
		os.Exit(1)
	}

	sigv4Fixtures, err := buildSigV4Vectors()
	if err != nil {
		fmt.Fprintf(os.Stderr, "sigv4 fixtures: %v\n", err)
		os.Exit(1)
	}
	if err := writeJSON(filepath.Join(*outDir, "sigv4_vectors.json"), sigv4Fixtures); err != nil {
		fmt.Fprintf(os.Stderr, "write sigv4_vectors.json: %v\n", err)
		os.Exit(1)
	}

	s3Fixtures, err := buildS3ProtocolCases()
	if err != nil {
		fmt.Fprintf(os.Stderr, "s3 fixtures: %v\n", err)
		os.Exit(1)
	}
	if err := writeJSON(filepath.Join(*outDir, "s3_protocol_vectors.json"), s3Fixtures); err != nil {
		fmt.Fprintf(os.Stderr, "write s3_protocol_vectors.json: %v\n", err)
		os.Exit(1)
	}

	ddbFixtures, err := buildDynamoDBProtocolCases()
	if err != nil {
		fmt.Fprintf(os.Stderr, "dynamodb fixtures: %v\n", err)
		os.Exit(1)
	}
	if err := writeJSON(filepath.Join(*outDir, "dynamodb_protocol_vectors.json"), ddbFixtures); err != nil {
		fmt.Fprintf(os.Stderr, "write dynamodb_protocol_vectors.json: %v\n", err)
		os.Exit(1)
	}

	protocols, err := buildComputeCases()
	if err != nil {
		fmt.Fprintf(os.Stderr, "compute fixtures: %v\n", err)
		os.Exit(1)
	}
	stsFixtures, err := buildSTSCases()
	if err != nil {
		fmt.Fprintf(os.Stderr, "STS fixtures: %v\n", err)
		os.Exit(1)
	}
	protocols["sts"] = &stsFixtures
	for _, service := range []string{"ec2", "lambda", "sts", "kms", "secretsmanager", "ses", "ssm"} {
		filename := service + "_protocol_vectors.json"
		if err := writeJSON(filepath.Join(*outDir, filename), protocols[service]); err != nil {
			fmt.Fprintf(os.Stderr, "write %s: %v\n", filename, err)
			os.Exit(1)
		}
	}

	fmt.Printf("generated %d sigv4 vectors, %d s3, %d dynamodb, %d ec2, %d lambda, %d kms, %d secretsmanager, %d ses, %d ssm and %d sts protocol cases in %s\n",
		len(sigv4Fixtures.Vectors), len(s3Fixtures.Cases), len(ddbFixtures.Cases),
		len(protocols["ec2"].Cases), len(protocols["lambda"].Cases), len(protocols["kms"].Cases), len(protocols["secretsmanager"].Cases), len(protocols["ses"].Cases), len(protocols["ssm"].Cases), len(stsFixtures.Cases), *outDir)
}
