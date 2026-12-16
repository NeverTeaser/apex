package minio

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func chk(t *testing.T, ok bool, msg string, args ...any) {
	t.Helper()
	if !ok {
		t.Fatalf(msg, args...)
	}
}
func TestMinioClientCRUDListAndSigV4(t *testing.T) {
	var mu sync.Mutex
	bucketExists, objects, lastAuth, lastDate, lastHash := false, map[string][2]string{}, "", "", ""
	const listXML = `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Contents><Key>tasks/a/old.txt</Key><LastModified>2026-01-01T10:00:00Z</LastModified><ETag>"etag-old"</ETag><Size>12</Size></Contents><Contents><Key>tasks/a/new.txt</Key><LastModified>2026-06-01T10:00:00Z</LastModified><ETag>"etag-new"</ETag><Size>34</Size></Contents></ListBucketResult>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=ak-test/") || !strings.Contains(auth, "SignedHeaders=host;x-amz-content-sha256;x-amz-date") {
			http.Error(w, "invalid sigv4 header: "+auth, http.StatusForbidden)
			return
		}
		lastAuth, lastDate, lastHash = auth, r.Header.Get("x-amz-date"), r.Header.Get("x-amz-content-sha256")
		key, isObj := strings.CutPrefix(r.URL.Path, "/test-bucket/")
		switch {
		case r.URL.Path == "/test-bucket" && r.Method == http.MethodHead && !bucketExists:
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/test-bucket" && (r.Method == http.MethodHead || r.Method == http.MethodPut):
			bucketExists = true
		case r.URL.Path == "/test-bucket" && r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2":
			w.Header().Set("Content-Type", "application/xml")
			_, _ = w.Write([]byte(listXML))
		case isObj && r.Method == http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			objects[key] = [2]string{string(data), r.Header.Get("Content-Type")}
		case isObj:
			if o, ok := objects[key]; !ok {
				http.Error(w, "NoSuchKey", http.StatusNotFound)
			} else if r.Method == http.MethodGet {
				w.Header().Set("Content-Type", o[1])
				_, _ = w.Write([]byte(o[0]))
			} else if r.Method == http.MethodDelete {
				delete(objects, key)
				w.WriteHeader(http.StatusNoContent)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	defClient, err := New(srv.URL+"/", "", "ak", "sk")
	_, badErr := New("://bad-url", "b", "ak", "sk")
	c, cErr := New(srv.URL, "test-bucket", "ak-test", "sk-secret")
	chk(t, err == nil && defClient.Bucket() == "ax-artifacts" && defClient.Endpoint() == srv.URL && badErr != nil && cErr == nil, "New: %+v %v %v %v", defClient, err, badErr, cErr)
	ctx, payload := context.Background(), []byte("hello minio object")
	chk(t, c.EnsureBucket(ctx) == nil, "first EnsureBucket failed")
	chk(t, c.EnsureBucket(ctx) == nil && c.PutObject(ctx, "/tasks/default/report 1.md", "text/markdown", payload) == nil, "EnsureBucket/PutObject failed")
	sum := sha256.Sum256(payload)
	chk(t, lastHash == hex.EncodeToString(sum[:]) && len(lastDate) == 16 && lastAuth != "", "SigV4: %q %q %q", lastHash, lastDate, lastAuth)
	got, ct, err := c.GetObject(ctx, "tasks/default/report 1.md")
	_, _, missErr := c.GetObject(ctx, "does-not-exist")
	list, listErr := c.ListObjects(ctx, "/tasks/a/")
	chk(t, err == nil && string(got) == string(payload) && ct == "text/markdown" && missErr != nil && strings.Contains(missErr.Error(), "HTTP 404") && listErr == nil && len(list) == 2 && list[0].Key == "tasks/a/new.txt" && list[0].ETag == "etag-new" && list[1].Key == "tasks/a/old.txt" && c.DeleteObject(ctx, "tasks/default/report 1.md") == nil && c.DeleteObject(ctx, "tasks/default/report 1.md") == nil, "CRUD failed")
}
func TestEncodeHelpers(t *testing.T) {
	chk(t, encodeS3Path("") == "/" && encodeS3Path("bucket/dir/a b+c.txt") == "/bucket/dir/a%20b%2Bc.txt", "encodeS3Path: %q / %q", encodeS3Path(""), encodeS3Path("bucket/dir/a b+c.txt"))
}
