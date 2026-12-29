package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
)

// maxBody limits how much of an answer is read. Whole-country lists are a few megabytes.
const maxBody = 64 << 20

var defaultHTTP = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout:   10 * time.Second,
	MaxIdleConns:          100,
	IdleConnTimeout:       90 * time.Second,
	ExpectContinueTimeout: time.Second,
	ForceAttemptHTTP2:     true,
}}

// Client sends the requests of one courier.
type Client struct {
	Name     string
	Settings bg.Settings
	// BaseURL returns the API root without a trailing slash.
	BaseURL func() (string, error)
	// Retry reports whether an answer with this status is a temporary failure. Nil retries 5xx.
	Retry func(status int) bool
	// Secrets returns the configured credentials, which are removed from every error message.
	Secrets func() []string
}

// Request is one HTTP call. Path is relative to the base URL unless it is absolute.
type Request struct {
	Method  string
	Path    string
	Query   url.Values
	JSON    any
	Form    M
	Header  http.Header
	Accept  string
	User    string
	Pass    string
	Timeout time.Duration
}

// Response is a whole answer.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
}

// OK reports a 2xx status.
func (r *Response) OK() bool { return r.Status >= 200 && r.Status < 300 }

// Do sends a request. Reads are retried on network errors and on temporary statuses; a
// context marked with bg.WithoutRetries is sent once. The last answer is returned whatever its
// status; only a missing answer is an error.
func (c *Client) Do(ctx context.Context, r Request) (*Response, error) {
	target, err := c.url(r)
	if err != nil {
		return nil, err
	}
	write := bg.IsWrite(ctx)
	attempts := 1
	if !write {
		attempts += max(0, c.Settings.Retries)
	}
	timeout := r.Timeout
	if timeout <= 0 {
		timeout = c.Settings.Timeout
	}
	for attempt := 1; ; attempt++ {
		resp, err := c.once(ctx, r, target, timeout)
		if err != nil {
			if ctx.Err() != nil || attempt >= attempts {
				return nil, c.noAnswer(ctx, err)
			}
		} else if attempt >= attempts || !c.retry(resp.Status) {
			return resp, nil
		}
		if err := sleep(ctx, c.Settings.RetryWait); err != nil {
			return nil, c.noAnswer(ctx, err)
		}
	}
}

func (c *Client) retry(status int) bool {
	if c.Retry != nil {
		return c.Retry(status)
	}

	return status >= 500
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (c *Client) noAnswer(ctx context.Context, err error) error {
	message := "Could not connect to the courier API."
	if bg.IsWrite(ctx) {
		message = "No answer from the courier API. The operation may have been done; check before sending it again."
	}
	e := c.Error(ctx, bg.ErrUnavailable, message, 0)
	if ctx.Err() != nil {
		e.WithCause(ctx.Err())
	} else if errors.Is(err, context.DeadlineExceeded) {
		e.WithCause(context.DeadlineExceeded)
	}

	return e
}

func (c *Client) url(r Request) (string, error) {
	target := r.Path
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		base, err := c.BaseURL()
		if err != nil {
			return "", err
		}
		target = strings.TrimRight(base, "/") + "/" + strings.TrimLeft(target, "/")
	}
	if len(r.Query) > 0 {
		sep := "?"
		if strings.Contains(target, "?") {
			sep = "&"
		}
		target += sep + r.Query.Encode()
	}

	return target, nil
}

