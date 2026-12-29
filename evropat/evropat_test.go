package evropat_test

import (
	"context"
	"errors"
	"testing"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/evropat"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
)

func setup(t *testing.T, change ...func(*evropat.Config)) (*evropat.Courier, *testkit.Server) {
	t.Helper()
	server := testkit.New(t)
	cfg := evropat.Config{APIKey: "evropat-key", BaseURL: server.URL}
	for _, f := range change {
		f(&cfg)
	}

	return evropat.New(cfg, testkit.Options()...), server
}

func doorRequest() bg.ShipmentRequest {
	r := testkit.AddressRequest()
	r.Sender = bg.AtOffice("Test Sender", "0880000001", "605")
	r.Receiver = bg.AtAddress("Test Receiver", "0880000002", bg.Address{
		CityName: "София", Street: "бул. витоша", StreetNo: "1", Block: "5", Entrance: "А", Floor: "3", Apartment: "12",
		Note: "звънец 12", CityID: "273", StreetID: "133200",
	})
	r.Receiver.Email = "receiver@example.test"
	r.Parcels = []bg.Parcel{{WeightKg: 1}, {WeightKg: 2}}
	r.CODCents, r.DeclaredValueCents, r.Payer = 2550, 2000, bg.PayerReceiver

	return r
}

func TestDeliversToOfficesAndAddressesOnly(t *testing.T) {
	c := evropat.New(evropat.Config{})
	if c.Supports(bg.CapLockers) || c.Limits().Delivers(bg.ToLocker) || c.Limits().MaxParcels != 10 {
		t.Fatal("wrong capabilities")
	}
	if _, err := c.Lockers(context.Background(), ""); !errors.Is(err, bg.ErrUnsupported) {
		t.Fatalf("got %v", err)
	}
}

func TestSearchesCitiesWithTheAPIKeyInTheBody(t *testing.T) {
	c, server := setup(t)
	server.Handle("/getdestinations", testkit.JSON(t, "evropat/destinations.json"))

	cities, err := c.Cities(context.Background(), "Плов", 5)
	if err != nil || cities[0].ID != "3792" || cities[0].NameEn != "Plovdiv" || cities[0].PostCode != "4000" {
		t.Fatalf("got %+v %v", cities, err)
	}
	if b := server.Last(t, "getdestinations").JSON(); b["clientKey"] != "evropat-key" || b["prefix"] != "Плов" || b["limit"] != 5.0 {
		t.Fatalf("unexpected %v", b)
	}
}

func TestTurnsAnInvalidKeyIntoAnAuthenticationError(t *testing.T) {
	c, server := setup(t)
	server.Handle("*", testkit.JSON(t, "evropat/error-key.json"))

	if _, err := c.Cities(context.Background(), "Русе", 5); !errors.Is(err, bg.ErrAuthentication) {
		t.Fatalf("got %v", err)
	}
}

func TestListsStreetsAndQuartersOfADestination(t *testing.T) {
	c, server := setup(t)
	server.Handle("/getaddresses", testkit.JSON(t, "evropat/addresses.json"))

	streets, _ := c.Streets(context.Background(), "273", "вит", 20)
	if streets[0].Type != bg.StreetTypeQuarter || streets[1].Name != "бул. витоша" || streets[1].ID != "133200" {
		t.Fatalf("unexpected %+v", streets)
	}
	if b := server.Last(t, "getaddresses").JSON(); b["destinationID"] != 273.0 || b["prefix"] != "вит" {
		t.Fatalf("unexpected %v", b)
	}
}

func TestLoadsEveryOfficeOnceAndFiltersByDestination(t *testing.T) {
	c, server := setup(t)
	server.Handle("/getoffices", testkit.JSON(t, "evropat/offices.json"))
	ctx := context.Background()

	offices, _ := c.Offices(ctx, "3792")
	all, _ := c.Offices(ctx, "")
	if len(offices) != 1 || offices[0].WorkingHours["mon"] != "09:00-18:00" || len(all) != 2 {
		t.Fatalf("unexpected %+v", offices)
	}
	if server.Count("") != 1 || server.Last(t, "getoffices").JSON()["limit"] != -1.0 {
		t.Fatal("expected one request for every office")
	}
}

