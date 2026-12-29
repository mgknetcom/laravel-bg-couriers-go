package laravel_test

import (
	"fmt"

	bgcouriers "github.com/mgknetcom/laravel-bg-couriers-go/laravel"
	framework "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// Register the package, then pick a courier by name in a handler, job or command.
func Example() {
	options := framework.Options{
		Packages: []framework.Package{bgcouriers.New(func(cfg *bgcouriers.Config) {
			cfg.Default = "speedy"
		})},
		Routes: framework.Routes{Web: func(route *routing.Router, _ *config.Config) {
			route.Get("/lockers", func(r *web.Request) *web.Response {
				courier, err := bgcouriers.From(r).Courier("boxnow")
				if err != nil {
					return web.Fail(err)
				}
				lockers, err := courier.Lockers(r, "София")
				if err != nil {
					return web.Fail(err)
				}

				return web.Text(fmt.Sprint(len(lockers), " lockers"))
			})
		}},
	}
	_ = options
}
