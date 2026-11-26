// Package fetch downloads small files over HTTPS, such as the signing keys
// of third-party apt repositories.
//
// Only https URLs are accepted, redirects included; every download has a
// timeout and a size limit. Proxies come from the environment, as with
// net/http by default (HTTPS_PROXY, NO_PROXY).
package fetch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Defaults of a Client.
const (
	// DefaultTimeout bounds a whole download: connection, redirects and
	// body.
	DefaultTimeout = 30 * time.Second
	// DefaultLimit is the largest body a download accepts, in bytes.
	DefaultLimit = 1 << 20
	// maxRedirects bounds how many redirects a download follows.
	maxRedirects = 10
)

// Errors of Get. Every error Get returns for one of these reasons wraps
// it.
var (
	// ErrNotHTTPS means the URL, or a redirect, is not an https URL.
	ErrNotHTTPS = errors.New("not an https URL")
	// ErrTooLarge means the body is larger than the limit.
	ErrTooLarge = errors.New("file too large")
	// ErrStatus means the server did not answer 200 OK.
	ErrStatus = errors.New("unexpected HTTP status")
)

// Client downloads files over HTTPS. The zero value is not usable; use
// New.
type Client struct {
	http      *http.Client
	userAgent string
	limit     int64
}

// Options configure a Client. The zero value of each field is its
// default.
type Options struct {
	// UserAgent is sent with every request, such as "valise/1.2.0".
	UserAgent string
	// Timeout bounds a whole download; DefaultTimeout when zero.
	Timeout time.Duration
	// Limit is the largest body accepted, in bytes; DefaultLimit when
	// zero.
	Limit int64
	// Transport makes the requests; a clone of http.DefaultTransport,
	// which takes proxies from the environment, when nil. Tests pass the
	// transport of an httptest TLS server.
	Transport http.RoundTripper
}

// New returns a Client configured by opts.
func New(opts Options) *Client {
	transport := opts.Transport
	if transport == nil {
		if t, ok := http.DefaultTransport.(*http.Transport); ok {
			transport = t.Clone()
		} else {
			transport = http.DefaultTransport
		}
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	return &Client{
		http: &http.Client{
			Transport:     transport,
			Timeout:       timeout,
			CheckRedirect: checkRedirect,
		},
		userAgent: opts.UserAgent,
		limit:     limit,
	}
}

// checkRedirect follows a redirect only to an https URL, and at most
// maxRedirects of them.
func checkRedirect(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return fmt.Errorf("redirect to %s: %w", req.URL.Redacted(), ErrNotHTTPS)
	}
	if len(via) >= maxRedirects {
		return fmt.Errorf("stopped after %d redirects", maxRedirects)
	}
	return nil
}

// Get downloads the file at rawURL, an https URL, and returns its content.
// It fails when the URL or a redirect is not https, when the server does
// not answer 200 OK, when the body is larger than the limit, when it takes
// longer than the timeout and when ctx is done.
func (c *Client) Get(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("parse URL: %w", err)
	}
	if u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("%s: %w", u.Redacted(), ErrNotHTTPS)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("make request: %w", err)
	}
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() {
		// Read-only body: a close error changes nothing for the caller.
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: %s", ErrStatus, resp.Status)
	}
	if resp.ContentLength > c.limit {
		return nil, fmt.Errorf("%w: %d bytes, the limit is %d", ErrTooLarge, resp.ContentLength, c.limit)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, c.limit+1))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}
	if int64(len(body)) > c.limit {
		return nil, fmt.Errorf("%w: more than %d bytes", ErrTooLarge, c.limit)
	}
	return body, nil
}
