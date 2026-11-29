package dp

import (
	"errors"
	"log/slog"
	"os"

	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/base"
)

var requiredEnvVars = []string{
	"POCKETBASE_URL",
	"APPLICATION_SECRET",
	"APPLICATION_CONTEXT",
	"BSM_API_URL",
	"VAPID_PUBLIC_KEY",
	"VAPID_PRIVATE_KEY",
	"VAPID_SUBSCRIBER",
}

func ValidateEnvironment(keys []string, skipOptional bool) error {
	for _, envVarKey := range keys {
		value, set := os.LookupEnv(envVarKey)
		if !set || value == "" {
			msg := "required environment variable not set"
			slog.Error(msg, "key", envVarKey, "value", value)
			return errors.New(msg)
		}
	}

	if skipOptional {
		return nil
	}

	if os.Getenv("TIME_ZONE") == "" {
		slog.Info("App was started without explicit time zone, using default", "default", base.DefaultTimezone)
	}

	return nil
}
