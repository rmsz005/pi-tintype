package s3

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// AWS's published example (S3 API reference, "Signature Calculations for the
// Authorization Header", GET Object): the same inputs must give the same
// signature.
func TestSignMatchesAWSExample(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://examplebucket.s3.amazonaws.com/test.txt", nil)
	req.Header.Set("Range", "bytes=0-9")
	empty := hashHex(nil)
	sign(req, "us-east-1", "AKIAIOSFODNN7EXAMPLE", "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", empty,
		time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC))
	want := "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/20130524/us-east-1/s3/aws4_request, " +
		"SignedHeaders=host;range;x-amz-content-sha256;x-amz-date, " +
		"Signature=f0e8bdb87c964420e857bd35b5d6ed310bd44f0170aba48dd91039c6036bdb41"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("Authorization\n got %s\nwant %s", got, want)
	}
}

func TestEscapePath(t *testing.T) {
	for in, want := range map[string]string{
		"/b/cam/photos/2026/10/07/20261007-114200.jpg": "/b/cam/photos/2026/10/07/20261007-114200.jpg",
		"/b/my cam/a+b$c": "/b/my%20cam/a%2Bb%24c",
		"/b/été":          "/b/%C3%A9t%C3%A9",
	} {
		if got := escapePath(in); got != want {
			t.Errorf("escapePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPathStyleRequestsAndErrors(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.EscapedPath())
		if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 Credential=key/") {
			t.Errorf("unsigned request: %v", r.Header)
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/missing"):
			w.WriteHeader(http.StatusNotFound)
			if r.Method == http.MethodGet {
				w.Write([]byte(`<Error><Code>NoSuchKey</Code></Error>`))
			}
		case strings.HasSuffix(r.URL.Path, "/denied"):
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte(`<Error><Code>AccessDenied</Code><Message>no</Message></Error>`))
		case strings.HasPrefix(r.URL.Path, "/prefix/nobucket/"):
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`<Error><Code>NoSuchBucket</Code><Message>gone</Message></Error>`))
		case r.Method == http.MethodPut:
			if r.Header.Get("Content-MD5") != "XrY7u+Ae7tCTyyK7j1rNww==" { // md5("hello world")
				t.Errorf("Content-MD5 = %q", r.Header.Get("Content-MD5"))
			}
			w.Header().Set("ETag", `"5eb63bbbe01eeed093cb22bb8f5acdc3"`)
		default:
			w.Header().Set("ETag", `"abc"`)
			w.Write([]byte("hello world"))
		}
	}))
	defer srv.Close()
	c := &Client{Endpoint: srv.URL + "/prefix/", Region: "garage", Bucket: "photos", AccessKey: "key", SecretKey: "secret"}
	ctx := context.Background()

	etag, err := c.Put(ctx, "cam/a b.jpg", []byte("hello world"), "image/jpeg")
	if err != nil || etag != "5eb63bbbe01eeed093cb22bb8f5acdc3" {
		t.Fatalf("Put = %q, %v", etag, err)
	}
	if b, err := c.Get(ctx, "cam/x"); err != nil || string(b) != "hello world" {
		t.Fatalf("Get = %q, %v", b, err)
	}
	if _, _, err := c.Head(ctx, "cam/missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Head missing = %v", err)
	}
	if _, err := c.Get(ctx, "cam/missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get missing = %v", err)
	}
	var se *Error
	if _, err := c.Put(ctx, "cam/denied", []byte("x"), ""); !errors.As(err, &se) || se.Code != "AccessDenied" || se.Status != 403 {
		t.Fatalf("Put denied = %v", err)
	}
	nb := *c
	nb.Bucket = "nobucket"
	if _, err := nb.Get(ctx, "x"); !errors.As(err, &se) || se.Code != "NoSuchBucket" {
		t.Fatalf("Get without bucket = %v", err)
	}
	if err := c.Delete(ctx, "cam/x"); err != nil {
		t.Fatal(err)
	}
	if seen[0] != "PUT /prefix/photos/cam/a%20b.jpg" {
		t.Errorf("first request %q", seen[0])
	}
}

