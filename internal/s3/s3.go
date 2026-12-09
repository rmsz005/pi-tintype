// Package s3 is a small client for S3-compatible object storage (Garage,
// SeaweedFS, R2, AWS…): put, head, get and delete one object, signed with
// AWS Signature Version 4, always path-style (<endpoint>/<bucket>/<key>).
// That's all tintype needs to copy photos out; an SDK would add
// megabytes to the Pi's binary for four HTTP calls.
package s3

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	Endpoint  string // https://s3.example.com (a path prefix is allowed)
	Region    string // Garage: "garage"; AWS: e.g. "eu-west-3"
	Bucket    string
	AccessKey string
	SecretKey string
	HTTP      *http.Client     // nil = a client with a 60 s timeout
	Now       func() time.Time // nil = time.Now (tests pin it)
}

// ErrNotFound is returned by Head and Get when the object doesn't exist.
var ErrNotFound = errors.New("s3: no such object")

// Error is a refusal from the server, with S3's code when it sent one
// (AccessDenied, NoSuchBucket, SignatureDoesNotMatch…).
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("s3: HTTP %d", e.Status)
	}
	return fmt.Sprintf("s3: %s (HTTP %d): %s", e.Code, e.Status, e.Message)
}

// Put stores body under key and returns the server's ETag. The body's MD5 is
// sent too, so the server refuses it if it arrives damaged.
func (c *Client) Put(ctx context.Context, key string, body []byte, contentType string) (string, error) {
	sum := md5.Sum(body)
	h := http.Header{}
	h.Set("Content-MD5", base64.StdEncoding.EncodeToString(sum[:]))
	if contentType != "" {
		h.Set("Content-Type", contentType)
	}
	resp, err := c.do(ctx, http.MethodPut, key, nil, h, body)
	if err != nil {
		return "", err
	}
	resp.Body.Close()
	return strings.Trim(resp.Header.Get("ETag"), `"`), nil
}

// Head returns the object's size and ETag, or ErrNotFound.
func (c *Client) Head(ctx context.Context, key string) (int64, string, error) {
	resp, err := c.do(ctx, http.MethodHead, key, nil, nil, nil)
	if err != nil {
		return 0, "", err
	}
	resp.Body.Close()
	return resp.ContentLength, strings.Trim(resp.Header.Get("ETag"), `"`), nil
}

