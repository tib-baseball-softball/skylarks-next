package base

import (
	"fmt"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/tools/store"
	"github.com/getsentry/sentry-go"
)

type NotAuthorizedError struct {
	Message string
}

func (e *NotAuthorizedError) Error() string {
	return fmt.Sprintf("%s", e.Message)
}

type LogicError struct {
	Message string
}

var _ error = *new(LogicError)

func (e LogicError) Error() string {
	return e.Message
}

type ErrorContext struct {
	Key    string
	Values map[string]any
}

// LogErrorInternalExternal logs the error to the internal PocketBase logger
// and forwards it to the external error tracking system.
func LogErrorInternalExternal(app core.App, err error, context *ErrorContext, tags *map[string]string) {
	app.Logger().Error(err.Error(), "context", context, "tags", tags)

	if app.Store().Get(string(store.FlagSentryEnabled)) == true {
		ForwardErrorToExternalSystem(err, context, tags)
	}
}

// Forwards the error to the external error tracking system
// (Sentry-compatible, using self-hosted Bugsink instance).
func ForwardErrorToExternalSystem(err error, context *ErrorContext, tags *map[string]string) {
	sentry.ConfigureScope(func(scope *sentry.Scope) {
		if context != nil {
			scope.SetContext(context.Key, context.Values)
		}

		if tags != nil {
			scope.SetTags(*tags)
		}
		sentry.CaptureException(err)
	})
}
