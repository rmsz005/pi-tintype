package hook

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// ClientCredentials gets the hook's bearer token from an OAuth2 token
// endpoint (the client credentials grant, RFC 6749 §4.4) instead of a fixed
// token: the far end can then trust a named client with tokens that expire.
// The token is kept until shortly before it expires.
type ClientCredentials struct {
	URL      string // the token endpoint
	ID       string
	Secret   string
	Scope    string // optional
	Audience string // optional (some servers want it)
	Resource string // optional: the resource indicator (RFC 8707), e.g. a URL prefix the token is for

	mu    sync.Mutex
	token string
	until time.Time
}

// refreshBefore: a token is fetched again this long before it expires.
const refreshBefore = time.Minute

// get returns a token, from the cache unless fresh is set or it's (nearly)
// expired.
func (c *ClientCredentials) get(ctx context.Context, hc *http.Client, fresh bool) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !fresh && c.token != "" && time.Now().Before(c.until) {
		return c.token, nil
	}
	form := url.Values{"grant_type": {"client_credentials"}}
	if c.Scope != "" {
		form.Set("scope", c.Scope)
	}
	if c.Audience != "" {
		form.Set("audience", c.Audience)
	}
	if c.Resource != "" {
		form.Set("resource", c.Resource)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(url.QueryEscape(c.ID), url.QueryEscape(c.Secret)) // RFC 6749 §2.3.1
	resp, err := hc.Do(req)
	if err != nil {
		return "", fmt.Errorf("token: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		AccessToken string  `json:"access_token"`
		ExpiresIn   float64 `json:"expires_in"`
		Error       string  `json:"error"`
		Description string  `json:"error_description"`
	}
	json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
	if resp.StatusCode/100 != 2 || body.AccessToken == "" {
		why := strings.TrimSpace(body.Error + " " + body.Description)
		if why == "" {
			why = "no access_token in the answer"
		}
		return "", fmt.Errorf("token: HTTP %d: %s", resp.StatusCode, why)
	}
	life := time.Duration(body.ExpiresIn * float64(time.Second))
	if life <= 0 {
		life = 5 * time.Minute // no expires_in: don't keep it long
	}
	c.token, c.until = body.AccessToken, time.Now().Add(max(life-refreshBefore, life/2))
	return c.token, nil
}
