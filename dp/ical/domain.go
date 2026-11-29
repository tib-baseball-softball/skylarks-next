package ical

import (
	"fmt"
	"net/url"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/base"
	ics "github.com/arran4/golang-ical"
)

func createICalendarFromEventRecords(events []*core.Record, app core.App) (string, error) {
	cal := ics.NewCalendar()
	cal.SetMethod(ics.MethodRequest)

	errs := app.ExpandRecords(events, []string{"location"}, nil)
	if len(errs) > 0 {
		return "", fmt.Errorf("failed to expand: %v", errs)
	}

	for _, eventRecord := range events {
		event := &base.Event{}
		event.SetProxyRecord(eventRecord)

		calEvent := cal.AddEvent(eventRecord.Id)
		calEvent.SetCreatedTime(event.Created().Time())
		calEvent.SetDtStampTime(time.Now())
		calEvent.SetModifiedAt(event.Updated().Time())

		calEvent.SetStartAt(event.StartTime().Time())

		endTime := event.EndTime().Time()
		if endTime.IsZero() {
			// end time is not a required field in our database, but calendar events need one
			endTime = event.StartTime().Time().Add(2 * time.Hour)
		}
		calEvent.SetEndAt(endTime)

		calEvent.SetSummary(event.Title())
		calEvent.SetDescription(event.Desc())

		if app.Settings() != nil {
			url, err := url.Parse(app.Settings().Meta.AppURL)
			if err != nil {
				app.Logger().Warn("Failed to parse app URL while preparing event for calendar", "event", event)
			} else {
				url = url.JoinPath(base.RouteEventDetail(event.Id))
				calEvent.SetURL(url.String())
			}
		}

		locationRecord := event.ExpandedOne("location")
		if locationRecord != nil {
			location := &base.Location{}
			location.SetProxyRecord(locationRecord)

			calEvent.SetLocation(location.GetCalendarFormatted())
			calEvent.SetGeo(location.Latitude(), location.Longitude())
		}
	}

	return cal.Serialize(), nil
}
