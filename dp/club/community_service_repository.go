package club

import (
	"fmt"
	"log/slog"
	"slices"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/base"
)

type UserServiceApp interface {
	FindRecordsByFilter(collectionModelOrIdentifier any, filter string, sort string, limit int, offset int, params ...dbx.Params) ([]*core.Record, error)
	Logger() *slog.Logger
	ExpandRecords(records []*core.Record, expands []string, optFetchFunc core.ExpandFetchFunc) map[string]error
}

type ClubCommunityServiceRow struct {
	ID           string `db:"id" json:"id"`
	Email        string `db:"email" json:"email"`
	Name         string `db:"name" json:"name"`
	Target       *int   `db:"target" json:"target"`
	TotalMinutes int    `db:"total_minutes" json:"total_minutes"`
	TargetMet    bool   `db:"target_met" json:"target_met"`
}

func getCommunityServiceDataForClub(app core.App, clubID string, season string) ([]ClubCommunityServiceRow, error) {
	var result []ClubCommunityServiceRow

	seasonParam := dbx.Params{"season": season}
	clubParams := dbx.Params{"clubID": clubID}
	query := app.DB().
		Select(
			"users.id",
			"users.email",
			"concat(users.first_name, ' ', users.last_name) AS name",
			"clubs.service_requirement AS target",
			"COALESCE(SUM(serviceentries.minutes), 0) AS total_minutes",
			"CASE WHEN SUM(serviceentries.minutes) >= clubs.service_requirement THEN 1 ELSE 0 END AS target_met",
		).
		From(base.UserCollection).
		LeftJoin(base.ServiceEntryCollection, dbx.NewExp(
			"users.id = serviceentries.member AND strftime('%Y', serviceentries.service_date) = {:season} AND serviceentries.club = {:clubID}",
			seasonParam, clubParams,
		)).
		LeftJoin(base.ClubsCollection, dbx.NewExp("clubs.id = {:clubID}", clubParams)).
		AndWhere(dbx.NewExp("strftime('%Y', users.created) <= {:season}", seasonParam)).
		AndWhere(dbx.Exists(dbx.NewExp("SELECT 1 FROM json_each(users.club) WHERE value = {:clubID}", dbx.Params{"clubID": clubID}))).
		GroupBy("users.id", "users.email", "clubs.service_requirement")

	err := query.All(&result)
	if err != nil {
		return nil, err
	}
	return result, nil
}

type UserCommunityServiceItem struct {
	Club           base.Club           `json:"club"`
	CurrentMinutes int            `json:"current_minutes"`
	Entries        []base.ServiceEntry `json:"entries"`
}

type UserCommunityServiceData struct {
	User   base.User                       `json:"user"`
	Season int                        `json:"season"`
	Items  []UserCommunityServiceItem `json:"items"`
}

func getCommunityServiceDataForUser(app UserServiceApp, authID string, user base.User, season int, clubs []base.Club) (UserCommunityServiceData, error) {
	serviceData := UserCommunityServiceData{
		User:   user,
		Season: season,
	}

	start, end, err := base.GetYearStartAndEnd(season)
	if err != nil {
		return serviceData, err
	}

	for _, club := range clubs {
		item := UserCommunityServiceItem{
			Club:           club,
			CurrentMinutes: 0,
		}
		records, err := app.FindRecordsByFilter(
			base.ServiceEntryCollection,
			"club = {:clubID} && member = {:userID} && service_date >= {:start} && service_date <= {:end}",
			"-service_date",
			0,
			0,
			dbx.Params{
				"clubID": club.Id,
				"userID": user.Id,
				"start":  start,
				"end":    end},
		)
		if err != nil {
			app.Logger().Error("Failed to load service entries", "clubID", club.Id, "error", err)
			return serviceData, err
		}
		errs := app.ExpandRecords(records, []string{"club"}, nil)
		if len(errs) > 0 {
			return serviceData, fmt.Errorf("failed to expand: %v", errs)
		}

		item.Entries = make([]base.ServiceEntry, len(records))
		for i, record := range records {
			entry := base.ServiceEntry{}
			entry.SetProxyRecord(record)
			if !slices.Contains(club.Admins(), authID) {
				entry.HideAdminFields()
			}
			item.CurrentMinutes += entry.Minutes()
			item.Entries[i] = entry
		}
		serviceData.Items = append(serviceData.Items, item)
	}

	return serviceData, nil
}
