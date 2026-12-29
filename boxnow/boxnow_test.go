package boxnow_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/boxnow"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
)

func setup(t *testing.T, change ...func(*boxnow.Config)) (*boxnow.Courier, *testkit.Server) {
	t.Helper()
	server := testkit.New(t)
	cfg := boxnow.Config{ClientID: "boxnow-client", ClientSecret: "boxnow-secret", SandboxURL: server.URL, OriginLocationID: "2"}
	for _, f := range change {
		f(&cfg)
	}

	return boxnow.New(cfg, testkit.Options()...), server
}

func lockerRequest() bg.ShipmentRequest {
	r := testkit.OfficeToOffice("", "")
	r.Sender = bg.AtAddress("Shop Ltd", "0880000001", bg.Address{CityName: "Русе", PostCode: "7000"})
	r.Receiver = bg.AtLocker("Test Receiver", "0880 000 002", "4021")
	r.Receiver.Email = "receiver@example.test"

	return r
}

func TestSupportsLockersButNotQuotesCitiesOrOffices(t *testing.T) {
	c := boxnow.New(boxnow.Config{})
	ctx := context.Background()
	if !c.Supports(bg.CapLockers) || c.Supports(bg.CapQuote) || c.Supports(bg.CapCities) || c.Supports(bg.CapOffices) {
		t.Fatal("wrong capabilities")
	}
	_, err := c.Quote(ctx, lockerRequest())
	if !errors.Is(err, bg.ErrUnsupported) || !strings.Contains(err.Error(), `"quote"`) || !strings.Contains(err.Error(), "flat price") {
		t.Fatalf("got %v", err)
	}
	if _, err := c.Cities(ctx, "София", 5); !errors.Is(err, bg.ErrUnsupported) {
		t.Fatalf("got %v", err)
	}
	if _, err := c.Offices(ctx, ""); !errors.Is(err, bg.ErrUnsupported) {
		t.Fatalf("got %v", err)
	}
	if _, err := c.Streets(ctx, "1", "", 5); !errors.Is(err, bg.ErrUnsupported) {
		t.Fatalf("got %v", err)
	}
}

func TestExposesTheLockerLimits(t *testing.T) {
	limits := boxnow.New(boxnow.Config{}).Limits()
	if !limits.Delivers(bg.ToLocker) || limits.Delivers(bg.ToAddress) || limits.MaxWeightKg != 20 || !limits.FlatPrice ||
		!limits.Fits(bg.Parcel{WeightKg: 5, WidthCm: 60, HeightCm: 30, LengthCm: 40}) ||
		limits.Fits(bg.Parcel{WeightKg: 5, WidthCm: 70, HeightCm: 30, LengthCm: 40}) || limits.Fits(bg.Parcel{WeightKg: 21}) {
		t.Fatalf("unexpected %+v", limits)
	}
}

func TestGetsATokenOnceAndListsLockers(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/v1/auth-sessions", testkit.JSON(t, "boxnow/auth.json"))
	server.Handle("/api/v1/destinations*", testkit.JSON(t, "boxnow/destinations.json"))
	ctx := context.Background()

	all, _ := c.Lockers(ctx, "")
	ruse, _ := c.Lockers(ctx, "7000")
	sofia, _ := c.Lockers(ctx, "софия")
	if len(all) != 2 || all[0].ID != "4021" || !all[0].IsLocker() || all[0].Name != "Витоша 1" || all[0].Address != "бул. Витоша 1" || *all[0].Latitude != 42.6977 ||
		len(ruse) != 1 || ruse[0].ID != "5133" || sofia[0].ID != "4021" {
		t.Fatalf("unexpected %+v / %+v / %+v", all, ruse, sofia)
	}
	if server.Count("") != 2 {
		t.Fatalf("sent %d", server.Count(""))
	}
	login := server.Last(t, "auth-sessions").JSON()
	if login["grant_type"] != "client_credentials" || login["client_id"] != "boxnow-client" || login["client_secret"] != "boxnow-secret" {
		t.Fatalf("unexpected %v", login)
	}
	list := server.Last(t, "destinations")
	if list.URL() != "/api/v1/destinations?locationType=apm" || list.Header.Get("Authorization") != "Bearer fixture-token-1" {
		t.Fatalf("unexpected %s %v", list.URL(), list.Header)
	}
}

