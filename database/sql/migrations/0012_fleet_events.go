package migrations

import (
	"github.com/go-gormigrate/gormigrate/v2"

	"github.com/cloudbase/garm/internal/fleetevents"
)

func init() {
	Register(&gormigrate.Migration{
		ID:      "0012_fleet_events",
		Migrate: fleetevents.InitSchema,
	})
}
