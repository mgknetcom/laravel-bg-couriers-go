package laravel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"go.laravel.com/cache"
	"go.laravel.com/httpclient"
)

// LaravelCache stores lists and login tokens in the application cache: the default store when
// store is empty. Pass a request, job or command context to the couriers; with a context that
// has no application, the cache is skipped and every call goes to the courier.
func LaravelCache(store string) bg.Cache { return laravelCache{store: store} }

type laravelCache struct{ store string }

func (c laravelCache) use() *cache.Cache {
	if c.store == "" {
		return nil
	}

	return cache.Use(c.store)
}

func (c laravelCache) Get(ctx context.Context, key string) (value []byte, found bool, err error) {
	defer recoverInto(&err)
	if store := c.use(); store != nil {
		return store.Get[[]byte](ctx, key)
	}

	return cache.Get[[]byte](ctx, key)
}

func (c laravelCache) Put(ctx context.Context, key string, value []byte, ttl time.Duration) (err error) {
	defer recoverInto(&err)
	if store := c.use(); store != nil {
		return store.Put(ctx, key, value, ttl)
	}

	return cache.Put(ctx, key, value, ttl)
}

func (c laravelCache) Forget(ctx context.Context, key string) (err error) {
	defer recoverInto(&err)
	if store := c.use(); store != nil {
		return store.Forget(ctx, key)
	}

	return cache.Forget(ctx, key)
}

// errNoApplication is returned when the context has no Laravel application. The couriers treat
// cache errors as a miss.
var errNoApplication = errors.New("bg-couriers: the context has no Laravel application, so the cache is skipped")

// recoverInto turns the panic of the framework cache for a context without an application
// into an error.
func recoverInto(err *error) {
	if r := recover(); r != nil {
		*err = fmt.Errorf("%w (%v)", errNoApplication, r)
	}
}

// nativeTransport sends through the application's HTTP client, so its fakes, tracing and
// connection pool apply. The couriers keep their own timeouts and retry rule (reads only), so
// the framework client does not retry. URLs in its logs show only the host, because some
// couriers put the API key in the query.
type nativeTransport struct{ connect time.Duration }

func (t nativeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	c := httpclient.Timeout(0).TotalTimeout(0).Retry(0).RedactURL().
		CheckRedirect(func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse })
	if t.connect > 0 {
		c = c.ConnectTimeout(t.connect)
	}
	for name, values := range req.Header {
		for _, value := range values {
			c = c.Header(name, value)
		}
	}
	if req.Body != nil {
		data, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		if err := req.Body.Close(); err != nil {
			return nil, err
		}
		c = c.Body(data, req.Header.Get("Content-Type"))
	}
	res, err := c.Send(req.Context(), req.Method, req.URL.String())
	if err != nil {
		var statusError *httpclient.StatusError
		if !errors.As(err, &statusError) {
			return nil, err
		}
		res = statusError.Response
	}

	return &http.Response{
		Status:        fmt.Sprintf("%d %s", res.Status, http.StatusText(res.Status)),
		StatusCode:    res.Status,
		Header:        res.Header,
		Body:          io.NopCloser(bytes.NewReader(res.Body)),
		ContentLength: int64(len(res.Body)),
		Request:       req,
	}, nil
}
