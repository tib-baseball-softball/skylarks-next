package club

import (
	"errors"
	"net/http"
	"slices"
	"strconv"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/base"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/user"
)

func GetUserCommunityService() func(event *core.RequestEvent) error {
	return func(event *core.RequestEvent) error {
		authUser := &base.User{}
		authUser.SetProxyRecord(event.Auth)

		userID := event.Request.PathValue("user")
		userRecord, err := event.App.FindRecordById(base.UserCollection, userID)
		if err != nil {
			return event.NotFoundError("invalid user provided", err)
		}
		userModel := &base.User{}
		userModel.SetProxyRecord(userRecord)

		requireUserAccess := user.RequireUserReadAccess(userModel.Record)
		if err := requireUserAccess.Func(event); err != nil {
			return event.ForbiddenError("no access", err)
		}

		var season int
		seasonParam := event.Request.PathValue("season")
		if seasonParam != "" {
			season, err = strconv.Atoi(seasonParam)
			if err != nil {
				event.App.Logger().Error("failed to parse season: %v", "error", err)
				return err
			}
		} else {
			return event.BadRequestError("season parameter is required", errors.New("season parameter is required"))
		}

		var readableClubs []base.Club
		clubRecords, err := event.App.FindRecordsByIds(base.ClubsCollection, userModel.Clubs())
		for _, clubRecord := range clubRecords {
			club := base.Club{}
			club.SetProxyRecord(clubRecord)
			if slices.Contains(club.Admins(), authUser.Id) || authUser.Id == userModel.Id {
				readableClubs = append(readableClubs, club)
			} else {
				event.App.Logger().Debug("user does not have access to club", "clubID", clubRecord.Id, "user", userModel.Id)
			}
		}

		serviceData, err := getCommunityServiceDataForUser(event.App, event.Auth.Id, *userModel, season, readableClubs)
		if err != nil {
			return event.InternalServerError("", err)
		}

		return event.JSON(http.StatusOK, serviceData)
	}
}

func HideCommunityServiceAdminFields(e *core.RecordEnrichEvent) error {
	if e.RequestInfo.Auth != nil && e.RequestInfo.Auth.Collection().Name == base.UserCollection {
		serviceEntry := &base.ServiceEntry{}
		serviceEntry.SetProxyRecord(e.Record)

		clubID := serviceEntry.Club()
		clubRecord, err := e.App.FindRecordById(base.ClubsCollection, clubID)
		if err != nil {
			e.App.Logger().Error("Failed to load club record", "clubID", clubID, "error", err, "file", "hook_community_service.go")
			return err
		}

		club := &base.Club{}
		club.SetProxyRecord(clubRecord)

		admins := club.Admins()
		if !slices.Contains(admins, e.RequestInfo.Auth.Id) {
			serviceEntry.HideAdminFields()
		}
	}

	return e.Next()
}
