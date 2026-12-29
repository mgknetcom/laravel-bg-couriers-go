package bgcouriers_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/internal/testkit"
)

func office(id string) bg.Party { return bg.AtOffice("Иван Петров", "0888123456", id) }

func request(parcels ...bg.Parcel) bg.ShipmentRequest {
	return bg.ShipmentRequest{Sender: office("1"), Receiver: office("2"), Parcels: parcels}
}

func invalid(t *testing.T, err error, part string) {
	t.Helper()
	if !errors.Is(err, bg.ErrInvalidRequest) || !strings.Contains(err.Error(), part) {
		t.Errorf("expected an invalid request about %q, got %v", part, err)
	}
}

func TestPartiesNeedAnAddressOrAnOfficeAndANameAndPhone(t *testing.T) {
	invalid(t, bg.Party{Name: "Иван", Phone: "0888123456"}.Validate(), "address or an office")
	invalid(t, bg.Party{Name: "Иван", Phone: "0888123456", OfficeID: ""}.Validate(), "address or an office")
	for _, p := range [][2]string{{"", "0888123456"}, {"   ", "0888123456"}, {"Иван", ""}, {"Иван", " "}} {
		invalid(t, bg.AtOffice(p[0], p[1], "1").Validate(), "name and a phone")
	}
	invalid(t, bg.AtAddress("Иван", "1", bg.Address{CityName: "  "}).Validate(), "city")
	if !office("1127").ToOffice() || bg.AtLocker("A", "1", "L1").OfficeType != bg.OfficeTypeLocker || !bg.AtLocker("A", "1", "L1").ToLocker() ||
		bg.AtAddress("A", "1", bg.Address{CityName: "Русе"}).ToOffice() {
		t.Fatal("wrong party builders")
	}
}

func TestRejectsEmptyOrNegativeShipmentData(t *testing.T) {
	invalid(t, request().Validate(), "at least one parcel")
	r := request(bg.Parcel{WeightKg: 1})
	r.CODCents = -1
	invalid(t, r.Validate(), "cash on delivery")
	r.CODCents, r.DeclaredValueCents = 0, -5
	invalid(t, r.Validate(), "declared value")
}

func TestRejectsParcelsWithoutAPositiveWeightOrWithNegativeSides(t *testing.T) {
	for _, kg := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		invalid(t, bg.Parcel{WeightKg: kg}.Validate(), "weight")
	}
	invalid(t, bg.Parcel{WeightKg: 1, WidthCm: 10, HeightCm: -1, LengthCm: 10}.Validate(), "greater than zero")
	if (bg.Parcel{WeightKg: 0.001}).Validate() != nil || (bg.Parcel{WeightKg: 1}).HasSize() {
		t.Fatal("light parcels without size are fine")
	}
}

func TestSumsWeightsWithoutFloatNoiseAndKnowsAboutCOD(t *testing.T) {
	r := request(bg.Parcel{WeightKg: 0.1}, bg.Parcel{WeightKg: 0.2}, bg.Parcel{WeightKg: 0.7})
	if r.TotalWeightKg() != 1.0 || r.HasCOD() || r.HasDeclaredValue() || r.CurrencyOrDefault() != "EUR" {
		t.Fatalf("got %v", r.TotalWeightKg())
	}
	r = request(bg.Parcel{WeightKg: 1.2}, bg.Parcel{WeightKg: 0.35})
	r.DeclaredValueCents = 100
	if r.TotalWeightKg() != 1.55 || !r.HasDeclaredValue() {
		t.Fatalf("got %v", r.TotalWeightKg())
	}
}

func TestKeepsLongTextsAndBulgarianCharacters(t *testing.T) {
	long := strings.Repeat("Дълго описание с кирилица ", 40)
	r := request(bg.Parcel{WeightKg: 1})
	r.Contents, r.Reference = long, "Поръчка №1"
	if r.ContentsOrDefault() != long || len([]rune(r.Contents)) != 1040 || r.Validate() != nil {
		t.Fatal("texts must stay as they are")
	}
}

