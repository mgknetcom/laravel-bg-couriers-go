package core

import (
	"testing"
	"time"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
)

func TestMapsStatusNamesOfCouriersWithoutCodes(t *testing.T) {
	for text, want := range map[string]bg.TrackingStatus{
		"Създадена": bg.StatusCreated, "Регистрирана в системата": bg.StatusCreated, "Приета в склад": bg.StatusInTransit,
		"В доставка": bg.StatusOutForDelivery, "Out for delivery": bg.StatusOutForDelivery, "Пристигнала в офис": bg.StatusAtOffice,
		"Чака получаване в автомат": bg.StatusAtOffice, "Доставена": bg.StatusDelivered, "Delivered": bg.StatusDelivered,
		"Неуспешен опит за доставка": bg.StatusFailedAttempt, "Отказана от получател": bg.StatusRefused,
		"Върната на подател": bg.StatusReturned, "Анулирана": bg.StatusCancelled, "Отменена": bg.StatusCancelled, "": bg.StatusUnknown,
	} {
		if got := StatusFromText(text); got != want {
			t.Errorf("%q: got %s, want %s", text, got, want)
		}
	}
}

func TestEncodesFormsLikePHP(t *testing.T) {
	got := FormEncode(M{"b": true, "a": M{"x": 1, "y": []any{"p", "q"}}, "c": false, "d": 2.5, "e": nil})
	want := "a%5Bx%5D=1&a%5By%5D%5B0%5D=p&a%5By%5D%5B1%5D=q&b=1&c=0&d=2.5"
	if got != want {
		t.Fatalf("got %s", got)
	}
}

func TestParsesTheTimeFormatsOfTheCouriers(t *testing.T) {
	for text, want := range map[string]string{
		"2026-12-30T15:20:00+02:00": "2026-12-30T15:20:00+02:00",
		"2026-12-30 15:20:00":       "2026-12-30T15:20:00+02:00",
		"2026-12-30 15:20":          "2026-12-30T15:20:00+02:00",
		"2026-07-01T10:00:00Z":      "2026-07-01T10:00:00Z",
	} {
		if got := ParseTime(text, Sofia).Format(time.RFC3339); got != want {
			t.Errorf("%q: got %s, want %s", text, got, want)
		}
	}
	if !ParseTime("soon", Sofia).IsZero() || !ParseTime("", Sofia).IsZero() {
		t.Fatal("unreadable times are zero")
	}
	if got := Millis(1767100800000.0, Sofia); got.UTC().Format(time.RFC3339) != "2025-12-30T13:20:00Z" {
		t.Fatalf("got %s", got.UTC().Format(time.RFC3339))
	}
}

func TestRanksExactMatchesFirst(t *testing.T) {
	cities := []bg.City{{Name: "Сопот"}, {Name: "София", PostCode: "1000"}, {Name: "Нова София"}, {Name: "Созопол"}}
	got := SearchCities(cities, "софия", 10)
	if len(got) != 2 || got[0].Name != "София" || got[1].Name != "Нова София" {
		t.Fatalf("got %v", got)
	}
	if got := SearchCities(cities, "1000", 10); len(got) != 1 {
		t.Fatalf("got %v", got)
	}
	if got := SearchCities(cities, "со", 2); len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestMergesOptionsRecursively(t *testing.T) {
	got := Merge(M{"a": M{"x": 1, "y": 2}, "b": 1}, M{"a": M{"y": 3}, "c": 4})
	if got["b"] != 1 || got["c"] != 4 || got["a"].(M)["x"] != 1 || got["a"].(M)["y"] != 3 {
		t.Fatalf("got %v", got)
	}
}