func TestCreatesADeliveryRequestWithCashOnDelivery(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/v1/auth-sessions", testkit.JSON(t, "boxnow/auth.json"))
	server.Handle("/api/v1/delivery-requests", testkit.JSON(t, "boxnow/delivery-request.json"))
	r := lockerRequest()
	r.Parcels = []bg.Parcel{{WeightKg: 1.5}, {WeightKg: 0.5}}
	r.DeclaredValueCents = 4000

	s, err := c.CreateShipment(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if s.TrackingNumber != "1234567890" || !strings.Contains(string(s.Raw), `"referenceNumber":"9100001234"`) {
		t.Fatalf("unexpected %+v", s)
	}
	body := server.Last(t, "delivery-requests").JSON()
	want := map[string]any{
		"orderNumber": "ORDER-1", "invoiceValue": "40.00", "paymentMode": "cod", "amountToBeCollected": "25.50", "allowReturn": true,
		"origin": map[string]any{"contactName": "Shop Ltd", "contactNumber": "+359880000001", "locationId": "2"},
		"destination": map[string]any{
			"contactName": "Test Receiver", "contactNumber": "+359880000002", "contactEmail": "receiver@example.test", "locationId": "4021",
		},
		"items": []any{
			map[string]any{"id": "ORDER-1-1", "name": "Books", "value": "20.00", "weight": 1.5},
			map[string]any{"id": "ORDER-1-2", "name": "Books", "value": "20.00", "weight": 0.5},
		},
	}
	if !testkit.Equal(body, want) {
		t.Fatalf("got %v", body)
	}
}

func TestCreatesAPrepaidRequestWithAGeneratedOrderNumber(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/v1/auth-sessions", testkit.JSON(t, "boxnow/auth.json"))
	server.Handle("/api/v1/delivery-requests", testkit.JSON(t, "boxnow/delivery-request.json"))
	r := lockerRequest()
	r.CODCents, r.DeclaredValueCents, r.Reference = 0, 0, ""

	_, _ = c.CreateShipment(context.Background(), r)
	body := server.Last(t, "delivery-requests").JSON()
	if body["paymentMode"] != "prepaid" || body["amountToBeCollected"] != "0.00" || !strings.HasPrefix(body["orderNumber"].(string), "bgc-") {
		t.Fatalf("got %v", body)
	}
}

func TestRefusesDoorDeliveryAndNeedsAnOrigin(t *testing.T) {
	c, _ := setup(t)
	if _, err := c.CreateShipment(context.Background(), testkit.AddressRequest()); !errors.Is(err, bg.ErrValidation) || !strings.Contains(err.Error(), "lockers only") {
		t.Fatalf("got %v", err)
	}
	c, _ = setup(t, func(cfg *boxnow.Config) { cfg.OriginLocationID = "" })
	if _, err := c.CreateShipment(context.Background(), lockerRequest()); !errors.Is(err, bg.ErrMissingConfig) || !strings.Contains(err.Error(), "BOXNOW_ORIGIN_LOCATION_ID") {
		t.Fatalf("got %v", err)
	}
}

func TestDownloadsTheLabel(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/v1/auth-sessions", testkit.JSON(t, "boxnow/auth.json"))
	server.Handle("/api/v1/parcels/1234567890/label.pdf", testkit.PDF(t, "boxnow/label.pdf"))

	if label, err := c.Label(context.Background(), "1234567890", ""); err != nil || !label.IsPDF() {
		t.Fatalf("got %v", err)
	}
}

func TestTracksAParcelOldestFirst(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/v1/auth-sessions", testkit.JSON(t, "boxnow/auth.json"))
	server.Handle("/api/v1/parcels*", testkit.JSON(t, "boxnow/parcels.json"))

	events, err := c.Track(context.Background(), "1234567890")
	if err != nil {
		t.Fatal(err)
	}
	var statuses []bg.TrackingStatus
	for _, e := range events {
		statuses = append(statuses, e.Status)
	}
	if !testkit.Equal(statuses, []bg.TrackingStatus{bg.StatusCreated, bg.StatusInTransit, bg.StatusAtOffice, bg.StatusDelivered}) || events[3].Location != "BOX NOW Витоша" {
		t.Fatalf("unexpected %+v", events)
	}
	if u := server.Last(t, "parcels").URL(); u != "/api/v1/parcels?parcelId=1234567890" {
		t.Fatalf("got %s", u)
	}
}

func TestReportsAnUnknownParcel(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/v1/auth-sessions", testkit.JSON(t, "boxnow/auth.json"))
	server.Handle("/api/v1/parcels*", testkit.JSON(t, "boxnow/parcels-empty.json"))

	if _, err := c.Track(context.Background(), "0000000000"); !errors.Is(err, bg.ErrValidation) || !strings.Contains(err.Error(), "Unknown parcel") {
		t.Fatalf("got %v", err)
	}
}

func TestCancelsAParcel(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/v1/auth-sessions", testkit.JSON(t, "boxnow/auth.json"))
	server.Handle("/api/v1/parcels/1234567890:cancel", testkit.Text(200, "", ""))

	if err := c.Cancel(context.Background(), "1234567890"); err != nil {
		t.Fatal(err)
	}
	if r := server.Last(t, "cancel"); r.Method != "POST" || r.Path != "/api/v1/parcels/1234567890:cancel" {
		t.Fatalf("got %s %s", r.Method, r.Path)
	}
}

func TestMapsPCodesToValidationErrors(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/v1/auth-sessions", testkit.JSON(t, "boxnow/auth.json"))
	server.Handle("/api/v1/delivery-requests", testkit.JSON(t, "boxnow/error-p402.json", 400))

	_, err := c.CreateShipment(context.Background(), lockerRequest())
	var e *bg.Error
	if !errors.As(err, &e) || !errors.Is(err, bg.ErrValidation) || e.Code != "P402" || !has(e, "P402") {
		t.Fatalf("got %v", err)
	}
}

func TestRefreshesAnExpiredTokenOnce(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/v1/auth-sessions",
		testkit.Value(map[string]any{"access_token": "old", "expires_in": 3600}),
		testkit.Value(map[string]any{"access_token": "new", "expires_in": 3600}))
	server.Handle("/api/v1/parcels*", testkit.JSON(t, "boxnow/error-401.json", 401), testkit.JSON(t, "boxnow/parcels.json"))

	events, err := c.Track(context.Background(), "1234567890")
	if err != nil || len(events) != 4 {
		t.Fatalf("got %v %v", events, err)
	}
	if server.Last(t, "parcels").Header.Get("Authorization") != "Bearer new" {
		t.Fatal("expected the new token")
	}
}

