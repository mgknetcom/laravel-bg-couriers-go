package expressone_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/expressone"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
)

func setup(t *testing.T) (*expressone.Courier, *testkit.Server) {
	t.Helper()
	server := testkit.New(t)
	server.Handle("/authorize", testkit.JSON(t, "expressone/authorize.json"))
	server.Handle("/accesstoken", testkit.JSON(t, "expressone/accesstoken.json"))
	c := expressone.New(expressone.Config{Username: "exo-user", Password: "exo-secret", BaseURL: server.URL + "/api/web/1"}, testkit.Options()...)

	return c, server
}

func request() bg.ShipmentRequest {
	r := testkit.AddressRequest()
	r.Receiver = bg.AtAddress("Test Receiver", "0880000002", bg.Address{
		CityName: "София", PostCode: "1000", Street: "ЧЕРКОВНА", StreetNo: "33А", Entrance: "А", Floor: "4", Apartment: "45",
		Note: "звънец 45", CityID: "68134", StreetID: "3268",
	})
	r.Receiver.Email = "receiver@example.test"
	r.Parcels = []bg.Parcel{{WeightKg: 1.5}, {WeightKg: 2}}
	r.CODCents, r.DeclaredValueCents, r.Payer = 2550, 2000, bg.PayerReceiver

	return r
}

func TestSupportsEveryOperation(t *testing.T) {
	if n := len(expressone.New(expressone.Config{}).Capabilities()); n != len(bg.AllCapabilities()) {
		t.Fatalf("got %d", n)
	}
}