// A real server, when one is given: TINTYPE_S3_TEST=endpoint,region,bucket,key,secret
func TestRealServer(t *testing.T) {
	cfg := strings.Split(os.Getenv("TINTYPE_S3_TEST"), ",")
	if len(cfg) != 5 {
		t.Skip("TINTYPE_S3_TEST not set")
	}
	c := &Client{Endpoint: cfg[0], Region: cfg[1], Bucket: cfg[2], AccessKey: cfg[3], SecretKey: cfg[4]}
	ctx := context.Background()
	key := "tintype-test/" + time.Now().Format("20060102-150405") + " é+$.txt"
	body := []byte("tintype s3 test")
	if _, err := c.Put(ctx, key, body, "text/plain"); err != nil {
		t.Fatal("put:", err)
	}
	if n, _, err := c.Head(ctx, key); err != nil || n != int64(len(body)) {
		t.Fatalf("head = %d, %v", n, err)
	}
	if b, err := c.Get(ctx, key); err != nil || string(b) != string(body) {
		t.Fatalf("get = %q, %v", b, err)
	}
	if list, err := c.List(ctx, "tintype-test/"); err != nil || !listed(list, key, int64(len(body))) {
		t.Fatalf("list before delete = %+v, %v", list, err)
	}
	if err := c.Delete(ctx, key); err != nil {
		t.Fatal("delete:", err)
	}
	if _, _, err := c.Head(ctx, key); !errors.Is(err, ErrNotFound) {
		t.Fatalf("head after delete = %v", err)
	}
	list, err := c.List(ctx, "tintype-test/")
	if err != nil {
		t.Fatal("list:", err)
	}
	for _, o := range list {
		if o.Key == key {
			t.Fatalf("listed after delete: %+v", o)
		}
	}
	bad := *c
	bad.SecretKey = "wrong"
	var se *Error
	if _, err := bad.Put(ctx, key, body, ""); !errors.As(err, &se) || se.Status != 403 {
		t.Fatalf("wrong secret = %v", err)
	}
}

// A listing is read page by page, with the token the server gives.
func TestListPages(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/photos" || r.URL.Query().Get("list-type") != "2" || r.URL.Query().Get("prefix") != "cam/a b/" {
			t.Errorf("listing request %s", r.URL)
		}
		queries = append(queries, r.URL.RawQuery)
		if r.URL.Query().Get("continuation-token") == "" {
			w.Write([]byte(`<ListBucketResult><Contents><Key>cam/a b/1.jpg</Key><Size>5</Size><ETag>"e1"</ETag></Contents>` +
				`<IsTruncated>true</IsTruncated><NextContinuationToken>t+/=2</NextContinuationToken></ListBucketResult>`))
			return
		}
		if r.URL.Query().Get("continuation-token") != "t+/=2" {
			t.Errorf("token %q", r.URL.Query().Get("continuation-token"))
		}
		w.Write([]byte(`<ListBucketResult><Contents><Key>cam/a b/2.json</Key><Size>7</Size><ETag>"e2"</ETag></Contents>` +
			`<IsTruncated>false</IsTruncated></ListBucketResult>`))
	}))
	defer srv.Close()
	c := &Client{Endpoint: srv.URL, Region: "garage", Bucket: "photos", AccessKey: "key", SecretKey: "secret"}
	list, err := c.List(context.Background(), "cam/a b/")
	if err != nil || len(list) != 2 || list[0] != (Object{"cam/a b/1.jpg", 5, "e1"}) || list[1].Key != "cam/a b/2.json" {
		t.Fatalf("List = %+v, %v", list, err)
	}
	if len(queries) != 2 || !strings.Contains(queries[1], "continuation-token=t%2B%2F%3D2") {
		t.Fatalf("queries %v", queries)
	}
}

func listed(list []Object, key string, size int64) bool {
	for _, o := range list {
		if o.Key == key && o.Size == size && o.ETag != "" {
			return true
		}
	}
	return false
}

// AWS's example of a presigned URL ("Authenticating Requests: Using Query
// Parameters", Signature Version 4).
func TestPresignAWSExample(t *testing.T) {
	q := presignQuery("examplebucket.s3.amazonaws.com", "/test.txt", "us-east-1", "AKIAIOSFODNN7EXAMPLE",
		"wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY", time.Date(2013, 5, 24, 0, 0, 0, 0, time.UTC), 86400*time.Second)
	want := "aeeed9bbccd4d02ee5c0109b86d86835f995330da4c265957d157751f604d404"
	if !strings.HasSuffix(q, "&X-Amz-Signature="+want) {
		t.Fatalf("got %s", q)
	}
	c := &Client{Endpoint: "https://s3.example.com", Region: "garage", Bucket: "camera", AccessKey: "k", SecretKey: "s"}
	u, err := c.Presign("pi/photos/2026/10/08/20261008-145200.preview.jpg", time.Unix(1791464400, 0), time.Hour)
	if err != nil || !strings.HasPrefix(u, "https://s3.example.com/camera/pi/photos/2026/10/08/20261008-145200.preview.jpg?X-Amz-Algorithm=") {
		t.Fatalf("%s %v", u, err)
	}
}