func TestBuildsTheAddressLineInBulgarian(t *testing.T) {
	cases := map[string]bg.Address{
		"Център ул. Борисова 10 вх. А":                      {CityName: "Русе", Street: "ул. Борисова", StreetNo: "10", Entrance: "А", Quarter: "Център"},
		"Младост 1 бл. 12, вх. Б, ет. 3, ап. 45, звънец 45": {CityName: "София", Quarter: "Младост 1", Block: "12", Entrance: "Б", Floor: "3", Apartment: "45", Note: "звънец 45"},
		"Оборище ул. Шипка 6 вх. Б, ап. 7":                  {CityName: "София", Street: "ул. Шипка", StreetNo: "6", Entrance: "Б", Apartment: "7", Quarter: "Оборище"},
		"": {CityName: "София"},
	}
	for want, a := range cases {
		if got := a.Line(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if (bg.Address{CityName: "София"}).Details() != "" || (bg.Address{}).Country() != "BG" {
		t.Fatal("wrong defaults")
	}
}

func TestPickupRequestsNeedClockTimesAndAWindow(t *testing.T) {
	day := time.Date(2027, 1, 5, 23, 59, 0, 0, time.UTC)
	for _, w := range [][2]string{{"9:00", "17:00"}, {"09:00", "24:00"}, {"09:60", "17:00"}, {"noon", "17:00"}} {
		invalid(t, bg.PickupRequest{Date: day, ReadyFrom: w[0], ReadyUntil: w[1]}.Validate(), "09:30")
	}
	invalid(t, bg.PickupRequest{Date: day, ReadyFrom: "12:00", ReadyUntil: "12:00"}.Validate(), "end after")
	invalid(t, bg.PickupRequest{Date: day, Parcels: -1}.Validate(), "parcel")
	invalid(t, bg.PickupRequest{Date: day, WeightKg: -2}.Validate(), "weight")
	p := bg.PickupRequest{Date: day, ReadyFrom: "08:15", ReadyUntil: "18:45"}
	if p.FromTime() != "2027-01-05 08:15:00" || p.UntilTime() != "2027-01-05 18:45:00" || (bg.PickupRequest{Date: day}).From() != "09:00" {
		t.Fatalf("got %s %s", p.FromTime(), p.UntilTime())
	}
}

func TestLimitsCheckWeightAndSizeInAnyOrientation(t *testing.T) {
	l := bg.Limits{Destinations: []bg.Destination{bg.ToLocker}, MaxWeightKg: 20, MaxSizeCm: []int{36, 45, 60}}
	cases := map[bool][]bg.Parcel{
		true:  {{WeightKg: 20, WidthCm: 60, HeightCm: 36, LengthCm: 45}, {WeightKg: 1, WidthCm: 100}},
		false: {{WeightKg: 20.01}, {WeightKg: 1, WidthCm: 61, HeightCm: 10, LengthCm: 10}, {WeightKg: 1, WidthCm: 40, HeightCm: 40, LengthCm: 40}},
	}
	for want, parcels := range cases {
		for _, p := range parcels {
			if l.Fits(p) != want {
				t.Errorf("%+v: want %v", p, want)
			}
		}
	}
	if !l.Delivers(bg.ToLocker) || l.Delivers(bg.ToAddress) {
		t.Fatal("wrong destinations")
	}
	d := bg.DefaultLimits()
	if !d.Fits(bg.Parcel{WeightKg: 500, WidthCm: 300, HeightCm: 300, LengthCm: 300}) || len(d.Destinations) != 3 {
		t.Fatal("default limits have no limit")
	}
}

func TestLabelsKnowWhatTheyCoverAndWhetherTheyArePDF(t *testing.T) {
	one := bg.Label{TrackingNumber: "A1", Contents: []byte("%PDF-1.7")}
	many := bg.Label{TrackingNumber: "A1", Contents: []byte("%PDF"), TrackingNumbers: []string{"A1", "A2"}}
	if !testkit.Equal(one.Covers(), []string{"A1"}) || !testkit.Equal(many.Covers(), []string{"A1", "A2"}) || (bg.Label{Contents: []byte("<html>")}).IsPDF() {
		t.Fatal("wrong labels")
	}
}

func TestQuotesKeepTheBreakdownOptionalAndAddVATOnlyWithARate(t *testing.T) {
	if (bg.Quote{Total: bg.Money{Cents: 421}}).HasBreakdown() || !(bg.Quote{VAT: &bg.Money{Cents: 92}}).HasBreakdown() {
		t.Fatal("wrong breakdown")
	}
	rate := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		line bg.PriceLine
		want int64
		ok   bool
	}{
		{bg.PriceLine{Amount: bg.Money{Cents: 400}, VATPercent: rate(20)}, 480, true},
		{bg.PriceLine{Amount: bg.Money{Cents: 55}, VATPercent: rate(20)}, 66, true},
		{bg.PriceLine{Amount: bg.Money{Cents: 50}, VATPercent: rate(0)}, 50, true},
		{bg.PriceLine{Amount: bg.Money{Cents: 378}}, 0, false},
	} {
		if got, ok := c.line.WithVAT(); ok != c.ok || got.Cents != c.want {
			t.Errorf("%+v: got %v %v", c.line, got, ok)
		}
	}
}

func TestEveryStatusHasAFinalFlag(t *testing.T) {
	final := map[bg.TrackingStatus]bool{bg.StatusDelivered: true, bg.StatusReturned: true, bg.StatusCancelled: true}
	for _, s := range bg.AllStatuses() {
		if s.Final() != final[s] {
			t.Errorf("%s: final is %v", s, s.Final())
		}
	}
	if len(bg.AllStatuses()) != 10 || len(bg.AllCapabilities()) != 10 {
		t.Fatal("wrong enum sizes")
	}
}
