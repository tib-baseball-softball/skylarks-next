package imports

import (
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	"git.berlinskylarks.de/tib-baseball/bsm-go"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/base"
	"github.com/spf13/cast"
)

type GameImportServiceApp interface {
	FindRecordsByFilter(
		collectionModelOrIdentifier any,
		filter string,
		sort string,
		limit int,
		offset int,
		params ...dbx.Params,
	) ([]*core.Record, error)
	FindFirstRecordByData(collectionModelOrIdentifier any, key string, value any) (*core.Record, error)
	Logger() *slog.Logger
	ExpandRecord(record *core.Record, expands []string, optFetchFunc core.ExpandFetchFunc) map[string]error
	FindCollectionByNameOrId(nameOrId string) (*core.Collection, error)
	Save(model core.Model) error
}

type GameImportService struct {
	App GameImportServiceApp
}

func (s GameImportService) Client() bsm.APIClient {
	return bsm.NewAPIClient()
}

func (s GameImportService) ImportGames() {
	teams, err := s.App.FindRecordsByFilter(base.TeamsCollection, "bsm_league_group != 0", "", 0, 0)
	if err != nil {
		s.App.Logger().Error("Error fetching existing team records: ", "error", err)
		return
	}

	processedTeams := 0
	processedMatches := 0
	currentYear := types.NowDateTime().Time().Year()
	var wg sync.WaitGroup

	for _, teamRecord := range teams {
		wg.Go(func() {
			team := &base.Team{}
			team.SetProxyRecord(teamRecord)

			errorContext := &base.ErrorContext{
				Key: "local",
				Values: map[string]any{
					"teamID": team.Id,
					"team":   team.Name(),
					"clubID": team.Club(),
				},
			}

			// only run this job for events of the current season (refreshing games for past years should rarely ever be relevant)
			leagueGroupRecord, err := s.App.FindFirstRecordByData(bsm.LeagueGroupsCollection, "bsm_id", team.BSMLeagueGroup())
			if err != nil {
				s.App.Logger().Error("Error fetching League Group record: ", "error", err)
				base.ForwardErrorToExternalSystem(err, errorContext, nil)
				return
			}
			leagueGroup := &base.LeagueGroup{}
			leagueGroup.SetProxyRecord(leagueGroupRecord)

			if leagueGroup.Season() != currentYear {
				return
			}

			expandField := "club"

			if errs := s.App.ExpandRecord(team.Record, []string{expandField}, nil); len(errs) > 0 {
				s.App.Logger().Error("failed to expand:", "errors", errs)
				return
			}
			clubRecord := team.ExpandedOne(expandField)
			if clubRecord == nil {
				s.App.Logger().Error("Could not load club data for API key")
				base.ForwardErrorToExternalSystem(err, errorContext, nil)
				return
			}
			club := &base.Club{}
			club.SetProxyRecord(clubRecord)

			searchString := club.BSMSearchString()
			if searchString == "" {
				searchString = club.Name()
			}
			searchString = strings.ToLower(searchString)
			searchString = strings.TrimSpace(searchString)

			matches, err := s.fetchMatchesForLeagueGroup(
				cast.ToString(team.BSMLeagueGroup()),
				club.BSMAPIKey(),
				searchString,
			)
			if err != nil {
				s.App.Logger().Error("Could not fetch Matches for leagueGroup", "error", err, "team", team)
				base.ForwardErrorToExternalSystem(err, errorContext, nil)
				return
			}

			s.createOrUpdateEvents(matches, team)

			processedTeams++
			processedMatches += len(matches)
		})
	}

	wg.Wait()
	s.App.Logger().Info("Game Import successfully imported new game events", "Number of teams processed", processedTeams, "Number of matches processed", processedMatches)
}

func (s GameImportService) fetchMatchesForLeagueGroup(league string, apiKey string, search string) ([]bsm.Match, error) {
	params := make(map[string]string)
	params[bsm.LeagueFilter] = league
	params[bsm.SearchFilter] = search
	// we cannot use compact here, since the field data is not included in the response

	url := s.Client().GetAPIURL("matches.json", params, apiKey)
	matches, _, err := bsm.FetchResource[[]bsm.Match](url.String())

	if err != nil {
		return nil, err
	}
	return matches, nil
}

