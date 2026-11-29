package user

import (
	"fmt"
	"net/http"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/base"
)

func GetUserStats() func(event *core.RequestEvent) error {
	return func(event *core.RequestEvent) error {
		userID := event.Request.PathValue("user")
		user, err := event.App.FindRecordById(base.UserCollection, userID)
		if err != nil {
			return event.NotFoundError("invalid user provided", err)
		}

		requireUserAccess := RequireUserReadAccess(user)
		if err := requireUserAccess.Func(event); err != nil {
			return event.ForbiddenError("no access", err)
		}

		statsItem, err := LoadUserStats(user, event)
		if err != nil {
			return event.InternalServerError("", err)
		}

		return event.JSON(http.StatusOK, statsItem)
	}
}

// SetLastLogin fills the corresponding field with the current time when a user logs in.
func SetLastLogin(app core.App, record *core.Record) (err error) {
	currentTime := time.Now()
	record.Set("last_login", currentTime)

	if err := app.Save(record); err != nil {
		app.Logger().Error("Persisting user last login time failed", "error", err)

		return err
	}

	return nil
}

// SetDisplayName sets the display name for the user if it is not already set.
//
// Default display name format: first name + first letter of last name + dot
func SetDisplayName(e *core.RecordEvent) error {
	user := &base.User{}
	user.SetProxyRecord(e.Record)

	if user.DisplayName() == "" {
		user.SetDisplayName(user.FirstName() + " " + fmt.Sprintf("%.*s", 1, user.LastName()) + ".")
	}

	return e.Next()
}