func (c *Client) once(ctx context.Context, r Request, target string, timeout time.Duration) (*Response, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var body io.Reader
	header := http.Header{}
	for k, v := range r.Header {
		header[k] = slices.Clone(v)
	}
	switch {
	case r.JSON != nil:
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(r.JSON); err != nil {
			return nil, err
		}
		body = &buf
		header.Set("Content-Type", "application/json")
	case r.Form != nil:
		body = strings.NewReader(FormEncode(r.Form))
		header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	method := r.Method
	if method == "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	req.Header = header
	if r.Accept == "" {
		r.Accept = "application/json"
	}
	req.Header.Set("Accept", r.Accept)
	if r.User != "" || r.Pass != "" {
		req.SetBasicAuth(r.User, r.Pass)
	}
	client := c.Settings.HTTPClient
	if client == nil {
		client = defaultHTTP
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, err
	}

	return &Response{Status: resp.StatusCode, Header: resp.Header, Body: data}, nil
}

// Decode reads a JSON answer. An empty body is nil. A body that is not JSON (a maintenance or a
// proxy page) is ErrUnavailable, so it is never read as "no data".
func (c *Client) Decode(ctx context.Context, resp *Response) (any, error) {
	trimmed := bytes.TrimSpace(resp.Body)
	if len(trimmed) == 0 {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var data any
	if err := dec.Decode(&data); err != nil || dec.More() {
		e := c.Error(ctx, bg.ErrUnavailable, fmt.Sprintf("The courier answered with something that is not JSON (HTTP %d).", resp.Status), resp.Status)

		return nil, e
	}

	return data, nil
}

// Transport returns the error for answers that are not about the data: 5xx and, when
// authStatuses is set, 401 and 403. It returns nil for other answers.
func (c *Client) Transport(ctx context.Context, resp *Response, authStatuses bool) error {
	if resp.Status >= 500 {
		return c.Error(ctx, bg.ErrUnavailable, fmt.Sprintf("The courier answered with HTTP %d.", resp.Status), resp.Status)
	}
	if authStatuses && (resp.Status == 401 || resp.Status == 403) {
		return c.Error(ctx, bg.ErrAuthentication, fmt.Sprintf("The courier refused the credentials (HTTP %d).", resp.Status), resp.Status)
	}

	return nil
}

// Error builds a courier error. Configured secrets are removed and phones and emails masked.
// ErrUnavailable errors of a write report an unknown outcome.
func (c *Client) Error(ctx context.Context, kind error, message string, status int, fields ...bg.FieldError) *bg.Error {
	e := &bg.Error{Courier: c.Name, Kind: kind, Message: c.clean(message), Status: status}
	for _, f := range fields {
		e.Fields = append(e.Fields, bg.FieldError{Field: c.clean(f.Field), Message: c.clean(f.Message)})
	}
	e.OutcomeUnknown = kind == bg.ErrUnavailable && bg.IsWrite(ctx)

	return e
}

// Coded is Error with the courier's error code.
func (c *Client) Coded(ctx context.Context, kind error, message string, status int, code string, fields ...bg.FieldError) *bg.Error {
	e := c.Error(ctx, kind, message, status, fields...)
	e.Code = c.clean(code)

	return e
}

func (c *Client) clean(text string) string {
	if c.Secrets != nil {
		for _, secret := range c.Secrets() {
			if len(secret) >= 3 {
				text = strings.ReplaceAll(text, secret, "[secret]")
			}
		}
	}

	return bg.RedactText(text)
}

// Missing is the error for an empty setting.
func Missing(courier, key, env string) *bg.Error {
	return bg.NewError(courier, bg.ErrMissingConfig, fmt.Sprintf("Missing config value %s.%s (%s).", courier, key, env))
}

// Require returns value, or the missing setting error when it is empty.
func Require(courier, key, env, value string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", Missing(courier, key, env)
	}

	return value, nil
}

// FormEncode encodes nested values the way PHP's http_build_query does:
// awbRecipient[name]=...&parcels[0][weight]=1.5. Keys are sorted, nil values are left out and
// booleans are 1 or 0.
func FormEncode(values M) string {
	var parts []string
	var walk func(prefix string, value any)
	walk = func(prefix string, value any) {
		switch v := value.(type) {
		case nil:
		case M:
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				walk(prefix+"["+k+"]", v[k])
			}
		case []M:
			for i, item := range v {
				walk(prefix+"["+strconv.Itoa(i)+"]", item)
			}
		case []any:
			for i, item := range v {
				walk(prefix+"["+strconv.Itoa(i)+"]", item)
			}
		case bool:
			parts = append(parts, url.QueryEscape(prefix)+"="+map[bool]string{true: "1", false: "0"}[v])
		default:
			parts = append(parts, url.QueryEscape(prefix)+"="+url.QueryEscape(Scalar(v)))
		}
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		walk(k, values[k])
	}

	return strings.Join(parts, "&")
}

// Scalar formats a number or text for a form or a query.
func Scalar(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case json.Number:
		return t.String()
	}

	return fmt.Sprint(v)
}