func (s GameImportService) createOrUpdateEvents(matches []bsm.Match, team *base.Team) {
	for _, match := range matches {
		errorContext := &base.ErrorContext{
			Key: "local",
			Values: map[string]any{
				"match":       match.ID,
				"human_match": match.MatchID,
				"home":        match.HomeTeamName,
				"away":        match.AwayTeamName,
				"team":        team.Name(),
			},
		}

		record, foundErr := s.App.FindFirstRecordByData(base.EventsCollection, "bsm_id", match.ID)

		location, err := s.createOrUpdateField(team, match.Field)
		if err != nil {
			s.App.Logger().Error("Error creating or updating location: ", "error", err)
			base.ForwardErrorToExternalSystem(err, errorContext, nil)
		}

		// if not found, it throws an error, so create new record
		if foundErr != nil {
			collection, err := s.App.FindCollectionByNameOrId(base.EventsCollection)
			if err != nil {
				s.App.Logger().Error("Error fetching event collection: ", "error", err)
				base.ForwardErrorToExternalSystem(err, errorContext, nil)
				continue
			}

			record = core.NewRecord(collection)
		}
		if record == nil {
			s.App.Logger().Error("event record was unexpectedly nil: ", "error", err, "match", match)
			base.ForwardErrorToExternalSystem(err, errorContext, nil)
			continue
		}
		// no error - update existing record
		err = s.setEventRecordValues(record, match, team.Id, location)
		if err != nil {
			s.App.Logger().Error("Error setting event record: ", "error", err)
			base.ForwardErrorToExternalSystem(err, errorContext, nil)
			continue
		}

		s.App.Logger().Debug("Record data immediately before persist call", "record", record)
		if err := s.App.Save(record); err != nil {
			s.App.Logger().Error("Persisting event record failed", "error", err, "record", record, "teamID", team.Id, "match", match)
			base.ForwardErrorToExternalSystem(err, errorContext, nil)
			continue
		}
	}
}

func (s GameImportService) setEventRecordValues(record *core.Record, match bsm.Match, teamID string, location *base.Location) (err error) {
	starttime, err := types.ParseDateTime(match.Time)
	if err != nil {
		return err
	}
	endtime := starttime.Time().Add(time.Hour * 3)
	endDateTime, err := types.ParseDateTime(endtime)
	if err != nil {
		return err
	}

	s.App.Logger().Debug("Current Date Values", "starttime", starttime, "endtime", endtime)

	matchJSON, err := json.Marshal(match)
	if err != nil {
		return err
	}

	event := &base.Event{}
	event.SetProxyRecord(record)

	event.SetTitle(match.AwayTeamName + " @ " + match.HomeTeamName)
	event.SetBSMID(match.ID)
	event.SetStartTime(starttime)
	event.SetEndTime(endDateTime)
	event.SetType(base.EventTypeGame)
	event.SetTeam(teamID)
	event.SetMatchJSON(string(matchJSON))
	event.SetLocation(location.Id)

	s.App.Logger().Debug("Record populated with fields", "record", record)

	return nil
}

// createOrUpdateField Adds field/location to the database that can then be set to new events as well as selected for
// manually created events in the frontend.
func (s GameImportService) createOrUpdateField(team *base.Team, field bsm.Field) (*base.Location, error) {
	record, err := s.App.FindFirstRecordByData(base.LocationCollection, "bsm_id", field.BSMID)

	if err != nil {
		collection, err := s.App.FindCollectionByNameOrId(base.LocationCollection)
		if err != nil {
			s.App.Logger().Error("Error fetching location collection: ", "error", err)
			return nil, err
		}

		if collection != nil {
			record = core.NewRecord(collection)
		} else {
			return nil, errors.New("cannot create new record, collection is nil")
		}
	}
	location := &base.Location{}
	location.SetProxyRecord(record)

	location.SetBSMID(field.BSMID)
	location.SetName(field.Name)
	location.SetDescription(field.Description)
	location.SetAddressAddon(field.AddressAddon)
	location.SetCity(field.City)
	location.SetStreet(field.Street)
	location.SetPostalCode(field.PostalCode)
	location.SetCountry(field.Country)
	location.SetLatitude(field.Latitude)
	location.SetLongitude(field.Longitude)
	location.SetSpectatorTotal(field.SpectatorTotal)
	location.SetSpectatorSeats(field.SpectatorSeats)
	location.SetOtherInformation(field.OtherInformation)
	location.SetGroundRules(field.Groundrules)
	location.SetHumanCountry(field.HumanCountry)
	location.SetPhotoURL(field.PhotoURL)

	location.SetClub(team.Club())

	if err := s.App.Save(location); err != nil {
		s.App.Logger().Error("Persisting location failed", "error", err, "location", location)
		return nil, err
	}
	return location, nil
}