func TestFailsClearlyOnWrongClientCredentials(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/v1/auth-sessions", testkit.JSON(t, "boxnow/error-401.json", 401))

	_, err := c.Lockers(context.Background(), "")
	if !errors.Is(err, bg.ErrAuthentication) || !strings.Contains(err.Error(), "client id or secret") || strings.Contains(err.Error(), "boxnow-secret") {
		t.Fatalf("got %v", err)
	}
}

func TestSendsThePartnerHeader(t *testing.T) {
	c, server := setup(t, func(cfg *boxnow.Config) { cfg.PartnerID = "77" })
	server.Handle("/api/v1/auth-sessions", testkit.JSON(t, "boxnow/auth.json"))
	server.Handle("/api/v1/destinations*", testkit.JSON(t, "boxnow/destinations.json"))

	_, _ = c.Lockers(context.Background(), "")
	if server.Last(t, "destinations").Header.Get("X-PartnerID") != "77" {
		t.Fatal("expected the partner header")
	}
}

func TestSyncReloadsTheLockers(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/v1/auth-sessions", testkit.JSON(t, "boxnow/auth.json"))
	server.Handle("/api/v1/destinations*", testkit.JSON(t, "boxnow/destinations.json"))

	counts, err := c.Sync(context.Background())
	if err != nil || !testkit.Equal(counts, []bg.ListCount{{List: "lockers", Count: 2}}) {
		t.Fatalf("got %v %v", counts, err)
	}
}

func has(e *bg.Error, field string) bool {
	_, ok := e.Field(field)

	return ok
}
