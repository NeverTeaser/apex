package minio

import (
	"bytes"
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

const emptySHA256Hex = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

type cachedKey struct {
	date string
	key  []byte
}
type Client struct {
	endpoint, host, bucket, accessKey, secretKey string
	httpClient                                   *http.Client
	bucketEnsured                                atomic.Bool
	sig                                          atomic.Pointer[cachedKey]
}
type ObjectInfo struct {
	Key          string    `json:"key"`
	Size         int64     `json:"size"`
	ETag         string    `json:"etag,omitempty"`
	LastModified time.Time `json:"last_modified"`
}

func New(endpoint, bucket, accessKey, secretKey string) (*Client, error) {
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse minio endpoint %q: %w", endpoint, err)
	}
	return &Client{endpoint: endpoint, host: u.Host, bucket: cmp.Or(bucket, "ax-artifacts"), accessKey: accessKey, secretKey: secretKey, httpClient: &http.Client{Timeout: 60 * time.Second}}, nil
}
func (c *Client) Bucket() string   { return c.bucket }
func (c *Client) Endpoint() string { return c.endpoint }

func (c *Client) exec(ctx context.Context, method, subKey string, query url.Values, body []byte, contentType, op string, readBody bool, okCode int) ([]byte, string, int, error) {
	rawPath := "/" + c.bucket
	if k := strings.TrimLeft(subKey, "/"); k != "" {
		rawPath += "/" + k
	}
	amzDate := time.Now().UTC().Format("20060102T150405Z")
	dateStamp, payloadHash, canonicalURI, canonicalQuery := amzDate[:8], sha256Hex(body), encodeS3Path(rawPath), strings.ReplaceAll(query.Encode(), "+", "%20")
	scope := dateStamp + "/us-east-1/s3/aws4_request"
	sig := hex.EncodeToString(hmacSHA256(c.signingKey(dateStamp), "AWS4-HMAC-SHA256\n"+amzDate+"\n"+scope+"\n"+sha256Hex([]byte(fmt.Sprintf("%s\n%s\n%s\nhost:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n\nhost;x-amz-content-sha256;x-amz-date\n%s", method, canonicalURI, canonicalQuery, c.host, payloadHash, amzDate, payloadHash)))))
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+canonicalURI, bytes.NewReader(body))
	var resp *http.Response
	if err == nil {
		req.Host, req.URL.RawQuery = c.host, canonicalQuery
		req.Header = http.Header{"X-Amz-Date": {amzDate}, "X-Amz-Content-Sha256": {payloadHash}, "Authorization": {fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=host;x-amz-content-sha256;x-amz-date, Signature=%s", c.accessKey, scope, sig)}}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err = c.httpClient.Do(req)
	}
	if err != nil {
		c.bucketEnsured.Store(false)
		return nil, "", 0, err
	}
	defer resp.Body.Close()
	if okCode != -1 && (resp.StatusCode < 200 || resp.StatusCode >= 300) && resp.StatusCode != okCode {
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode >= 500 {
			c.bucketEnsured.Store(false)
		}
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, "", resp.StatusCode, fmt.Errorf("%s HTTP %d: %s", op, resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	if !readBody {
		_, _ = io.Copy(io.Discard, resp.Body)
		return nil, "", resp.StatusCode, nil
	}
	data, err := io.ReadAll(resp.Body)
	return data, cmp.Or(resp.Header.Get("Content-Type"), "application/octet-stream"), resp.StatusCode, err
}
func (c *Client) CheckBucket(ctx context.Context) error {
	_, _, status, err := c.exec(ctx, http.MethodHead, "", nil, nil, "", "head bucket "+c.bucket, false, -1)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		c.bucketEnsured.Store(false)
		return fmt.Errorf("head bucket %s HTTP %d", c.bucket, status)
	}
	c.bucketEnsured.Store(true)
	return nil
}
func (c *Client) EnsureBucket(ctx context.Context) error {
	if c.bucketEnsured.Load() {
		return nil
	}
	_, _, status, err := c.exec(ctx, http.MethodHead, "", nil, nil, "", "head bucket "+c.bucket, false, -1)
	if err == nil && status != http.StatusOK {
		_, _, _, err = c.exec(ctx, http.MethodPut, "", nil, nil, "", "create bucket "+c.bucket, false, http.StatusConflict)
	}
	if err == nil {
		c.bucketEnsured.Store(true)
	}
	return err
}
func (c *Client) PutObject(ctx context.Context, key, contentType string, data []byte) error {
	_, _, _, err := c.exec(ctx, http.MethodPut, key, nil, data, cmp.Or(contentType, "application/octet-stream"), "put object", false, 0)
	return err
}
func (c *Client) GetObject(ctx context.Context, key string) ([]byte, string, error) {
	data, ct, _, err := c.exec(ctx, http.MethodGet, key, nil, nil, "", "get object", true, 0)
	return data, ct, err
}
func (c *Client) DeleteObject(ctx context.Context, key string) error {
	_, _, _, err := c.exec(ctx, http.MethodDelete, key, nil, nil, "", "delete object", false, http.StatusNotFound)
	return err
}
func (c *Client) ListObjects(ctx context.Context, prefix string) ([]ObjectInfo, error) {
	data, _, _, err := c.exec(ctx, http.MethodGet, "", url.Values{"list-type": {"2"}, "prefix": {strings.TrimLeft(prefix, "/")}}, nil, "", "list objects", true, 0)
	parsed := struct{ Contents []ObjectInfo }{Contents: []ObjectInfo{}}
	if err == nil {
		err = xml.Unmarshal(data, &parsed)
	}
	if err != nil {
		return nil, err
	}
	for i := range parsed.Contents {
		parsed.Contents[i].ETag = strings.Trim(parsed.Contents[i].ETag, "\"")
	}
	slices.SortFunc(parsed.Contents, func(a, b ObjectInfo) int { return b.LastModified.Compare(a.LastModified) })
	return parsed.Contents, nil
}
func (c *Client) signingKey(date string) []byte {
	if p := c.sig.Load(); p != nil && p.date == date {
		return p.key
	}
	k := hmacSHA256(hmacSHA256(hmacSHA256(hmacSHA256([]byte("AWS4"+c.secretKey), date), "us-east-1"), "s3"), "aws4_request")
	c.sig.Store(&cachedKey{date, k})
	return k
}
func sha256Hex(data []byte) string {
	if len(data) == 0 {
		return emptySHA256Hex
	}
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}
func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}
func encodeS3Path(p string) string {
	return "/" + strings.ReplaceAll(strings.ReplaceAll(url.QueryEscape(strings.TrimPrefix(p, "/")), "+", "%20"), "%2F", "/")
}
