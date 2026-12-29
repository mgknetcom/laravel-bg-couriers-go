package laravel_test

import (
	"testing"

	bgcouriers "github.com/mgknetcom/laravel-bg-couriers-go/laravel"
	"go.laravel.com/httpclienttest"
)

func TestSyncLoadsEcontCitiesOfficesAndLockersIntoTheCache(t *testing.T) {
	app := newApp(t, bgcouriers.New(), credentials)
	fake := fakeEcontLists(t, app)

	app.Command("bg-couriers:sync econt").AssertSuccessful().AssertOutputContains("econt: 6 cities, 4 offices, 1 lockers")
	fake.AssertSentCount(2)

	courier, _ := bgcouriers.From(app.Context()).Courier("econt")
	_, _ = courier.Offices(app.Context(), "35")
	_, _ = courier.Cities(app.Context(), "Русе", 5)
	fake.AssertSentCount(2)
}

func TestSyncReloadsListsThatAreStillCached(t *testing.T) {
	app := newApp(t, bgcouriers.New(), credentials)
	fake := fakeEcontLists(t, app)
	courier, _ := bgcouriers.From(app.Context()).Courier("econt")

	_, _ = courier.Offices(app.Context(), "")
	fake.AssertSentCount(1)
	app.Command("bg-couriers:sync econt").AssertSuccessful()
	fake.AssertSentCount(3)
}

func TestSyncSkipsCouriersThatAreNotConfiguredWhenNoneIsNamed(t *testing.T) {
	app := newApp(t, bgcouriers.New(), map[string]string{"ECONT_USERNAME": "u", "ECONT_PASSWORD": "p"})
	fakeEcontLists(t, app)

	app.Command("bg-couriers:sync").AssertSuccessful().
		AssertOutputContains("econt: 6 cities, 4 offices, 1 lockers").
		AssertOutputContains("speedy: skipped, not configured").
		AssertOutputContains("evropat: skipped, not configured").
		AssertOutputMissing("fake")
}

func TestSyncFailsWhenTheCourierIsDown(t *testing.T) {
	app := newApp(t, bgcouriers.New(), credentials)
	fake := httpclienttest.New(app).PreventStrayRequests().Respond("demo.econt.com/*", httpclienttest.Status(503))

	app.Command("bg-couriers:sync econt").AssertFailed().AssertErrorOutputContains("[econt]")
	fake.AssertSentCount(3)
}

func TestSyncKeepsGoingAfterOneCourierFails(t *testing.T) {
	app := newApp(t, bgcouriers.New(), credentials)
	httpclienttest.New(app).PreventStrayRequests().
		Respond("demo.econt.com/*", httpclienttest.Status(503)).
		Respond("api.speedy.bg/*", fixture(t, "speedy/offices.json"))

	app.Command("bg-couriers:sync econt speedy").AssertFailed().
		AssertErrorOutputContains("[econt]").
		AssertOutputContains("speedy: 1 offices, 1 lockers")
}

func TestSyncFailsForACourierAskedByNameThatIsNotConfigured(t *testing.T) {
	app := newApp(t, bgcouriers.New(), nil)
	fake := httpclienttest.New(app).PreventStrayRequests()

	app.Command("bg-couriers:sync evropat").AssertFailed().AssertErrorOutputContains("api_key")
	fake.AssertNothingSent()
}

func TestSyncRejectsAnUnknownCourier(t *testing.T) {
	app := newApp(t, bgcouriers.New(), nil)

	app.Command("bg-couriers:sync pigeon").AssertFailed().AssertErrorOutputContains("pigeon")
}

func TestSyncFillsTheCacheSoLookupsNeedNoHTTPAfterwards(t *testing.T) {
	app := newApp(t, bgcouriers.New(), credentials)
	fake := httpclienttest.New(app).PreventStrayRequests().Respond("api.speedy.bg/*", fixture(t, "speedy/offices.json"))

	app.Command("bg-couriers:sync speedy").AssertSuccessful()
	sent := len(fake.Sent())
	courier, _ := bgcouriers.From(app.Context()).Courier("speedy")
	_, _ = courier.Offices(app.Context(), "")
	_, _ = courier.Lockers(app.Context(), "")
	fake.AssertSentCount(sent)
}
