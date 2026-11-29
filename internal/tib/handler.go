package tib

import (
	"os"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/base"
)

// BindTiBHooks registers TiB-specific handlers that are a superset of core Diamond Planner functionality.
func BindTiBHooks(app core.App) error {
	err := dp.ValidateEnvironment(RequiredEnvVars, true)
	if err != nil {
		return err
	}

	//------------------- Hooks -------------------------//

	app.OnRecordAfterCreateSuccess(base.UserCollection).BindFunc(func(e *core.RecordEvent) error {
		return SendUpdatedPlayerData(e, os.Getenv("PUBLIC_TYPO3_URL"))
	})

	app.OnRecordAfterUpdateSuccess(base.UserCollection).BindFunc(func(e *core.RecordEvent) error {
		return SendUpdatedPlayerData(e, os.Getenv("PUBLIC_TYPO3_URL"))
	})

	//------------------- Custom Routes -------------------------//

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		se.Router.POST("/webhooks/playerChange", HandlePlayerChangedMessage(app))
		return se.Next()
	})

	return nil
}
