package econt_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sync"
	"testing"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/econt"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
)

// The answers of the public Econt demo, recorded by the PHP package (tests/Live) with personal
// data removed. The replay checks that this port sends the same methods to the same paths, in
// the same order, and reads the real answers the same way.

type exchange struct {
	Method      string          `json:"method"`
	URL         string          `json:"url"`
	Status      int             `json:"status"`
	ContentType string          `json:"contentType"`
	Type        string          `json:"type"`
	Body        json.RawMessage `json:"body"`
}

type replay struct {
	t     *testing.T
	mu    sync.Mutex
	queue []exchange
}

func (r *replay) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.queue) == 0 {
		r.t.Errorf("unexpected request %s %s: record again", req.Method, req.URL.Path)

		return nil, errors.New("no recorded answer")
	}
	next := r.queue[0]
	r.queue = r.queue[1:]
	recorded, _ := url.Parse(next.URL)
	if req.Method != next.Method || req.URL.Host != recorded.Host || req.URL.Path != recorded.Path {
		r.t.Errorf("sent %s %s%s, recorded %s %s%s", req.Method, req.URL.Host, req.URL.Path, next.Method, recorded.Host, recorded.Path)
	}
	body := []byte(next.Body)
	if next.Type == "pdf" {
		body = []byte("%PDF-1.4\n% recorded label stub\n%%EOF\n")
	}

	return &http.Response{
		StatusCode: next.Status,
		Header:     http.Header{"Content-Type": {next.ContentType}},
		Body:       io.NopCloser(bytes.NewReader(body)),
		Request:    req,
	}, nil
}

func live(t *testing.T, name string, password string) *econt.Courier {
	t.Helper()
	r := &replay{t: t}
	if err := json.Unmarshal(testkit.Fixture(t, "econt/live/"+name+".json"), &r.queue); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if len(r.queue) > 0 {
			t.Errorf("%d recorded answers were not used", len(r.queue))
		}
	})

	return econt.New(econt.Config{Username: "demo", Password: password}, testkit.Options(bg.WithHTTPClient(&http.Client{Transport: r}))...)
}

func ruseAddress(street string) bg.Address {
	return bg.Address{CityName: "Русе", PostCode: "7000", Street: street, StreetNo: "10", Block: "5", Entrance: "А", Floor: "3", Apartment: "12", Note: "Live test", CityID: "35"}
}

func liveOfficeRequest() bg.ShipmentRequest {
	return bg.ShipmentRequest{
		Sender:   bg.AtOffice("Test Sender", "0880000001", "9035"),
		Receiver: bg.AtOffice("Test Receiver", "0880000002", "1127"),
		Parcels:  []bg.Parcel{{WeightKg: 1.5}}, Contents: "Books",
		CODCents: 2550, DeclaredValueCents: 2550, Payer: bg.PayerSender, Reference: "live-test",
	}
}

func TestLiveListsCitiesOfficesLockersStreetsAndQuarters(t *testing.T) {
	c := live(t, "lists", "demo")
	ctx := context.Background()

	cities, err := c.Cities(ctx, "Русе", 20)
	if err != nil || cities[0].ID != "35" || cities[0].PostCode != "7000" {
		t.Fatalf("got %v %v", cities, err)
	}
	offices, _ := c.Offices(ctx, "35")
	lockers, _ := c.Lockers(ctx, "35")
	if len(offices) == 0 {
		t.Fatal("expected offices in Ruse")
	}
	for _, o := range append(offices, lockers...) {
		if o.CityID != "35" {
			t.Fatalf("office %s is not in Ruse", o.ID)
		}
	}
	streets, _ := c.Streets(ctx, "35", "Борисова", 20)
	quarters, _ := c.Streets(ctx, "35", "Дружба", 20)
	if len(streets) == 0 || len(quarters) == 0 || quarters[0].Type != bg.StreetTypeQuarter {
		t.Fatalf("got %v %v", streets, quarters)
	}
}

