package team

import (
	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

type SimpleCount struct {
	Count int `json:"count" db:"count"`
}

func LoadCount(app core.App, teamID string, season string) (SimpleCount, error) {
	result := SimpleCount{}
	err := app.DB().
		Select("COUNT(events.id) AS count").
		From("events").
		Where(dbx.NewExp("bsm_id != 0")).
		AndWhere(dbx.NewExp("team = {:team}", dbx.Params{"team": teamID})).
		AndWhere(dbx.NewExp("strftime('%Y', events.starttime) = {:season}", dbx.Params{"season": season})).
		One(&result)

	if err != nil {
		return result, err
	}
	return result, nil
}

type JoinTeamPayload struct {
	UserID    string `json:"userID"`
	SignupKey string `json:"signupKey"`
}
