package core

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
)

type refreshKey struct{}

type refreshed struct {
	mu   sync.Mutex
	keys map[string]bool
}

// first reports whether key is seen for the first time in this sync.
func (r *refreshed) first(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.keys[key] {
		return false
	}
	r.keys[key] = true

	return true
}

// CacheKey is the full key of a cached list.
func (c *Client) CacheKey(key string) string {
	return c.Settings.CachePrefix + ":" + c.Name + ":" + key
}

// Remember returns a cached list or loads and caches it. Cache failures fall back to loading.
// During Sync every list is loaded fresh once, even when it is still cached.
func Remember[T any](ctx context.Context, c *Client, key string, load func(context.Context) (T, error)) (T, error) {
	if !c.Settings.CacheLists || c.Settings.Cache == nil {
		return load(ctx)
	}
	full := c.CacheKey(key)
	store := c.Settings.Cache
	if r, ok := ctx.Value(refreshKey{}).(*refreshed); !ok || !r.first(full) {
		if data, ok, err := store.Get(ctx, full); err == nil && ok {
			var value T
			if json.Unmarshal(data, &value) == nil {
				return value, nil
			}
		}
	}
	value, err := load(ctx)
	if err != nil {
		return value, err
	}
	if data, err := json.Marshal(value); err == nil {
		_ = store.Put(ctx, full, data, c.Settings.CacheTTL)
	}

	return value, nil
}

// List is one list that Sync reloads.
type List struct {
	Name string
	Load func(context.Context) (int, error)
}

// Sync reloads every list into the cache and counts the entries.
func Sync(ctx context.Context, lists []List) ([]bg.ListCount, error) {
	ctx = context.WithValue(ctx, refreshKey{}, &refreshed{keys: map[string]bool{}})
	counts := make([]bg.ListCount, 0, len(lists))
	for _, list := range lists {
		n, err := list.Load(ctx)
		if err != nil {
			return counts, err
		}
		counts = append(counts, bg.ListCount{List: list.Name, Count: n})
	}

	return counts, nil
}

// Count adapts a list loader for Sync.
func Count[T any](load func(context.Context) ([]T, error)) func(context.Context) (int, error) {
	return func(ctx context.Context) (int, error) {
		items, err := load(ctx)

		return len(items), err
	}
}

// Token handles APIs with a short lived access token (BOX NOW, Sameday, Express One). The token
// is kept in the cache; when the courier refuses it, it is dropped and the call is sent once
// more with a fresh one.
type Token struct {
	Client *Client
	// Owner makes the token unique, such as the login name.
	Owner func() (string, error)
	// Fetch logs in and returns the token with its lifetime.
	Fetch func(ctx context.Context) (string, time.Duration, error)
	// Apply adds the token to a request.
	Apply func(r *Request, token string)
	// Rejected reports a refused token. Nil means HTTP 401.
	Rejected func(resp *Response) bool
}

// Do sends an authorized request.
func (t *Token) Do(ctx context.Context, r Request) (*Response, error) {
	send := func() (*Response, error) {
		token, err := t.get(ctx)
		if err != nil {
			return nil, err
		}
		req := r
		req.Header = http.Header{}
		for k, v := range r.Header {
			req.Header[k] = v
		}
		t.Apply(&req, token)

		return t.Client.Do(ctx, req)
	}
	resp, err := send()
	if err != nil {
		return nil, err
	}
	rejected := resp.Status == 401
	if t.Rejected != nil {
		rejected = t.Rejected(resp)
	}
	if rejected {
		key, err := t.key()
		if err != nil {
			return nil, err
		}
		_ = t.Client.Settings.Cache.Forget(ctx, key)

		return send()
	}

	return resp, nil
}

func (t *Token) key() (string, error) {
	base, err := t.Client.BaseURL()
	if err != nil {
		return "", err
	}
	owner, err := t.Owner()
	if err != nil {
		return "", err
	}
	sum := sha1.Sum([]byte(base + "|" + owner))

	return t.Client.Settings.CachePrefix + ":" + t.Client.Name + ":token:" + hex.EncodeToString(sum[:]), nil
}

func (t *Token) get(ctx context.Context) (string, error) {
	key, err := t.key()
	if err != nil {
		return "", err
	}
	store := t.Client.Settings.Cache
	if data, ok, err := store.Get(ctx, key); err == nil && ok && len(data) > 0 {
		return string(data), nil
	}
	token, ttl, err := t.Fetch(ctx)
	if err != nil {
		return "", err
	}
	_ = store.Put(ctx, key, []byte(token), max(time.Minute, ttl))

	return token, nil
}
