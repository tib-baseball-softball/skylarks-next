package imports

import (
	"net/http"
	"slices"
	"strconv"

	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"git.berlinskylarks.de/tib-baseball/bsm-go"
)

// StartLeagueGroupsImport runs import cron for league groups exactly once for one specific club.
func StartLeagueGroupsImport(app core.App, client bsm.APIClient) func(event *core.RequestEvent) error {
	return func(event *core.RequestEvent) error {
		requireAuth := apis.RequireAuth()
		if err := requireAuth.Func(event); err != nil {
			return event.UnauthorizedError("no access", err)
		}

		clubID := event.Request.PathValue("club")
		club, err := app.FindFirstRecordByData("clubs", "id", clubID)
		if err != nil {
			return event.NotFoundError("Club with ID "+clubID+" not found", err)
		}

		clubAdmin := club.GetStringSlice("admins")
		if !slices.Contains(clubAdmin, event.Auth.Id) {
			return event.ForbiddenError("only club admins can start league imports", nil)
		}

		err = ImportLeagueGroups(app, client, &club.Id, nil)
		if err != nil {
			return event.InternalServerError("error importing league groups", err)
		}

		response := struct{ message string }{
			"import cron for club ID " + club.Id + " has been run successfully",
		}
		return event.JSON(http.StatusOK, response)
	}
}

// TriggerLeagueImport called on every league group listing if the result is empty and special query parameters `season`
// and `club` are sent, an import is automatically triggered.
func TriggerLeagueImport(app core.App, client bsm.APIClient, event *core.RecordsListRequestEvent) error {
	s := event.Request.URL.Query().Get("season")
	club := event.Request.URL.Query().Get("club")

	if len(event.Records) != 0 || s == "" || club == "" {
		return event.Next()
	}

	season, err := strconv.Atoi(s)
	if err != nil {
		return err
	}

	err = ImportLeagueGroups(app, client, &club, &season)
	if err != nil {
		return apis.NewInternalServerError("league import failed", err)
	}

	return event.Next()
}
