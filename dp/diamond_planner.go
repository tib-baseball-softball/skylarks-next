package dp

import (
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase"
	"ganigeorgiev.com/pocketbase/pocketbase/apis"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"ganigeorgiev.com/pocketbase/pocketbase/plugins/migratecmd"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/hook"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/osutils"
	"git.berlinskylarks.de/tib-baseball/bsm-go"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/base"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/club"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/event"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/ical"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/imports"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/push"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/team"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/tools/store"
	"git.berlinskylarks.de/tib-baseball/skylarks-diamond-planner/dp/user"
	"github.com/SherClockHolmes/webpush-go"
	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
	"github.com/spf13/cobra"
)

const (
	ContextDevelopment = "Development"
	ContextStaging     = "Staging"
	ContextProduction  = "Production"
)

// DiamondPlanner defines custom extensions to the Pocketbase app.
type DiamondPlanner interface {
	core.App
}

// BaseDiamondPlanner represents the main DiamondPlanner implementation.
type BaseDiamondPlanner struct {
	*pocketbase.PocketBase
}

func NewDiamondPlanner(client bsm.APIClient, pushService push.PushService) (*BaseDiamondPlanner, error) {
	dp := &BaseDiamondPlanner{
		PocketBase: pocketbase.New(),
	}

	err := ValidateEnvironment(requiredEnvVars, false)
	if err != nil {
		return dp, err
	}

	if osutils.IsProbablyGoRun() {
		slog.Info("App was started with `go run`, automigrations are active.")
	}

	migratecmd.MustRegister(dp, dp.RootCmd, migratecmd.Config{
		// enable auto creation of migration files when making collection changes in the Dashboard
		// (the isGoRun check is to enable it only during development)
		Automigrate: osutils.IsProbablyGoRun(),
	})

	BindDPHooks(dp, client, pushService)

	//------------------- Commands -------------------------//

	dp.RootCmd.AddCommand(&cobra.Command{
		Use: "import:games",
		Run: func(cmd *cobra.Command, args []string) {
			// app is a pointer here because commands only work after app.Start()
			gamesImportService := imports.GameImportService{App: *dp}
			gamesImportService.ImportGames()
		},
	})

	dp.RootCmd.AddCommand(&cobra.Command{
		Use: "import:leagues",
		Run: func(cmd *cobra.Command, args []string) {
			err := imports.ImportLeagueGroups(dp, client, nil, nil)
			if err != nil {
				log.Print("Error while running LeagueGroupImport: " + err.Error())
			}
		},
	})

	dp.RootCmd.AddCommand(&cobra.Command{
		Use: "push:generateVAPID",
		Run: func(cmd *cobra.Command, args []string) {
			privateKey, publicKey, err := webpush.GenerateVAPIDKeys()
			if err != nil {
				log.Print("Error while generating VAPID keys: " + err.Error())
			}
			fmt.Printf("Private key: %s\nPublic key: %s\n", privateKey, publicKey)
		},
	})

	return dp, nil
}