func TestQuotesOfficeToDoorWithTheEURPrice(t *testing.T) {
	c, server := setup(t)
	server.Handle("/getoffices", testkit.JSON(t, "evropat/offices.json"))
	server.Handle("/calculateprice", testkit.JSON(t, "evropat/calculate.json"))

	q, err := c.Quote(context.Background(), doorRequest())
	if err != nil || q.Total != (bg.Money{Cents: 609, Currency: "EUR"}) || q.HasBreakdown() {
		t.Fatalf("got %+v %v", q, err)
	}
	b := server.Last(t, "calculateprice").JSON()
	want := map[string]any{"fromDestID": 3792.0, "toDestID": 273.0, "deliveryType": 2.0, "payer": 2.0, "method": 2.0, "weight": 3.0, "parcelsCount": 2.0, "cashOnDelivery": 25.5, "insurance": 20.0}
	for key, value := range want {
		if b[key] != value {
			t.Errorf("%s = %v, want %v", key, b[key], value)
		}
	}
}

func TestReadsTheMainPriceWhenItIsAlreadyInEUR(t *testing.T) {
	c, server := setup(t)
	server.Handle("/calculateprice", testkit.JSON(t, "evropat/calculate-eur.json"))
	r := testkit.AddressRequest()
	r.Sender = bg.AtAddress("Test Sender", "0880000001", bg.Address{CityName: "Пловдив", CityID: "3792", Street: "ул. Пример", StreetNo: "1"})

	q, err := c.Quote(context.Background(), r)
	if err != nil || q.Total.Cents != 645 || q.Delivery.Amount.Cents != 500 || q.Delivery.VATPercent != nil || q.CODFee.Amount.Cents != 40 || q.InsuranceFee.Amount.Cents != 10 || q.VAT != nil {
		t.Fatalf("got %+v %v", q, err)
	}
}

func TestCreatesAWaybillWithTheBuildingDetails(t *testing.T) {
	c, server := setup(t)
	server.Handle("/getoffices", testkit.JSON(t, "evropat/offices.json"))
	server.Handle("/createshipment", testkit.JSON(t, "evropat/create-extended.json"))

	s, err := c.CreateShipment(context.Background(), doorRequest())
	if err != nil || s.TrackingNumber != "9100000000" || s.Price.Total.Cents != 609 {
		t.Fatalf("got %+v %v", s, err)
	}
	b := server.Last(t, "createshipment").JSON()
	want := map[string]any{
		"senderDestID": 3792.0, "senderOfficeID": 605.0, "senderPhone": "+359880000001", "recipientDestID": 273.0, "recipientAddressID": "133200",
		"recipientAddressNumber": "1", "recipientBuildingNumber": "5", "recipientEntranceNumber": "А", "recipientFloorNumber": "3",
		"recipientApartmentNumber": "12", "recipientAddressAddition": "звънец 12", "deliveryType": 2.0, "paymentWay": 2.0,
		"parcelCount": 2.0, "shipmentValue": 20.0, "extendedResponse": true,
	}
	for key, value := range want {
		if b[key] != value {
			t.Errorf("%s = %v, want %v", key, b[key], value)
		}
	}
}

func TestPaysByInvoiceWithAContractNumber(t *testing.T) {
	c, server := setup(t, func(cfg *evropat.Config) { cfg.ClientNumber = "C-100" })
	server.Handle("/getoffices", testkit.JSON(t, "evropat/offices.json"))
	server.Handle("/createshipment", testkit.JSON(t, "evropat/create-standard.json"))

	s, err := c.CreateShipment(context.Background(), testkit.OfficeToOffice("605", "107"))
	if err != nil || s.TrackingNumber != "9100000001" {
		t.Fatalf("got %+v %v", s, err)
	}
	b := server.Last(t, "createshipment").JSON()
	if b["paymentWay"] != 3.0 || b["clientNumber"] != "C-100" || b["deliveryType"] != 1.0 || b["recipientOfficeID"] != 107.0 {
		t.Fatalf("unexpected %v", b)
	}
}

func TestMapsTheErrorCodeToAField(t *testing.T) {
	c, server := setup(t)
	server.Handle("/getoffices", testkit.JSON(t, "evropat/offices.json"))
	server.Handle("/createshipment", testkit.JSON(t, "evropat/error-phone.json"))

	_, err := c.CreateShipment(context.Background(), doorRequest())
	var e *bg.Error
	if !errors.As(err, &e) || e.Code != "INVALID_RECIPIENT_PHONE" {
		t.Fatalf("got %v", err)
	}
	if _, ok := e.Field("recipientPhone"); !ok {
		t.Fatalf("unexpected fields %+v", e.Fields)
	}
	if evropat.FieldOf("INVALID_SENDER_DEST_ID") != "senderDestId" {
		t.Fatal(evropat.FieldOf("INVALID_SENDER_DEST_ID"))
	}
}

