package event

import (
	"container/list"
	"fmt"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/base"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/tools/security"
)

type EventSeriesMode string

const (
	CreateEventSeriesMode EventSeriesMode = "create"
	UpdateEventSeriesMode EventSeriesMode = "update"
)

type EventSeriesAction string

const (
	CreateEventsAction       EventSeriesAction = "create"
	UpdateFutureEventsAction EventSeriesAction = "update-future"
	UpdateAllEventsAction    EventSeriesAction = "update-all"
)

// CreateOrUpdateEventsForSeries is the main entry point for event series logic.
// Triggered on all Create and Update requests (regular API endpoints)
func CreateOrUpdateEventsForSeries(e *core.RecordRequestEvent, mode EventSeriesMode) error {
	action := EventSeriesAction(e.Request.URL.Query().Get("action"))
	if action == "" {
		action = UpdateAllEventsAction
	}

	events, err := generateSeriesEvents(e.App, e.Record, mode, action)
	if err != nil {
		return err
	}

	err = e.App.RunInTransaction(func(txApp core.App) error {
		for _, record := range events {
			// validations are skipped: other events in the same series might not be persisted yet,
			// so relation validation fails
			if err := txApp.SaveNoValidate(record); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}

	return e.Next()
}

// DeleteEventsForSeries deletes all events associated with a given event series record.
func DeleteEventsForSeries(e *core.RecordEvent) error {
	eventSeries := &base.EventSeries{}
	eventSeries.SetProxyRecord(e.Record)

	eventsToBeDeleted, err := base.FindEventRecordsForSeries(e.App, eventSeries)
	if err != nil {
		return err
	}

	err = e.App.RunInTransaction(func(txApp core.App) error {
		for _, record := range eventsToBeDeleted {
			if err := txApp.Delete(record); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return e.Next()
}

// generateSeriesEvents contains the main logic to handle single events belonging to a series.
func generateSeriesEvents(app core.App, record *core.Record, mode EventSeriesMode, action EventSeriesAction) ([]*base.Event, error) {
	var events []*base.Event
	eventSeries := &base.EventSeries{}
	eventSeries.SetProxyRecord(record)

	location, err := base.LoadAppTimeZone()
	if err != nil {
		return nil, err
	}

	// reads timezone information to ensure that the later call to `AddDate()` accounts for daylight savings time traversal
	// both calls ignore error: underlying method can only error on string casting, not when using time.Time arguments
	startDateSeries, _ := types.ParseDateTime(eventSeries.SeriesStart().Time().In(location))
	endDateSeries, _ := types.ParseDateTime(eventSeries.SeriesEnd().Time().In(location))

	if startDateSeries.After(endDateSeries) {
		return nil, fmt.Errorf("series start date is after series end date")
	}

	eventCollection, err := app.FindCollectionByNameOrId(base.EventsCollection)
	if err != nil {
		return nil, err
	}

	errorContext := &base.ErrorContext{
		Key: "local",
		Values: map[string]any{
			"seriesID":   eventSeries.Id,
			"seriesName": eventSeries.Title(),
		},
	}

	existingEvents := []*base.Event{}

	if mode == UpdateEventSeriesMode {
		existingEvents, err = base.FindEventRecordsForSeries(app, eventSeries)
		if err != nil {
			base.LogErrorInternalExternal(app, err, errorContext, nil)
			return nil, err
		}
	}

	eventLinkedList, err := base.CreateEventSeriesLinkedListFromSlice(existingEvents)
	if err != nil {
		base.LogErrorInternalExternal(app, err, errorContext, nil)
		return nil, err
	}

	currentDate := startDateSeries
	today, _ := types.ParseDateTime(time.Now().In(location))

	switch mode {
	case CreateEventSeriesMode:
		eventLinkedList.Init()
		var currentElement *list.Element

		for currentDate.Before(endDateSeries) {
			eventStart := currentDate
			eventEnd := currentDate.Add(time.Duration(eventSeries.Duration()) * time.Minute)
			eventMeet := currentDate.Add(time.Duration(eventSeries.Meet()) * time.Minute * -1)

			event := &base.Event{}
			event.SetProxyRecord(core.NewRecord(eventCollection))

			setValuesForSeriesEvent(event, eventMeet, eventStart, eventEnd, eventSeries)

			if eventLinkedList.Len() == 0 {
				currentElement = eventLinkedList.PushFront(event)
			} else {
				currentElement = eventLinkedList.InsertAfter(event, currentElement)
			}

			currentDate = currentDate.AddDate(0, 0, eventSeries.Interval())
		}
	case UpdateEventSeriesMode:
		// available because the hook runs before record persistence
		existingSeries := &base.EventSeries{}
		err = base.FindRecordProxyByID(app, existingSeries, eventSeries.Id)
		if err != nil {
			return nil, fmt.Errorf("failed to find existing series: %w", err)
		}

		eventsToDelete := make(map[string]*base.Event)

		for element := eventLinkedList.Front(); element != nil; element = element.Next() {
			app.Logger().Debug("processing event", "element", element)

			// process the event for this loop
			event, ok := element.Value.(*base.Event)
			if !ok {
				// this really should not happen, but better be safe than sorry
				err = fmt.Errorf("data corrupted: event %v is not an Event pointer", element.Value)
				base.LogErrorInternalExternal(app, err, errorContext, nil)
				return nil, err
			}

			var eventStart types.DateTime
			if event.StartTime().IsZero() {
				// just created from the previous loop, new event
				eventStart = currentDate
			} else {
				// has an existing DB value
				timeDiff := currentDate.Sub(event.StartTime())
				eventStart = event.StartTime().Add(timeDiff)
			}
			eventEnd := eventStart.Add(time.Duration(eventSeries.Duration()) * time.Minute)
			eventMeet := currentDate.Add(time.Duration(eventSeries.Meet()) * time.Minute * -1)

			if eventStart.After(endDateSeries) {
				eventsToDelete[event.Id] = event
				deleting := eventLinkedList.Remove(element)
				app.Logger().Debug("deleting event", "event", deleting)
				app.Logger().Debug("end of update loop", "list length", eventLinkedList.Len())
				continue
			}

			if action == UpdateAllEventsAction || eventStart.After(today) {
				// only update future events if set
				setValuesForSeriesEvent(event, eventMeet, eventStart, eventEnd, eventSeries)
				element.Value = event
			}

			currentDate = currentDate.AddDate(0, 0, eventSeries.Interval())

			// series has been extended over the original end, append new event to handle in next loop
			if element.Next() == nil && currentDate.Before(endDateSeries) {
				app.Logger().Debug("appending new event to extend series", "currentDate", currentDate, "endDateSeries", endDateSeries)

				event := &base.Event{}
				event.SetProxyRecord(core.NewRecord(eventCollection))
				eventLinkedList.InsertAfter(event, element)
			}
			app.Logger().Debug("end of update loop", "list length", eventLinkedList.Len())
		}

		// Delete any leftover events that are no longer part of the updated series
		for _, staleEvent := range eventsToDelete {
			err := app.Delete(staleEvent)
			if err != nil {
				return nil, fmt.Errorf("failed to delete stale event: %w", err)
			}
		}
	}
	events, err = base.EventSeriesLinkedListToSlice(eventLinkedList)
	if err != nil {
		base.LogErrorInternalExternal(app, err, errorContext, nil)
	}
	eventLinkedList = nil // explicit pointer reset after use

	return events, nil
}

func setValuesForSeriesEvent(
	event *base.Event,
	eventMeet types.DateTime,
	eventStart types.DateTime,
	eventEnd types.DateTime,
	eventSeries *base.EventSeries,
) {
	if event.Id == "" {
		event.Id = security.CreatePocketBaseIDString()
	}
	if eventSeries.Id == "" {
		eventSeries.Id = security.CreatePocketBaseIDString()
	}
	event.SetMeetingTime(eventMeet)
	event.SetStartTime(eventStart)
	event.SetEndTime(eventEnd)
	event.SetTitle(eventSeries.Title())
	event.SetTeam(eventSeries.Team())
	event.SetAdditionalTeams(eventSeries.AdditionalTeams())
	event.SetDesc(eventSeries.Desc())
	event.SetLocation(eventSeries.Location())
	event.SetSeries(eventSeries.Id)
	event.SetType(base.EventTypePractice)

}

// AddSeriesState is a hook that sets the state of the event series based on the current date
func AddSeriesState(e *core.RecordEnrichEvent) error {
	addSeriesState(e.Record)

	return e.Next()
}

// addSeriesState sets the state of the event series based on the current date
func addSeriesState(record *core.Record) {
	record.WithCustomData(true)
	eventSeries := &base.EventSeries{}
	eventSeries.SetProxyRecord(record)

	eventSeries.SetState(eventSeries.DetermineState())
}
