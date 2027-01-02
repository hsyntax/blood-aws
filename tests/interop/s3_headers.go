package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// Send the same versioned object through four SDK operations. Both the captured
// request headers and the typed values decoded by Go are used by the Blood tests.
func s3HeaderCases(ctx context.Context, options s3.Options) ([]ProtocolCase, error) {
	const (
		bucket      = "example-bucket"
		key         = "headers/sample.txt"
		owner       = "123456789012"
		etag        = `"v1"`
		version     = "version-1"
		kmsKey      = "alias/demo"
		mediaType   = "text/plain; charset=utf-8"
		language    = "en-US"
		disposition = `attachment; filename="sample.txt"`
		cache       = "public, max-age=60"
	)
	body := []byte("hello")
	hash := sha256.Sum256(body)
	checksum := base64.StdEncoding.EncodeToString(hash[:])
	objectHeaders := []HeaderPair{
		{"ETag", etag},
		{"x-amz-version-id", version},
		{"x-amz-checksum-sha256", checksum},
		{"x-amz-server-side-encryption", "aws:kms"},
		{"x-amz-server-side-encryption-aws-kms-key-id", kmsKey},
		{"x-amz-server-side-encryption-bucket-key-enabled", "true"},
	}
	readHeaders := append(objectHeaders,
		HeaderPair{"Content-Length", strconv.Itoa(len(body))},
		HeaderPair{"Content-Type", mediaType},
		HeaderPair{"Content-Language", language},
		HeaderPair{"Content-Disposition", disposition},
		HeaderPair{"Cache-Control", cache},
		HeaderPair{"x-amz-meta-team", "storage"},
		HeaderPair{"X-Amz-Meta-Build-Id", "42"},
	)

	mock := &mockHTTPClient{}
	options.HTTPClient = mock
	options.Credentials = credentials.NewStaticCredentialsProvider(testAccessKey, testSecretKey, testSessionToken)
	client := s3.New(options)
	var cases []ProtocolCase
	record := func(name, operation string, decoded map[string]any) {
		cases = append(cases, ProtocolCase{
			Name: "s3_headers_" + name, Operation: operation, Region: options.Region,
			AccessKey: testAccessKey, SecretKey: testSecretKey, SessionToken: testSessionToken,
			Request: *mock.captured, Response: mock.resp, Decoded: decoded,
		})
		mock.captured = nil
	}

	mock.resp = makeMockResp(200, append(objectHeaders, HeaderPair{"Content-Length", "0"}), nil)
	put, err := client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(bucket), Key: aws.String(key), ExpectedBucketOwner: aws.String(owner),
		IfNoneMatch: aws.String("*"), Body: bytes.NewReader(body), ChecksumSHA256: aws.String(checksum),
		ContentType: aws.String(mediaType), ContentLanguage: aws.String(language),
		ContentDisposition: aws.String(disposition), CacheControl: aws.String(cache),
		Metadata:             map[string]string{"team": "storage", "build-id": "42"},
		ServerSideEncryption: types.ServerSideEncryptionAwsKms, SSEKMSKeyId: aws.String(kmsKey),
		BucketKeyEnabled: aws.Bool(true),
	})
	if err != nil {
		return nil, fmt.Errorf("S3 header PutObject: %w", err)
	}
	record("put", "PutObject", map[string]any{
		"etag": aws.ToString(put.ETag), "version_id": aws.ToString(put.VersionId),
		"checksum_sha256": aws.ToString(put.ChecksumSHA256), "server_side_encryption": put.ServerSideEncryption,
		"ssekms_key_id": aws.ToString(put.SSEKMSKeyId), "bucket_key_enabled": aws.ToBool(put.BucketKeyEnabled),
	})

	mock.resp = makeMockResp(200, readHeaders, nil)
	head, err := client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(bucket), Key: aws.String(key), ExpectedBucketOwner: aws.String(owner),
		IfMatch: aws.String(etag), VersionId: aws.String(version), ChecksumMode: types.ChecksumModeEnabled,
	})
	if err != nil {
		return nil, fmt.Errorf("S3 header HeadObject: %w", err)
	}
	record("head", "HeadObject", map[string]any{
		"etag": aws.ToString(head.ETag), "version_id": aws.ToString(head.VersionId),
		"checksum_sha256": aws.ToString(head.ChecksumSHA256), "server_side_encryption": head.ServerSideEncryption,
		"ssekms_key_id": aws.ToString(head.SSEKMSKeyId), "bucket_key_enabled": aws.ToBool(head.BucketKeyEnabled),
		"content_length": aws.ToInt64(head.ContentLength), "content_type": aws.ToString(head.ContentType),
		"content_language": aws.ToString(head.ContentLanguage), "content_disposition": aws.ToString(head.ContentDisposition),
		"cache_control": aws.ToString(head.CacheControl), "metadata": head.Metadata,
	})

	// Exercise duplicate wire fields without giving a modeled singleton
	// header conflicting values. The SDK does not interpret this extension.
	mock.resp = makeMockResp(200, append(readHeaders,
		HeaderPair{"x-probe", "first"}, HeaderPair{"X-Probe", "second"},
	), body)
	get, err := client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(bucket), Key: aws.String(key), ExpectedBucketOwner: aws.String(owner),
		IfMatch: aws.String(etag), VersionId: aws.String(version), ChecksumMode: types.ChecksumModeEnabled,
	})
	if err != nil {
		return nil, fmt.Errorf("S3 header GetObject: %w", err)
	}
	// Go validates response checksums while the caller reads the body.
	data, err := io.ReadAll(get.Body)
	get.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("S3 header GetObject body: %w", err)
	}
	record("get", "GetObject", map[string]any{
		"etag": aws.ToString(get.ETag), "version_id": aws.ToString(get.VersionId),
		"checksum_sha256": aws.ToString(get.ChecksumSHA256), "server_side_encryption": get.ServerSideEncryption,
		"ssekms_key_id": aws.ToString(get.SSEKMSKeyId), "bucket_key_enabled": aws.ToBool(get.BucketKeyEnabled),
		"content_length": aws.ToInt64(get.ContentLength), "content_type": aws.ToString(get.ContentType),
		"content_language": aws.ToString(get.ContentLanguage), "content_disposition": aws.ToString(get.ContentDisposition),
		"cache_control": aws.ToString(get.CacheControl), "metadata": get.Metadata, "body_hex": hex.EncodeToString(data),
	})

	mock.resp = makeMockResp(204, []HeaderPair{
		{"x-amz-version-id", version}, {"x-amz-delete-marker", "true"},
	}, nil)
	deleted, err := client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(bucket), Key: aws.String(key), ExpectedBucketOwner: aws.String(owner),
		IfMatch: aws.String(etag), VersionId: aws.String(version),
	})
	if err != nil {
		return nil, fmt.Errorf("S3 header DeleteObject: %w", err)
	}
	record("delete", "DeleteObject", map[string]any{
		"version_id": aws.ToString(deleted.VersionId), "delete_marker": aws.ToBool(deleted.DeleteMarker),
	})
	return cases, nil
}