func TestNeverRetriesAWaybill(t *testing.T) {
	c, server := setup(t)
	server.Handle("/getoffices", testkit.JSON(t, "evropat/offices.json"))
	server.Handle("/createshipment", testkit.Text(500, "", ""))

	_, err := c.CreateShipment(context.Background(), doorRequest())
	var e *bg.Error
	if !errors.As(err, &e) || !e.OutcomeUnknown || server.Count("createshipment") != 1 {
		t.Fatalf("got %v, %d requests", err, server.Count("createshipment"))
	}
}

func TestPrintsManyWaybillsInOnePDF(t *testing.T) {
	c, server := setup(t)
	server.Handle("/print*", testkit.PDF(t, "speedy/label.pdf"))

	labels, err := c.Labels(context.Background(), []string{"9100000000", "9100000001"}, bg.A6)
	if err != nil || len(labels) != 1 || !testkit.Equal(labels[0].Covers(), []string{"9100000000", "9100000001"}) {
		t.Fatalf("got %+v %v", labels, err)
	}
	r := server.Last(t, "print")
	if r.Method != "GET" || r.Query.Get("barcodes") != `["9100000000","9100000001"]` || r.Query.Get("format") != "A6" || r.Query.Get("clientKey") != "evropat-key" {
		t.Fatalf("unexpected %s", r.URL())
	}
}

func TestPrintsInChunksOf200(t *testing.T) {
	c, server := setup(t)
	server.Handle("/print*", testkit.PDF(t, "speedy/label.pdf"))
	numbers := make([]string, 201)
	for i := range numbers {
		numbers[i] = "91" + string(rune('0'+i%10))
	}

	labels, _ := c.Labels(context.Background(), numbers, "")
	if len(labels) != 2 || len(labels[1].Covers()) != 1 || server.Last(t, "print").Query.Get("format") != "A4" {
		t.Fatalf("got %d labels", len(labels))
	}
}

func TestReportsAPrintError(t *testing.T) {
	c, server := setup(t)
	server.Handle("/print*", testkit.JSON(t, "evropat/error-key.json"))

	if _, err := c.Label(context.Background(), "9100000000", ""); !errors.Is(err, bg.ErrAuthentication) {
		t.Fatalf("got %v", err)
	}
}

func TestTracksOldestFirst(t *testing.T) {
	c, server := setup(t)
	server.Handle("/getshipmenthistory", testkit.JSON(t, "evropat/history.json"))

	events, err := c.Track(context.Background(), "9100000000")
	if err != nil || len(events) != 2 || events[0].Status != bg.StatusCreated || events[1].Status != bg.StatusDelivered || events[0].Description != "Създадена през интеграция" {
		t.Fatalf("got %+v %v", events, err)
	}
}

func TestCancelsAWaybill(t *testing.T) {
	c, server := setup(t)
	server.Handle("/cancelshipment", testkit.JSON(t, "evropat/cancel.json"))

	if err := c.Cancel(context.Background(), "9100000000"); err != nil {
		t.Fatal(err)
	}
	if server.Last(t, "cancelshipment").JSON()["shipmentBarcode"] != "9100000000" {
		t.Fatal("expected the barcode")
	}
}

func TestRequestsACourierWithTheFirstWaybillAsTemplate(t *testing.T) {
	c, server := setup(t)
	server.Handle("/createcourierrequest", testkit.JSON(t, "evropat/courier-request.json"))
	contact := bg.AtOffice("Test Sender", "0880000001", "605")

	pickup, err := c.RequestPickup(context.Background(), bg.PickupRequest{
		Date: time.Date(2027, 1, 5, 0, 0, 0, 0, time.UTC), ReadyFrom: "13:00", ReadyUntil: "17:00", TrackingNumbers: []string{"9100000000"}, Contact: &contact,
	})
	if err != nil || pickup.ID != "1" {
		t.Fatalf("got %+v %v", pickup, err)
	}
	b := server.Last(t, "createcourierrequest").JSON()
	if b["pickupDate"] != "2027-01-05" || b["pickupTimeFrom"] != "13:00" || b["pickupTimeTo"] != "17:00" || b["shipmentBarcode"] != "9100000000" || b["phone"] != "+359880000001" {
		t.Fatalf("unexpected %v", b)
	}
}
