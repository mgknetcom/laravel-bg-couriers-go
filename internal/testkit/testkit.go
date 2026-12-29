// Package testkit is a fake courier API on httptest for the tests of this module: it answers
// with the recorded fixtures in testdata and records every request.
package testkit

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
)

// Root is the module root.
var Root = func() string {
	_, file, _, _ := runtime.Caller(0)

	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}()

// Fixture reads testdata/<path>.
func Fixture(t testing.TB, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(Root, "testdata", filepath.FromSlash(path)))
	if err != nil {
		t.Fatalf("missing fixture %s: %v", path, err)
	}

	return data
}

// FixtureMap decodes a JSON fixture so a test can change it.
func FixtureMap(t testing.TB, path string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(Fixture(t, path), &m); err != nil {
		t.Fatal(err)
	}

	return m
}

// Answer is one fake response.
type Answer struct {
	Status int
	Body   []byte
	Type   string
	// Fail drops the connection without an answer, like a timeout.
	Fail bool
	// Func builds the answer from the request.
	Func func(*Request) Answer
}

// JSON answers with a JSON fixture.
func JSON(t testing.TB, path string, status ...int) Answer {
	return Answer{Status: first(status, 200), Body: Fixture(t, path), Type: "application/json"}
}

// Value answers with v encoded as JSON.
func Value(v any, status ...int) Answer {
	data, _ := json.Marshal(v)

	return Answer{Status: first(status, 200), Body: data, Type: "application/json"}
}

// Text answers with a body of the given type.
func Text(status int, body, contentType string) Answer {
	return Answer{Status: status, Body: []byte(body), Type: contentType}
}

// PDF answers with a PDF fixture.
func PDF(t testing.TB, path string) Answer {
	return Answer{Status: 200, Body: Fixture(t, path), Type: "application/pdf"}
}

// Fail drops the connection.
func Fail() Answer { return Answer{Fail: true} }

func first(values []int, fallback int) int {
	if len(values) > 0 {
		return values[0]
	}

	return fallback
}

// Request is a recorded request.
type Request struct {
	Method string
	Path   string
	Query  url.Values
	Header http.Header
	Body   []byte
}

// JSON decodes a JSON body.
func (r *Request) JSON() map[string]any {
	var m map[string]any
	_ = json.Unmarshal(r.Body, &m)
	if m == nil {
		m = map[string]any{}
	}

	return m
}

// Form decodes a form body.
func (r *Request) Form() url.Values {
	v, _ := url.ParseQuery(string(r.Body))

	return v
}

// URL is the path with the query.
func (r *Request) URL() string {
	if len(r.Query) == 0 {
		return r.Path
	}

	return r.Path + "?" + r.Query.Encode()
}

type route struct {
	pattern *regexp.Regexp
	answers []Answer
	next    int
}

// Server is a fake courier API.
type Server struct {
	*httptest.Server
	t        testing.TB
	mu       sync.Mutex
	routes   []*route
	requests []*Request
}

// New starts a server that fails the test on requests it has no route for.
func New(t testing.TB) *Server {
	s := &Server{t: t}
	s.Server = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.Close)

	return s
}

// Handle answers requests whose path (with query) ends with pattern, where * matches anything.
// Several answers are given in turn; the last one repeats.
func (s *Server) Handle(pattern string, answers ...Answer) *Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	expr := strings.ReplaceAll(regexp.QuoteMeta(pattern), `\*`, `.*`)
	s.routes = append(s.routes, &route{pattern: regexp.MustCompile(expr + `$`), answers: answers})

	return s
}

// Reset forgets every route and request.
func (s *Server) Reset() *Server {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes, s.requests = nil, nil

	return s
}

func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	req := &Request{Method: r.Method, Path: r.URL.Path, Query: r.URL.Query(), Header: r.Header.Clone(), Body: body}
	s.mu.Lock()
	s.requests = append(s.requests, req)
	var answer *Answer
	target := r.URL.Path
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	for _, rt := range s.routes {
		if rt.pattern.MatchString(target) || rt.pattern.MatchString(r.URL.Path) {
			a := rt.answers[min(rt.next, len(rt.answers)-1)]
			rt.next++
			answer = &a

			break
		}
	}
	s.mu.Unlock()
	if answer == nil {
		s.t.Errorf("stray request: %s %s", r.Method, target)
		w.WriteHeader(http.StatusNotFound)

		return
	}
	a := *answer
	if a.Func != nil {
		a = a.Func(req)
	}
	if a.Fail {
		if hj, ok := w.(http.Hijacker); ok {
			conn, _, err := hj.Hijack()
			if err == nil {
				_ = conn.Close()
			}
		}

		return
	}
	if a.Type != "" {
		w.Header().Set("Content-Type", a.Type)
	}
	w.WriteHeader(first([]int{a.Status}, 200))
	_, _ = w.Write(a.Body)
}

