package ical

import (
	"fmt"
	"slices"
	"strconv"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/base"
)

func getUserCalendarEvents(app core.App, user *base.User, teamID string) ([]*core.Record, error) {
	var events []*core.Record
	expressions := []dbx.Expression{}

	if teamID != "" {
		// filter by specific team
		if !slices.Contains(user.Teams(), teamID) {
			return events, &base.NotAuthorizedError{Message: "Attempting to filter by team not in user teams"}
		}
		expressions = append(expressions, dbx.NewExp("team = {:teamID}", dbx.Params{"teamID": teamID}))

		expressions = append(expressions,
			dbx.NewExp(
				"SELECT 1 FROM json_each(events.additional_teams) WHERE value = {:teamID}",
				dbx.Params{"teamID": teamID},
			),
		)
	} else {
		// filter by all user teams
		for i, userTeam := range user.Teams() {
			// get all events where this team is the primary team
			expressions = append(expressions,
				dbx.NewExp(
					fmt.Sprintf("team = {:team%d}", i),
					dbx.Params{fmt.Sprintf("team%d", i): userTeam}),
			)
			// get all events where this team is a secondary team
			expressions = append(expressions,
				dbx.NewExp(
					fmt.Sprintf("SELECT 1 FROM json_each(events.additional_teams) WHERE value = {:team%d}", i),
					dbx.Params{fmt.Sprintf("team%d", i): userTeam},
				),
			)
		}
		// also allow all club-wide events
		for i, userClub := range user.Clubs() {
			expressions = append(expressions,
				dbx.NewExp(
					fmt.Sprintf("club = {:club%d}", i),
					dbx.Params{fmt.Sprintf("club%d", i): userClub}),
			)
		}
	}

	// strftime() requires strings for correct comparisons
	prevYear := strconv.Itoa(time.Now().AddDate(-1, 0, 0).Year())

	err := app.RecordQuery(base.EventsCollection).
		AndWhere(dbx.Or(expressions...)).
		AndWhere(dbx.NewExp("strftime('%Y', starttime) >= {:prevYear}", dbx.Params{"prevYear": prevYear})).
		All(&events)

	return events, err
}
