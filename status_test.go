package bgcouriers_test

import (
	"fmt"
	"testing"

	bg "github.com/mgknetcom/laravel-bg-couriers-go"
	"github.com/mgknetcom/laravel-bg-couriers-go/boxnow"
	"github.com/mgknetcom/laravel-bg-couriers-go/sameday"
	"github.com/mgknetcom/laravel-bg-couriers-go/speedy"
)

// Every raw status each courier documents, mapped to the shared status. Econt is in its own
// package; Express One and Evropat read status names (internal/core).

func TestMapsEverySpeedyOperationCode(t *testing.T) {
	want := map[int]bg.TrackingStatus{148: bg.StatusCreated, 12: bg.StatusOutForDelivery, 134: bg.StatusAtOffice, 1134: bg.StatusAtOffice,
		-14: bg.StatusDelivered, 111: bg.StatusReturned, 123: bg.StatusReturned, 124: bg.StatusReturned, 121: bg.StatusCancelled,
		128: bg.StatusCancelled, 99999: bg.StatusUnknown}
	for _, code := range []int{1, 2, 11, 21, 38, 39, 115, 116, 152, 176, 217} {
		want[code] = bg.StatusInTransit
	}
	for _, code := range []int{44, 69, 136, 164, 169, 181, 190} {
		want[code] = bg.StatusFailedAttempt
	}
	for code, status := range want {
		if got := speedy.MapStatus(fmt.Sprint(code)); got != status {
			t.Errorf("%d: got %s, want %s", code, got, status)
		}
	}
	if speedy.MapStatus("") != bg.StatusUnknown {
		t.Error("an empty code is unknown")
	}
}

func TestMapsEveryBOXNOWParcelState(t *testing.T) {
	for raw, status := range map[string]bg.TrackingStatus{
		"new": bg.StatusCreated, "in-depot": bg.StatusInTransit, "in-transit": bg.StatusInTransit, "wait-for-load": bg.StatusInTransit,
		"accepted-to-locker": bg.StatusInTransit, "accepted-for-return": bg.StatusInTransit, "final-destination": bg.StatusAtOffice,
		"delivered": bg.StatusDelivered, "returned": bg.StatusReturned, "expired-return": bg.StatusReturned, "canceled": bg.StatusCancelled,
		"cancelled": bg.StatusCancelled, "cancelled-return": bg.StatusCancelled, "lost": bg.StatusUnknown, "": bg.StatusUnknown,
	} {
		if got := boxnow.MapStatus(raw); got != status {
			t.Errorf("%q: got %s, want %s", raw, got, status)
		}
	}
}

func TestMapsSamedayStatusesInBulgarianEnglishAndRomanian(t *testing.T) {
	for _, c := range []struct {
		status, label, state string
		want                 bg.TrackingStatus
	}{
		{"", "AWB created", "", bg.StatusCreated},
		{"Създадена товарителница", "", "", bg.StatusCreated},
		{"Пратката е в транзит", "", "", bg.StatusInTransit},
		{"", "Out for delivery", "", bg.StatusOutForDelivery},
		{"В доставка", "", "", bg.StatusOutForDelivery},
		{"În livrare", "", "", bg.StatusOutForDelivery},
		{"", "Ready for pickup", "easybox", bg.StatusAtOffice},
		{"", "Delivered", "", bg.StatusDelivered},
		{"Доставена", "", "", bg.StatusDelivered},
		{"Livrat", "", "", bg.StatusDelivered},
		{"", "Delivery failed", "", bg.StatusFailedAttempt},
		{"Неуспешна доставка", "", "", bg.StatusFailedAttempt},
		{"Отказана от получателя", "", "", bg.StatusRefused},
		{"", "Returned to sender", "", bg.StatusReturned},
		{"Върната към подателя", "", "", bg.StatusReturned},
		{"", "Cancelled", "", bg.StatusCancelled},
		{"Анулирана", "", "", bg.StatusCancelled},
		{"", "", "", bg.StatusUnknown},
	} {
		if got := sameday.MapStatus(c.status, c.label, c.state); got != c.want {
			t.Errorf("%+v: got %s", c, got)
		}
	}
}