// Requests returns every recorded request.
func (s *Server) Requests() []*Request {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]*Request(nil), s.requests...)
}

// Count returns the number of recorded requests whose path contains part (all when empty).
func (s *Server) Count(part string) int {
	n := 0
	for _, r := range s.Requests() {
		if strings.Contains(r.Path, part) {
			n++
		}
	}

	return n
}

// Find returns the first request that matches, or fails the test.
func (s *Server) Find(t testing.TB, match func(*Request) bool) *Request {
	t.Helper()
	for _, r := range s.Requests() {
		if match(r) {
			return r
		}
	}
	var seen []string
	for _, r := range s.Requests() {
		seen = append(seen, r.Method+" "+r.URL()+" "+string(r.Body))
	}
	t.Fatalf("no matching request among:\n%s", strings.Join(seen, "\n"))

	return nil
}

// Last returns the last request whose path contains part, or fails the test.
func (s *Server) Last(t testing.TB, part string) *Request {
	t.Helper()
	reqs := s.Requests()
	for i := len(reqs) - 1; i >= 0; i-- {
		if strings.Contains(reqs[i].Path, part) {
			return reqs[i]
		}
	}
	t.Fatalf("no request to %s", part)

	return nil
}

// Options are fast settings for tests: two retries without waiting and a fresh memory cache.
func Options(extra ...bg.Option) []bg.Option {
	return append([]bg.Option{bg.WithRetries(2, 0), bg.WithTimeout(5 * time.Second), bg.WithCache(bg.NewMemoryCache())}, extra...)
}

// Get walks nested JSON: Get(m, "label", "services", 0).
func Get(v any, path ...any) any {
	for _, p := range path {
		switch key := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[key]
		case int:
			l, _ := v.([]any)
			if key >= len(l) {
				return nil
			}
			v = l[key]
		}
	}

	return v
}

// Equal compares two values after a JSON round trip, so numbers compare as numbers.
func Equal(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	var u, v any
	_ = json.Unmarshal(x, &u)
	_ = json.Unmarshal(y, &v)
	p, _ := json.Marshal(u)
	q, _ := json.Marshal(v)

	return bytes.Equal(p, q)
}

// Requests used by many tests, as in the PHP package.

// OfficeToOffice is a 1.5 kg office to office request with cash on delivery and declared value.
func OfficeToOffice(from, to string) bg.ShipmentRequest {
	receiver := bg.AtOffice("Test Receiver", "0880000002", to)
	receiver.Email = "receiver@example.test"

	return bg.ShipmentRequest{
		Sender:             bg.AtOffice("Test Sender", "0880000001", from),
		Receiver:           receiver,
		Parcels:            []bg.Parcel{{WeightKg: 1.5}},
		Contents:           "Books",
		CODCents:           2550,
		DeclaredValueCents: 2550,
		Payer:              bg.PayerSender,
		Reference:          "ORDER-1",
	}
}

// AddressRequest sends a 2 kg parcel with sizes from an office to a door in Ruse.
func AddressRequest() bg.ShipmentRequest {
	return bg.ShipmentRequest{
		Sender: bg.AtOffice("Test Sender", "0880000001", "9035"),
		Receiver: bg.AtAddress("Test Receiver", "0880000002", bg.Address{
			CityName: "Русе", PostCode: "7000", Street: "ул. Александровска", StreetNo: "1", Floor: "2", CityID: "35",
		}),
		Parcels:  []bg.Parcel{{WeightKg: 2, WidthCm: 30, HeightCm: 20, LengthCm: 10}},
		Contents: "Clothes",
		Payer:    bg.PayerReceiver,
	}
}

// LockerRequest is OfficeToOffice to a locker.
func LockerRequest(locker string) bg.ShipmentRequest {
	r := OfficeToOffice("9035", "1127")
	r.Receiver = bg.AtLocker("Test Receiver", "0880000002", locker)
	r.Receiver.Email = "receiver@example.test"

	return r
}
