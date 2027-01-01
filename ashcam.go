// Package ashcam is a client for the USGS ASHCAM API, which serves the images
// of the volcano webcams operated by the USGS volcano observatories.
//
// Start from [NewClient]. Read endpoints need nothing, every write and admin
// endpoint needs [WithCredentials]. The API runs on two instances that don't
// hold the same images, see [DefaultBaseURL] and [AVOBaseURL].
//
// The API is not reliable: about one request in ten hangs for 20 seconds and
// then fails. Read methods try up to three times, write methods never do.
//
// See https://avo-volcview.wr.usgs.gov/ashcam-api/ for the API documentation.
package ashcam

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	// DefaultBaseURL is the instance keeping the full image archive for every
	// webcam. It is the one [NewClient] uses.
	DefaultBaseURL = "https://volcview.wr.usgs.gov/ashcam-api"

	// AVOBaseURL is the Alaska Volcano Observatory instance. It serves the same
	// webcam catalog from its own database, but only keeps a deep image archive
	// for the Alaska and Yellowstone webcams - as of August 2026 it holds 27
	// Kilauea images against 21k on [DefaultBaseURL]. Image IDs are not
	// comparable between the two instances, [Image.MD5] sums are.
	AVOBaseURL = "https://avo-volcview.wr.usgs.gov/ashcam-api"
)

// The errors an [APIError] unwraps to, matched with [errors.Is].
var (
	ErrNotAuthorized = errors.New("not authorized, missing or invalid credentials")
	ErrNotFound      = errors.New("resource not found")
	// ErrRejected is how the API answers what it can't make sense of: an
	// unknown webcam code or image identifier, a negative limit. It sends an
	// empty 500 for all of them, never a 404.
	ErrRejected = errors.New("request rejected, unknown webcam code, image identifier or invalid parameter")
)

// APIError is returned by every client method when the API responds with a non
// 2xx status code. It unwraps to [ErrNotAuthorized] on 401 and 403, to
// [ErrNotFound] on 404 and to [ErrRejected] on a 500 without a body.
type APIError struct {
	Method string
	URL    string
	// Body holds the first KB of the response body.
	Body       string
	StatusCode int
}

func (e *APIError) Error() string {
	return fmt.Sprintf("%s %s: request failed with status %d, body: %q", e.Method, e.URL, e.StatusCode, e.Body)
}

func (e *APIError) Unwrap() error {
	switch {
	case e.StatusCode == http.StatusUnauthorized, e.StatusCode == http.StatusForbidden:
		return ErrNotAuthorized
	case e.StatusCode == http.StatusNotFound:
		return ErrNotFound
	case e.StatusCode == http.StatusInternalServerError && e.Body == "":
		return ErrRejected
	}
	return nil
}

// A request the API is going to fail hangs for 20 seconds first, so waiting
// longer than this for the response headers is waiting for an error.
var defaultHTTPClient = &http.Client{Transport: func() http.RoundTripper {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 15 * time.Second
	return transport
}()}

// Option configures a [Client], see [NewClient].
type Option func(*Client)

// WithHTTPClient replaces the default HTTP client, which gives up on a request
// when the response headers take more than 15 seconds to arrive.
func WithHTTPClient(h *http.Client) Option {
	return func(c *Client) {
		c.httpClient = h
	}
}

// WithBaseURL picks the API instance to talk to: [DefaultBaseURL],
// [AVOBaseURL], or a local mirror - see [Client.Mirrors].
func WithBaseURL(baseURL string) Option {
	return func(c *Client) {
		c.baseURL = baseURL
	}
}

// WithCredentials sets the credentials sent to the endpoints requiring
// authentication - every write and admin endpoint. Use [Client.AuthCheck] to
// find out whether the API accepts them.
func WithCredentials(username, password string) Option {
	return func(c *Client) {
		c.username, c.password = username, password
	}
}

// Client is an ASHCAM API client. It is safe for concurrent use.
type Client struct {
	httpClient *http.Client
	baseURL    string
	username   string
	password   string
}

// NewClient returns a [Client] talking to [DefaultBaseURL], with no
// credentials.
func NewClient(options ...Option) *Client {
	client := &Client{
		httpClient: defaultHTTPClient,
		baseURL:    DefaultBaseURL,
	}

	for _, applyOption := range options {
		applyOption(client)
	}

	return client
}

type requestBody struct {
	reader      io.Reader
	contentType string
}

// do sends a single request to path, relative to the client base URL, and
// returns the response body.
func (c *Client) do(ctx context.Context, method, path string, body *requestBody) ([]byte, error) {
	req, err := c.request(ctx, method, c.baseURL+path, body)
	if err != nil {
		return nil, err
	}
	return c.send(req)
}

func (c *Client) request(ctx context.Context, method, url string, body *requestBody) (*http.Request, error) {
	var reader io.Reader
	if body != nil {
		reader = body.reader
	}

	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, fmt.Errorf("unable to create %s %s request: %w", method, url, err)
	}

	if body != nil {
		req.Header.Set("Content-Type", body.contentType)
	}

	// Image URLs are absolute, the credentials must not follow them elsewhere.
	if c.username != "" && strings.HasPrefix(url, c.baseURL+"/") {
		req.Header.Set("username", c.username)
		req.Header.Set("password", c.password)
	}
	return req, nil
}

func (c *Client) send(req *http.Request) ([]byte, error) {
	method, url := req.Method, req.URL.String()
	res, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("unable to do %s %s request: %w", method, url, err)
	}
	defer res.Body.Close()

	if res.StatusCode < 200 || res.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
		// Drain the rest of the body, else the connection can't be reused.
		io.Copy(io.Discard, res.Body)
		return nil, &APIError{
			Method:     method,
			URL:        url,
			Body:       string(bytes.TrimSpace(data)),
			StatusCode: res.StatusCode,
		}
	}

	data, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, fmt.Errorf("unable to read %s %s response: %w", method, url, err)
	}

	return data, nil
}

// read GETs url, up to three times with a pause in between: a transport error or a status above 500
// is what the API's outages look like, anything else is final.
func (c *Client) read(ctx context.Context, url string) ([]byte, error) {
	// A request that can't be built is not worth another try.
	req, err := c.request(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	var data []byte
	for attempt := range 3 {
		// An API that struggles gets a pause before the next try.
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return data, err
			case <-time.After(time.Duration(attempt) * 250 * time.Millisecond):
			}
		}
		data, err = c.send(req)
		apiErr, isAPIErr := errors.AsType[*APIError](err)
		if err == nil || ctx.Err() != nil || (isAPIErr && apiErr.StatusCode <= http.StatusInternalServerError) {
			break
		}
	}
	return data, err
}

func get[T any](ctx context.Context, c *Client, path string) (T, error) {
	var v T

	data, err := c.read(ctx, c.baseURL+path)
	if err != nil {
		return v, err
	}

	if err := json.Unmarshal(data, &v); err != nil {
		return v, fmt.Errorf("unable to decode %s response: %w", path, err)
	}

	return v, nil
}

// writeJSON sends v as the JSON payload of a write endpoint.
func (c *Client) writeJSON(ctx context.Context, method, path string, v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("unable to marshal %s request body: %w", path, err)
	}
	body := &requestBody{reader: bytes.NewReader(data), contentType: "application/json"}
	return c.do(ctx, method, path, body)
}