// Get returns the object's content, or ErrNotFound.
func (c *Client) Get(ctx context.Context, key string) ([]byte, error) {
	resp, err := c.do(ctx, http.MethodGet, key, nil, nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

// Delete removes the object (deleting a missing object is not an error).
func (c *Client) Delete(ctx context.Context, key string) error {
	resp, err := c.do(ctx, http.MethodDelete, key, nil, nil, nil)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// Object is one entry of a listing.
type Object struct {
	Key  string
	Size int64
	ETag string
}

// List returns every object whose key starts with prefix, in key order,
// asking for 1000 at a time (ListObjectsV2).
func (c *Client) List(ctx context.Context, prefix string) ([]Object, error) {
	var out []Object
	token := ""
	for {
		q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
		if token != "" {
			q.Set("continuation-token", token)
		}
		resp, err := c.do(ctx, http.MethodGet, "", q, nil, nil)
		if err != nil {
			return nil, err
		}
		var page struct {
			Contents []struct {
				Key  string
				Size int64
				ETag string
			}
			IsTruncated           bool
			NextContinuationToken string
		}
		err = xml.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, fmt.Errorf("s3: listing: %w", err)
		}
		for _, o := range page.Contents {
			out = append(out, Object{Key: o.Key, Size: o.Size, ETag: strings.Trim(o.ETag, `"`)})
		}
		if !page.IsTruncated || page.NextContinuationToken == "" {
			return out, nil
		}
		token = page.NextContinuationToken
	}
}

// do sends one signed request; key "" addresses the bucket itself.
func (c *Client) do(ctx context.Context, method, key string, query url.Values, h http.Header, body []byte) (*http.Response, error) {
	base, err := url.Parse(strings.TrimRight(c.Endpoint, "/"))
	if err != nil || base.Host == "" {
		return nil, fmt.Errorf("s3: bad endpoint %q", c.Endpoint)
	}
	path := base.Path + "/" + c.Bucket
	if key != "" {
		path += "/" + strings.TrimLeft(key, "/")
	}
	u := *base
	u.Path, u.RawPath = path, escapePath(path)
	u.RawQuery = canonicalQuery(query) // already in SigV4's encoding
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range h {
		req.Header[k] = v
	}
	if body == nil {
		req.Body, req.ContentLength = http.NoBody, 0
	}
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	sign(req, c.Region, c.AccessKey, c.SecretKey, hashHex(body), now())

	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 60 * time.Second}
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 == 2 {
		return resp, nil
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound && (method == http.MethodHead || method == http.MethodGet) {
		// Not every 404 is a missing object: a missing bucket is a setup
		// error. HEAD has no body to tell them apart; a missing bucket shows
		// up on the first PUT.
		var e struct{ Code string }
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		if xml.Unmarshal(b, &e) != nil || e.Code == "" || e.Code == "NoSuchKey" {
			return nil, ErrNotFound
		}
		return nil, parseError(resp.StatusCode, b)
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return nil, parseError(resp.StatusCode, b)
}

func parseError(status int, b []byte) error {
	var e struct{ Code, Message string }
	xml.Unmarshal(b, &e)
	return &Error{Status: status, Code: e.Code, Message: e.Message}
}

// sign adds the x-amz-date, x-amz-content-sha256 and Authorization headers
// (AWS Signature Version 4, every header on the request signed).
func sign(req *http.Request, region, accessKey, secretKey, payloadHash string, t time.Time) {
	t = t.UTC()
	amzDate := t.Format("20060102T150405Z")
	day := t.Format("20060102")
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", payloadHash)

	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	headers := map[string]string{"host": host}
	for k, v := range req.Header {
		headers[strings.ToLower(k)] = strings.Join(strings.Fields(strings.Join(v, ",")), " ")
	}
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)
	var canonHeaders strings.Builder
	for _, k := range names {
		canonHeaders.WriteString(k + ":" + headers[k] + "\n")
	}
	signed := strings.Join(names, ";")

	canonical := strings.Join([]string{
		req.Method,
		req.URL.EscapedPath(),
		canonicalQuery(req.URL.Query()),
		canonHeaders.String(),
		signed,
		payloadHash,
	}, "\n")
	scope := day + "/" + region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hashHex([]byte(canonical))

	k := hmacSHA256([]byte("AWS4"+secretKey), day)
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, "s3")
	k = hmacSHA256(k, "aws4_request")
	sig := hex.EncodeToString(hmacSHA256(k, toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+accessKey+"/"+scope+
		", SignedHeaders="+signed+", Signature="+sig)
}

func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	for _, k := range keys {
		vs := append([]string(nil), q[k]...)
		sort.Strings(vs)
		for _, v := range vs {
			parts = append(parts, escape(k, true)+"="+escape(v, true))
		}
	}
	return strings.Join(parts, "&")
}

// escapePath encodes a path the way SigV4 wants it for S3: every byte but
// the unreserved ones and '/' as %XX, once.
func escapePath(p string) string { return escape(p, false) }

func escape(s string, slash bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' ||
			c == '-' || c == '_' || c == '.' || c == '~' || (c == '/' && !slash) {
			b.WriteByte(c)
		} else {
			b.WriteString("%" + strings.ToUpper(strconv.FormatUint(uint64(c)|0x100, 16)[1:]))
		}
	}
	return b.String()
}

func hashHex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func hmacSHA256(key []byte, data string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(data))
	return m.Sum(nil)
}

// Presign returns a URL anyone can GET the object at until t+expires
// (SigV4 query signing: an HMAC, nothing sent). Signing with the same t
// gives the same URL, so browsers can cache what it points to.
func (c *Client) Presign(key string, t time.Time, expires time.Duration) (string, error) {
	base, err := url.Parse(strings.TrimRight(c.Endpoint, "/"))
	if err != nil || base.Host == "" {
		return "", fmt.Errorf("s3: bad endpoint %q", c.Endpoint)
	}
	path := base.Path + "/" + c.Bucket + "/" + strings.TrimLeft(key, "/")
	q := presignQuery(base.Host, escapePath(path), c.Region, c.AccessKey, c.SecretKey, t, expires)
	return base.Scheme + "://" + base.Host + escapePath(path) + "?" + q, nil
}

// presignQuery is the signed query string of a GET of escapedPath on host.
func presignQuery(host, escapedPath, region, accessKey, secretKey string, t time.Time, expires time.Duration) string {
	t = t.UTC()
	amzDate, day := t.Format("20060102T150405Z"), t.Format("20060102")
	scope := day + "/" + region + "/s3/aws4_request"
	q := url.Values{
		"X-Amz-Algorithm":     {"AWS4-HMAC-SHA256"},
		"X-Amz-Credential":    {accessKey + "/" + scope},
		"X-Amz-Date":          {amzDate},
		"X-Amz-Expires":       {strconv.Itoa(int(expires.Seconds()))},
		"X-Amz-SignedHeaders": {"host"},
	}
	canonical := strings.Join([]string{"GET", escapedPath, canonicalQuery(q), "host:" + host + "\n", "host", "UNSIGNED-PAYLOAD"}, "\n")
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hashHex([]byte(canonical))
	k := hmacSHA256([]byte("AWS4"+secretKey), day)
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, "s3")
	k = hmacSHA256(k, "aws4_request")
	return canonicalQuery(q) + "&X-Amz-Signature=" + hex.EncodeToString(hmacSHA256(k, toSign))
}
