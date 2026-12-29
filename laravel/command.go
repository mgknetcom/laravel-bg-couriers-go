package laravel

import (
	"context"
	"strings"

	framework "go.laravel.com"
	"go.laravel.com/console"
)

// syncCommand is bg-couriers:sync, as in the PHP package.
type syncCommand struct{}

func (*syncCommand) Name() string { return "bg-couriers:sync" }

func (*syncCommand) Description() string {
	return "Reload courier cities, offices and lockers into the cache"
}

func (*syncCommand) Arguments() []framework.Argument {
	return []framework.Argument{{Name: "driver", Description: "Couriers to sync (default: every configured one)", Many: true}}
}

func (*syncCommand) Run(ctx context.Context, c *console.Console) error {
	results, err := From(ctx).Sync(ctx, c.Args...)
	for _, result := range results {
		switch {
		case result.Err != nil:
			c.Error(result.Err.Error())
		case result.Skipped:
			c.Line(result.Courier + ": skipped, not configured")
		case len(result.Lists) == 0:
			c.Line(result.Courier + ": nothing to sync")
		default:
			parts := make([]string, 0, len(result.Lists))
			for _, list := range result.Lists {
				parts = append(parts, list.String())
			}
			c.Line(result.Courier + ": " + strings.Join(parts, ", "))
		}
	}
	if err != nil {
		return console.Exit(1)
	}

	return nil
}