// BindDPHooks registers all app Pocketbase extensions:
//
// - serves UI from `pb_public`
// - registers event hooks fro Pocketbase internal operations
// - registers custom routes and middlewares
func BindDPHooks(app core.App, client bsm.APIClient, pushService push.PushService) {

	//------------------- Hooks -------------------------//

	app.OnRecordAuthRequest(base.UserCollection).BindFunc(func(e *core.RecordAuthRequestEvent) error {
		err := user.SetLastLogin(e.App, e.Record)
		if err != nil {
			app.Logger().Error(
				"Error upon setting auth record last login field",
				"error", err, "user", e.Record.Id,
			)
		}
		return e.Next()
	})

	app.OnRecordAuthWithOAuth2Request(base.UserCollection).BindFunc(user.OAuthUpdateUserData)

	app.OnRecordCreateRequest(base.UserCollection).BindFunc(user.ValidateSignupKey)

	app.OnRecordAfterCreateSuccess(base.UserCollection).BindFunc(func(e *core.RecordEvent) error {
		return user.NotifyAdminsUserCreation(e, pushService)
	})

	app.OnRecordEnrich(base.UserCollection).BindFunc(ical.AddUserICalLink)

	app.OnRecordUpdateExecute(base.UserCollection).BindFunc(user.SetDisplayName)

	app.OnRecordsListRequest(base.LeagueGroupsCollection).BindFunc(func(event *core.RecordsListRequestEvent) error {
		return imports.TriggerLeagueImport(event.App, client, event)
	})

	app.OnRecordCreateRequest(base.EventsCollection).BindFunc(event.ValidateEventTimes)

	app.OnRecordUpdateRequest(base.EventsCollection).BindFunc(event.ValidateEventTimes)

	app.OnRecordValidate(base.EventsCollection).BindFunc(event.ValidateEvent)

	app.OnRecordEnrich(base.EventsCollection).BindFunc(func(e *core.RecordEnrichEvent) error {
		return event.AddEventParticipationData(e.App, e)
	})

	app.OnRecordEnrich(base.EventSeriesCollection).BindFunc(event.AddSeriesState)

	app.OnRecordEnrich(base.ServiceEntryCollection).BindFunc(club.HideCommunityServiceAdminFields)

	app.OnRecordCreateRequest(base.EventSeriesCollection).BindFunc(func(e *core.RecordRequestEvent) error {
		return event.CreateOrUpdateEventsForSeries(e, event.CreateEventSeriesMode)
	})

	app.OnRecordUpdateRequest(base.EventSeriesCollection).BindFunc(func(e *core.RecordRequestEvent) error {
		return event.CreateOrUpdateEventsForSeries(e, event.UpdateEventSeriesMode)
	})

	app.OnRecordDelete(base.EventSeriesCollection).BindFunc(event.DeleteEventsForSeries)

	app.OnRecordEnrich(base.TeamsCollection).BindFunc(team.HideTeamSignupKey)

	//------------------- Hooks - Web Push -------------------------//

	app.OnRecordAfterCreateSuccess(base.AnnouncementsCollection).BindFunc(func(e *core.RecordEvent) error {
		return club.NotifyNewAnnouncement(e, pushService)
	})

	app.OnRecordAfterCreateSuccess(base.EventsCollection).BindFunc(func(e *core.RecordEvent) error {
		return event.NotifyNewEvent(e, pushService)
	})

	//------------------- Serve static dir -------------------------//

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		// serves static files from the provided public dir (if it exists)
		se.Router.GET("/{path...}", apis.Static(os.DirFS("./pb_public"), true))

		return se.Next()
	})

	//------------------- Middlewares -------------------------//

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		se.Router.Bind(&hook.Handler[*core.RequestEvent]{
			Id:       "block_noise",
			Func:     BlockKnownPaths,
			Priority: 100,
		})

		return se.Next()
	})

	//------------------- Custom Routes -------------------------//

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		se.Router.GET("/api/hello", func(e *core.RequestEvent) error {
			return e.String(http.StatusOK, "Hello ballplayers!")
		})
		return se.Next()
	})

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		se.Router.POST("/api/import/{club}/leagues", imports.StartLeagueGroupsImport(app, client))

		return se.Next()
	})

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		se.Router.GET("/api/stats/{user}",
			user.GetUserStats()).
			Bind(apis.RequireAuth())

		return se.Next()
	})

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		se.Router.GET("/api/communityservice/{user}/{season}",
			club.GetUserCommunityService()).
			Bind(apis.RequireAuth())

		return se.Next()
	})

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		icalGroup := se.Router.Group("/api/dp/ical")

		icalGroup.GET("/{user}/{hash}/calendar.ics", ical.GetUserCalendar(se.App))

		return se.Next()
	})

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		teamsGroup := se.Router.Group("/api/dp/teams")

		teamsGroup.Bind(apis.RequireAuth())
		individualTeamGroup := teamsGroup.Group("/{team}")

		individualTeamGroup.GET("/gamecount", team.GetGamesCount(app))
		individualTeamGroup.POST("/join", team.JoinTeam(app))

		return se.Next()
	})

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		clubAdminGroup := se.Router.Group("/api/clubs/{club}/admin")

		clubAdminGroup.Bind(club.RequireClubAdminAccess())
		clubAdminGroup.GET("/communityservice", club.GetClubCommunityService())
		clubAdminGroup.GET("/practices", club.HandleClubPractices())
		return se.Next()
	})

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		pushGroup := se.Router.Group("/api/webpush")
		pushGroup.Bind(apis.RequireAuth())

		pushGroup.POST("/{user}/notify-me", push.NotifyWithTestPushMessage(pushService, app))

		pushGroup.DELETE("/unsubscribe", push.DeleteSubscription(app))

		return se.Next()
	})

	//------------------- Cronjobs -------------------------//

	if os.Getenv("APPLICATION_CONTEXT") != "Development" {
		app.Cron().MustAdd("LeagueGroupImport", "0 * * * *", func() {
			err := imports.ImportLeagueGroups(app, client, nil, nil)
			if err != nil {
				app.Logger().Error("Error while running cronjob LeagueGroupImport: " + err.Error())
			}
		})

		app.Cron().MustAdd("GamesImport", "0 * * * *", func() {
			gamesImportService := imports.GameImportService{App: app}
			gamesImportService.ImportGames()
		})
	}
}

// SetupSentry performs required scaffolding for the Sentry SDK.
//
// If the key `SENTRY_DSN` is not found in the environment, setup is skipped.
//
// The resulting sentry state is written to the app store with key `FlagSentryEnabled`
func SetupSentry(app DiamondPlanner) {
	applicationContext := os.Getenv("APPLICATION_CONTEXT")
	isDevelopment := applicationContext == ContextDevelopment

	sentryDSN, dsnIsSet := os.LookupEnv("SENTRY_DSN")

	if !dsnIsSet {
		app.Logger().Info("Sentry DSN is not set, skipping Sentry init", "DSN", sentryDSN)
		return
	}

	err := sentry.Init(sentry.ClientOptions{
		Dsn:                  sentryDSN,
		Debug:                isDevelopment,
		SendDefaultPII:       false,
		DisableClientReports: true,
		Environment:          applicationContext,
		TracesSampleRate:     0.0,
	})
	if err != nil {
		log.Fatalf("sentry.Init: %s", err)
	}
	defer sentry.Flush(2 * time.Second)

	sentryMiddleware := sentryhttp.New(sentryhttp.Options{
		Repanic: true,
	})

	app.OnServe().BindFunc(func(se *core.ServeEvent) error {
		se.Router.BindFunc(apis.WrapStdMiddleware(sentryMiddleware.Handle))

		return se.Next()
	})
	app.Logger().Info("Sentry Middleware set up", "DSN", sentryDSN)
	app.Store().Set(string(store.FlagSentryEnabled), true)
}