func TestLiveQuotesOfficeAndDoorDeliveries(t *testing.T) {
	c := live(t, "quotes", "demo")
	ctx := context.Background()

	office, err := c.Quote(ctx, liveOfficeRequest())
	if err != nil {
		t.Fatal(err)
	}
	door, err := c.Quote(ctx, bg.ShipmentRequest{
		Sender:   bg.AtOffice("Test Sender", "0880000001", "9035"),
		Receiver: bg.AtAddress("Test Receiver", "0880000002", ruseAddress("Александровска")),
		Parcels:  []bg.Parcel{{WeightKg: 1, WidthCm: 30, HeightCm: 20, LengthCm: 10}, {WeightKg: 2}},
		CODCents: 3000, DeclaredValueCents: 3000, Payer: bg.PayerReceiver,
	})
	if err != nil {
		t.Fatal(err)
	}
	if office.Total.Cents != 421 || office.Total.Currency != "EUR" || door.Total.Cents <= office.Total.Cents ||
		office.Delivery.Amount.Cents <= 0 || office.CODFee.Amount.Cents <= 0 || office.InsuranceFee.Amount.Cents <= 0 || door.CODFee == nil {
		t.Fatalf("unexpected quotes %+v %+v", office, door)
	}
}

func TestLiveCreatesLabelsTracksAndDeletesAShipment(t *testing.T) {
	c := live(t, "office-shipment", "demo")
	ctx := context.Background()

	s, err := c.CreateShipment(ctx, liveOfficeRequest())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := c.Cancel(ctx, s.TrackingNumber); err != nil {
			t.Error(err)
		}
	}()
	if s.TrackingNumber == "" || s.Price.Total.Cents <= 0 {
		t.Fatalf("unexpected %+v", s)
	}
	label, err := c.Label(ctx, s.TrackingNumber, "")
	if err != nil || !label.IsPDF() {
		t.Fatalf("label: %v", err)
	}
	events, err := c.Track(ctx, s.TrackingNumber)
	if err != nil || events[0].Status != bg.StatusCreated {
		t.Fatalf("track: %v %v", events, err)
	}
}

func TestLiveCreatesADoorShipmentRequestsACourierAndDeletesIt(t *testing.T) {
	c := live(t, "door-shipment-pickup", "demo")
	ctx := context.Background()
	sender := bg.AtAddress("Test Sender", "0880000001", ruseAddress("Александровска"))

	s, err := c.CreateShipment(ctx, bg.ShipmentRequest{
		Sender:   sender,
		Receiver: bg.AtAddress("Test Receiver", "0880000002", bg.Address{CityName: "Русе", PostCode: "7000", Street: "Борисова", StreetNo: "20", CityID: "35"}),
		Parcels:  []bg.Parcel{{WeightKg: 1}, {WeightKg: 2}}, Contents: "Books", Payer: bg.PayerReceiver,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Cancel(ctx, s.TrackingNumber) }()
	pickup, err := c.RequestPickup(ctx, bg.PickupRequest{
		Date: date(t, "2027-01-05"), ReadyFrom: "10:00", ReadyUntil: "17:00",
		TrackingNumbers: []string{s.TrackingNumber}, Parcels: 2, WeightKg: 3, Contact: &sender,
	})
	if err != nil || pickup.ID == "" {
		t.Fatalf("pickup: %+v %v", pickup, err)
	}
}

func TestLiveReturnsFieldErrors(t *testing.T) {
	c := live(t, "field-error", "demo")
	r := liveOfficeRequest()
	r.Receiver = bg.AtOffice("Test Receiver", "0880000002", "0")
	r.CODCents, r.DeclaredValueCents = 0, 0

	_, err := c.Quote(context.Background(), r)
	var e *bg.Error
	if !errors.As(err, &e) || !errors.Is(err, bg.ErrValidation) || len(e.Fields) == 0 {
		t.Fatalf("got %v", err)
	}
}

func TestLiveRejectsAWrongPassword(t *testing.T) {
	c := live(t, "wrong-password", "wrong")

	if _, err := c.Cities(context.Background(), "Русе", 5); !errors.Is(err, bg.ErrAuthentication) {
		t.Fatalf("got %v", err)
	}
}