func TestLogsInWithTwoStepsAndSendsTheAccessToken(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/list-city", testkit.JSON(t, "expressone/cities.json"))

	cities, err := c.Cities(context.Background(), "софия", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(cities) != 2 || cities[0].Name != "СОФИЯ" || cities[1].Name != "СОФИЯНЦИ" || cities[0].ID != "68134" || cities[0].PostCode != "1000" {
		t.Fatalf("unexpected %+v", cities)
	}
	if b := server.Last(t, "/authorize").JSON(); b["username"] != "exo-user" || b["password"] != "exo-secret" {
		t.Fatalf("unexpected %v", b)
	}
	if b := server.Last(t, "/accesstoken").JSON(); b["authorization_code"] != "eb9155aaea82d968046b01d3b9ae075f" {
		t.Fatalf("unexpected %v", b)
	}
	list := server.Last(t, "/list-city")
	if list.Header.Get("X-Access-Token") != "74191f2b7fb6da7e60be2d5bee345a8b" || list.JSON()["country_id"] != 100.0 {
		t.Fatalf("unexpected %v", list.Header)
	}
}

func TestNeedsAUsername(t *testing.T) {
	c := expressone.New(expressone.Config{Password: "p"})
	if _, err := c.Cities(context.Background(), "София", 5); !errors.Is(err, bg.ErrMissingConfig) {
		t.Fatalf("got %v", err)
	}
}

func TestLogsInAgainOnceWhenTheTokenIsRefused(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/list-city", testkit.JSON(t, "expressone/error-token.json"), testkit.JSON(t, "expressone/cities.json"))

	cities, err := c.Cities(context.Background(), "Русе", 20)
	if err != nil || len(cities) != 1 || server.Count("") != 6 {
		t.Fatalf("got %v %v, %d requests", cities, err, server.Count(""))
	}
}

func TestReportsATokenThatStaysRefused(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/list-city", testkit.JSON(t, "expressone/error-token.json"))

	if _, err := c.Cities(context.Background(), "Русе", 20); !errors.Is(err, bg.ErrAuthentication) {
		t.Fatalf("got %v", err)
	}
}

func TestListsStreetsAndQuartersOfACity(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/list-street", testkit.JSON(t, "expressone/streets.json"))
	ctx := context.Background()

	streets, _ := c.Streets(ctx, "68134", "черк", 20)
	quarters, _ := c.Streets(ctx, "68134", "младост", 20)
	if streets[0].Name != "ул. ЧЕРКОВНА" || streets[0].ID != "3268" || quarters[0].Type != bg.StreetTypeQuarter {
		t.Fatalf("unexpected %+v %+v", streets, quarters)
	}
	if server.Last(t, "list-street").JSON()["city_id"] != 68134.0 {
		t.Fatal("expected the city id as a number")
	}
}

func TestSplitsOfficesAndEXOBOXLockersAndMapsTheHours(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/list-office", testkit.JSON(t, "expressone/offices.json"))
	ctx := context.Background()

	offices, _ := c.Offices(ctx, "68134")
	lockers, _ := c.Lockers(ctx, "")
	all, _ := c.Offices(ctx, "")
	hours := offices[0].WorkingHours
	if len(offices) != 1 || offices[0].ID != "101" || hours["mon"] != "09:00-18:00" || hours["sat"] != "10:00-14:00" || hours["sun"] != "" {
		t.Fatalf("unexpected %+v", offices)
	}
	if len(lockers) != 1 || !lockers[0].IsLocker() || len(all) != 2 {
		t.Fatalf("unexpected %+v %d", lockers, len(all))
	}
}

func TestQuotesByCityWeightCODAndInsurance(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/calculate-bol", testkit.JSON(t, "expressone/calculate.json"))

	q, err := c.Quote(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if q.Total != (bg.Money{Cents: 432, Currency: "EUR"}) || q.Delivery.Amount.Cents != 350 || q.Delivery.VATPercent != nil ||
		q.InsuranceFee.Amount.Cents != 10 || q.VAT.Cents != 72 || q.CODFee != nil {
		t.Fatalf("unexpected %+v", q)
	}
	b := server.Last(t, "calculate-bol").JSON()
	if b["RECEIVER_CITY_ID"] != 68134.0 || b["WEIGHT"] != 3.5 || b["COD"] != 25.5 || b["INSURANCE"] != 20.0 {
		t.Fatalf("unexpected %v", b)
	}
}

func TestLeavesThePartsNilWhenTheCalculationDoesNotListThem(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/calculate-bol", testkit.Value(map[string]any{"status": 0, "message": "", "data": map[string]any{"TOTAL": "4.32"}}))

	q, err := c.Quote(context.Background(), request())
	if err != nil || q.Total.Cents != 432 || q.HasBreakdown() {
		t.Fatalf("got %+v %v", q, err)
	}
}

func TestFindsTheCityOfAnOfficeForAQuote(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/list-office", testkit.JSON(t, "expressone/offices.json"))
	server.Handle("/api/web/1/calculate-bol", testkit.JSON(t, "expressone/calculate.json"))

	if _, err := c.Quote(context.Background(), testkit.OfficeToOffice("101", "5001")); err != nil {
		t.Fatal(err)
	}
	if server.Last(t, "calculate-bol").JSON()["RECEIVER_CITY_ID"] != 68134.0 {
		t.Fatal("expected the city of the locker")
	}
}

func TestCreatesABillOfLadingToAnAddressFromTheStreetList(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/create-bol", testkit.JSON(t, "expressone/create-bol.json"))

	s, err := c.CreateShipment(context.Background(), request())
	if err != nil || s.TrackingNumber != "15749394" || s.Price.Total.Cents != 432 {
		t.Fatalf("got %+v %v", s, err)
	}
	b := server.Last(t, "create-bol").JSON()
	want := map[string]any{
		"RECEIVER_NAME": "Test Receiver", "RECEIVER_PHONE": "0880000002", "RECEIVER_CITY_ID": 68134.0, "RECEIVER_STREET_ID": 3268.0,
		"RECEIVER_STREET_TYPE": 1.0, "RECEIVER_STREET_NO": "33А", "RECEIVER_ENTRANCE": "А", "RECEIVER_FLOOR": "4", "RECEIVER_APARTMENT": "45",
		"RECEIVER_ADDITIONAL_INFO": "звънец 45", "PACK_COUNT": 2.0, "WEIGHT": 3.5, "COD": 25.5, "PAYER": 1.0,
	}
	for key, value := range want {
		if b[key] != value {
			t.Errorf("%s = %v, want %v", key, b[key], value)
		}
	}
	if _, ok := b["TAKE_OFFICE_ID"]; ok {
		t.Error("an address shipment has no office")
	}
}

func TestSendsTheWholeAddressAsTextWhenTheStreetIsNotFromTheList(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/create-bol", testkit.JSON(t, "expressone/create-bol.json"))

	_, _ = c.CreateShipment(context.Background(), testkit.AddressRequest())
	b := server.Last(t, "create-bol").JSON()
	if b["RECEIVER_ADDITIONAL_INFO"] != "ул. Александровска 1 ет. 2" || b["RECEIVER_STREET_ID"] != nil {
		t.Fatalf("unexpected %v", b)
	}
}

func TestCreatesABillOfLadingToAnEXOBOXLocker(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/create-bol", testkit.JSON(t, "expressone/create-bol.json"))

	_, _ = c.CreateShipment(context.Background(), testkit.OfficeToOffice("101", "5001"))
	if b := server.Last(t, "create-bol").JSON(); b["TAKE_OFFICE_ID"] != 5001.0 || b["RECEIVER_CITY_ID"] != nil {
		t.Fatalf("unexpected %v", b)
	}
}

func TestNeverRetriesABillOfLading(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/create-bol", testkit.Text(502, "", ""))

	_, err := c.CreateShipment(context.Background(), request())
	var e *bg.Error
	if !errors.As(err, &e) || !e.OutcomeUnknown || server.Count("create-bol") != 1 {
		t.Fatalf("got %v, %d requests", err, server.Count("create-bol"))
	}
}

func TestTurnsAMessageWithoutDataIntoAValidationError(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/create-bol", testkit.JSON(t, "expressone/error-validation.json"))

	if _, err := c.CreateShipment(context.Background(), request()); !errors.Is(err, bg.ErrValidation) || !strings.Contains(err.Error(), "invalid phone number") {
		t.Fatalf("got %v", err)
	}
}

func TestDecodesTheBase64LabelAndAsksForTheFormatOfThePaperSize(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/print-bol", testkit.JSON(t, "expressone/print-bol.json"))

	label, err := c.Label(context.Background(), "15749394", bg.A6)
	if err != nil || !label.IsPDF() {
		t.Fatalf("got %v", err)
	}
	if b := server.Last(t, "print-bol").JSON(); b["bol_id"] != "15749394" || b["pdfformat"] != 2.0 {
		t.Fatalf("unexpected %v", b)
	}
}

func TestTracksOldestFirstWithNormalisedStatuses(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/track-bol", testkit.JSON(t, "expressone/track-bol.json"))

	events, err := c.Track(context.Background(), "15749394")
	if err != nil {
		t.Fatal(err)
	}
	var statuses []bg.TrackingStatus
	for _, e := range events {
		statuses = append(statuses, e.Status)
	}
	if !testkit.Equal(statuses, []bg.TrackingStatus{bg.StatusCreated, bg.StatusOutForDelivery, bg.StatusDelivered}) || events[2].Location != "СОФИЯ ЦЕНТЪР" || events[2].Code != "7" {
		t.Fatalf("unexpected %+v", events)
	}
}

func TestCancelsABillOfLading(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/cancel-bol", testkit.JSON(t, "expressone/cancel-bol.json"))

	if err := c.Cancel(context.Background(), "15749394"); err != nil {
		t.Fatal(err)
	}
	if server.Last(t, "cancel-bol").JSON()["bol_id"] != "15749394" {
		t.Fatal("expected the bill of lading")
	}
}

func TestRequestsACourier(t *testing.T) {
	c, server := setup(t)
	server.Handle("/api/web/1/request-courier", testkit.JSON(t, "expressone/request-courier.json"))

	pickup, err := c.RequestPickup(context.Background(), bg.PickupRequest{
		Date: time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), ReadyFrom: "13:00", ReadyUntil: "17:00", TrackingNumbers: []string{"15749394"}, WeightKg: 3.5,
	})
	if err != nil || pickup.ID != "88001" {
		t.Fatalf("got %+v %v", pickup, err)
	}
	if b := server.Last(t, "request-courier").JSON(); b["count"] != 1.0 || b["weight"] != 3.5 || b["readiness"] != "13:00-17:00" {
		t.Fatalf("unexpected %v", b)
	}
}
