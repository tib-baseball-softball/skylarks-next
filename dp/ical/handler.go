package ical

import (
	"errors"
	"net/http"
	"os"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/security"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/base"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/tools/hash"
)

// GetUserCalendar is the main handler for ical logic.
// 
// It returns a response of type `text/calendar` with all current calendar events for a given user,
// optionally filtered by team.
func GetUserCalendar(app core.App) func(e *core.RequestEvent) error {
	return func(e *core.RequestEvent) error {
		user := &base.User{}
		err := base.FindRecordProxyByID(app, user, e.Request.PathValue("user"))
		if err != nil {
			return e.BadRequestError("No valid user given.", "")
		}

		appSecret := os.Getenv("APPLICATION_SECRET")
		givenHash := e.Request.PathValue("hash")
		calculatedHash := hash.GetSHA3Hash(user.Id + appSecret)

		if !security.Equal(calculatedHash, givenHash) {
			return e.BadRequestError("Invalid hash.", "")
		}

		teamQuery := e.Request.URL.Query().Get("team")

		events, err := getUserCalendarEvents(e.App, user, teamQuery)
		if err != nil {
			if _, ok := errors.AsType[*base.NotAuthorizedError](err); ok {
				return e.UnauthorizedError("", "")
			} else {
				app.Logger().Error("Failed to fetch events for ical", "err", err, "user", user.Id)
				return e.InternalServerError("Failed to fetch events.", "")
			}
		}

		calendar, err := createICalendarFromEventRecords(events, e.App)
		if err != nil {
			app.Logger().Error("Failed to create calendar", "err", err)
			return e.InternalServerError("Failed to create calendar.", "")
		}

		e.Response.Header().Set("Content-Disposition", "inline")
		e.Response.Header().Set("filename", "calendar.ics")
		return e.Blob(http.StatusOK, "text/calendar", []byte(calendar))
	}
}
