package main

import (
	"log"
	_ "time/tzdata"

	"git.berlinskylarks.de/tib-baseball/bsm-go"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/push"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/internal/tib"
	_ "git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/migrations"
	"github.com/subosito/gotenv"
)

// Loads environment.
//   - Locally: from .env file
//   - Production: already provided from container env
//
// Validation happens in the DiamondPlanner constructor.
func init() {
	_ = gotenv.Load()
}

func main() {
	client := bsm.NewAPIClient()
	pushService := push.NewPushService()

	app, err := dp.NewDiamondPlanner(client, pushService)
	if err != nil {
		log.Fatal("required DP environment variables not set, aborting startup.")
	}

	dp.SetupSentry(app)
	
	err = tib.BindTiBHooks(app)
	if err != nil {
		log.Fatal("required TiB environment variables not set, aborting startup.")
	}

	if err := app.Start(); err != nil {
		log.Fatal(err)
	}
}
