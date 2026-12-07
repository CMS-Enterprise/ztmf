package router

import (
	"net/http"
	"time"

	"github.com/CMS-Enterprise/ztmf/backend/cmd/api/internal/auth"
	"github.com/CMS-Enterprise/ztmf/backend/cmd/api/internal/controller"
	"github.com/gorilla/mux"
	"golang.org/x/time/rate"
)

func Handler() http.Handler {
	var userIdPattern = "[a-zA-Z0-9]+-[a-zA-Z0-9]+-[a-zA-Z0-9]+-[a-zA-Z0-9]+-[a-zA-Z0-9]+"
	root := mux.NewRouter()

	// The pre-auth IdP lookup is the one unauthenticated route: the caller has
	// no session yet, so it cannot sit behind auth.Middleware. It is registered
	// before the authenticated subrouter so mux matches it first, and it is
	// wrapped in an in-process rate limiter as defense-in-depth (WAF on this
	// path is the authoritative limit).
	lookupLimiter := auth.NewRateLimiter(rate.Limit(5), 10, 10*time.Minute)
	root.Handle("/api/v1/auth/lookup", lookupLimiter.Middleware(http.HandlerFunc(controller.LookupIdP))).Methods("GET")

	// Logout is likewise unauthenticated: it must be able to clear a session
	// that is already expired or invalid, so it cannot sit behind auth.Middleware.
	// POST-only; it clears the app session cookie and the ALB OIDC session
	// cookies (LogoutHandler runs its own same-origin CSRF check).
	root.HandleFunc("/api/v1/auth/logout", auth.LogoutHandler).Methods("POST")

	// Post-OIDC login. The ALB authenticates /login* per IdP and forwards here
	// with the IdP token in the auth header; SessionHandler mints the app
	// session cookie. These live outside auth.Middleware because no app session
	// cookie exists yet - the ALB OIDC handshake is the gate for these paths.
	root.HandleFunc("/login", auth.SessionHandler).Methods("GET")
	root.PathPrefix("/login/").HandlerFunc(auth.SessionHandler).Methods("GET")

	// Every other route requires authentication. Registering them on a subrouter
	// keeps auth.Middleware off the public lookup route above.
	router := root.PathPrefix("/").Subrouter()
	router.Use(auth.Middleware)

	router.HandleFunc("/api/v1/datacalls", controller.ListDataCalls).Methods("GET")
	router.HandleFunc("/api/v1/datacalls", controller.SaveDataCall).Methods("POST")
	router.HandleFunc("/api/v1/datacalls/latest", controller.GetLatestDataCall).Methods("GET")
	router.HandleFunc("/api/v1/datacalls/{datacallid:[0-9]+}", controller.GetDataCallByID).Methods("GET")
	router.HandleFunc("/api/v1/datacalls/{datacallid:[0-9]+}", controller.SaveDataCall).Methods("PUT")
	router.HandleFunc("/api/v1/datacalls/{datacallid:[0-9]+}/questionnaire-version", controller.RepinDataCall).Methods("PUT")
	// records that a fisma system has completed the data call
	router.HandleFunc("/api/v1/datacalls/{datacallid:[0-9]+}/fismasystems/{fismasystemid:[0-9]+}", controller.SaveDataCallFismaSystem).Methods("PUT")
	// returns a list of fisma systems that have marked this data call as complete
	router.HandleFunc("/api/v1/datacalls/{datacallid:[0-9]+}/fismasystems", controller.ListDataCallFismaSystems).Methods("GET")

	router.HandleFunc("/api/v1/datacalls/{datacallid:[0-9]+}/export", controller.GetDatacallExport).Methods("GET")

	router.HandleFunc("/api/v1/fismasystems", controller.ListFismaSystems).Methods("GET")
	router.HandleFunc("/api/v1/fismasystems", controller.SaveFismaSystem).Methods("POST")
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}", controller.GetFismaSystem).Methods("GET")
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}", controller.SaveFismaSystem).Methods("PUT")
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}", controller.DeleteFismaSystem).Methods("DELETE")
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}/reactivate", controller.ReactivateFismaSystem).Methods("PUT")
	// target maturity is ISSO-writable (unlike the admin-only system PUT); see SaveFismaSystemTargetMaturity
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}/target-maturity", controller.SaveFismaSystemTargetMaturity).Methods("PUT")
	// returns a list of data calls that this fisma system has marked complete
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}/datacalls", controller.ListFismaSystemDataCalls).Methods("GET")

	// System Delegate self-service (#467): ISSO-reachable add/remove/renew, scoped
	// to the system in the path. Not behind the admin-only user write paths.
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}/delegates", controller.ListSystemDelegates).Methods("GET")
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}/delegates", controller.AddSystemDelegate).Methods("POST")
	// Existing delegates eligible to attach to this system (FE attach picker, #598).
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}/delegate-candidates", controller.ListDelegateCandidates).Methods("GET")
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}/delegates/{userid:"+userIdPattern+"}", controller.RemoveSystemDelegate).Methods("DELETE")
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}/delegates/{userid:"+userIdPattern+"}", controller.RenewSystemDelegate).Methods("PATCH")

	// TODO: deprecate this in favor of non-nested URIs
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}/questions", controller.ListFismaSystemQuestions).Methods("GET")
	router.HandleFunc("/api/v1/fismasystems/{fismasystemid:[0-9]+}/controls", controller.ListSystemControls).Methods("GET")
	// Per user: every user reaches decoder ring from ZTMF's one NAT address, so its per-IP limit cannot tell them apart.
	exportLimiter := auth.NewRateLimiter(rate.Every(6*time.Second), 10, 10*time.Minute)
	router.Handle("/api/v1/fismasystems/{fismasystemid:[0-9]+}/controls/export", exportLimiter.MiddlewareBy(auth.UserKey)(http.HandlerFunc(controller.ExportSystemControls))).Methods("GET")

	// The options are the 1-4 scoring scale every answer points at. Create is
	// nested so the owning function comes from the path; update is flat because
	// an option's function is a fact about the stored row, not the request
	// (ztmf-misc#398). No DELETE until the catalog is versioned - see
	// FunctionOption.Save.
	router.HandleFunc("/api/v1/functions/{functionid:[0-9]+}/options", controller.ListFunctionOptions).Methods("GET")
	router.HandleFunc("/api/v1/functions/{functionid:[0-9]+}/options", controller.SaveFunctionOption).Methods("POST")
	router.HandleFunc("/api/v1/functionoptions/{functionoptionid:[0-9]+}", controller.SaveFunctionOption).Methods("PUT")
	router.HandleFunc("/api/v1/functionoptions/{functionoptionid:[0-9]+}", controller.DeleteFunctionOption).Methods("DELETE")

	router.HandleFunc("/api/v1/opdivs", controller.ListOpDivs).Methods("GET")
	router.HandleFunc("/api/v1/opdivs", controller.SaveOpDiv).Methods("POST")
	router.HandleFunc("/api/v1/opdivs/{opdiv_id:[0-9]+}", controller.SaveOpDiv).Methods("PUT")
	// "Add System Delegate Role" per-OpDiv toggle (#467); Owner + HHS admin only.
	router.HandleFunc("/api/v1/opdivs/{opdiv_id:[0-9]+}/system-delegate-enabled", controller.SetOpDivSystemDelegateEnabled).Methods("PUT")

	router.HandleFunc("/api/v1/users", controller.ListUsers).Methods("GET")
	router.HandleFunc("/api/v1/users", controller.SaveUser).Methods("POST")
	router.HandleFunc("/api/v1/users/current", controller.GetCurrentUser).Methods("GET")
	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}", controller.GetUserByID).Methods("GET")
	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}", controller.SaveUser).Methods("PUT")
	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}", controller.DeleteUser).Methods("DELETE")
	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}/restore", controller.RestoreUser).Methods("PUT")

	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}/assignablefismasystems", controller.ListAssignableFismaSystems).Methods("GET")
	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}/assignedfismasystems", controller.ListUserFismaSystems).Methods("GET")
	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}/assignedfismasystems", controller.CreateUserFismaSystem).Methods("POST")
	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}/assignedfismasystems/{fismasystemid:[0-9]+}", controller.DeleteUserFismaSystem).Methods("DELETE")

	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}/assignedopdivs", controller.ListUserOpDivs).Methods("GET")
	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}/assignedopdivs", controller.CreateUserOpDiv).Methods("POST")
	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}/assignedopdivs/{opdiv_id:[0-9]+}", controller.DeleteUserOpDiv).Methods("DELETE")
	router.HandleFunc("/api/v1/users/{userid:"+userIdPattern+"}/opdivs", controller.SetUserOpDivs).Methods("PUT")

	router.HandleFunc("/api/v1/scores", controller.ListScores).Methods("GET")
	router.HandleFunc("/api/v1/scores/aggregate", controller.GetScoresAggregate).Methods("GET") // yes "aggregate" is a noun
	router.HandleFunc("/api/v1/scores/diff", controller.GetScoresDiff).Methods("GET")
	router.HandleFunc("/api/v1/scores/progress", controller.GetScoresProgress).Methods("GET")
	router.HandleFunc("/api/v1/scores", controller.SaveScore).Methods("POST")
	router.HandleFunc("/api/v1/scores/{scoreid:[0-9]+}", controller.SaveScore).Methods("PUT")
	router.HandleFunc("/api/v1/scores/{scoreid:[0-9]+}/confirm", controller.ConfirmScore).Methods("PUT")
	// Answer history and undo (ztmf-misc#391). Both sit behind the {scoreid}
	// pattern, so neither can shadow the literal-segment routes above - those
	// match a segment that is not [0-9]+.
	router.HandleFunc("/api/v1/scores/{scoreid:[0-9]+}/revisions", controller.ListScoreRevisions).Methods("GET")
	router.HandleFunc("/api/v1/scores/{scoreid:[0-9]+}/revisions/undo", controller.UndoScoreRevision).Methods("POST")

	router.HandleFunc("/api/v1/questions", controller.ListQuestions).Methods("GET")
	router.HandleFunc("/api/v1/questions/{questionid:[0-9]+}", controller.GetQuestionByID).Methods("GET")
	router.HandleFunc("/api/v1/questions", controller.SaveQuestion).Methods("POST")
	router.HandleFunc("/api/v1/questions/{questionid:[0-9]+}", controller.SaveQuestion).Methods("PUT")
	router.HandleFunc("/api/v1/questions/{questionid:[0-9]+}", controller.DeleteQuestion).Methods("DELETE")

	router.HandleFunc("/api/v1/functions", controller.ListFunctions).Methods("GET")
	router.HandleFunc("/api/v1/functions/{functionid:[0-9]+}", controller.GetFunctionByID).Methods("GET")
	router.HandleFunc("/api/v1/functions", controller.SaveFunction).Methods("POST")
	router.HandleFunc("/api/v1/functions/{functionid:[0-9]+}", controller.SaveFunction).Methods("PUT")
	router.HandleFunc("/api/v1/functions/{functionid:[0-9]+}", controller.DeleteFunction).Methods("DELETE")

	// Questionnaire version lifecycle (ztmf-misc#396).
	router.HandleFunc("/api/v1/questionnaire-versions", controller.ListQuestionnaireVersions).Methods("GET")
	router.HandleFunc("/api/v1/questionnaire-versions", controller.ForkQuestionnaireVersion).Methods("POST")
	router.HandleFunc("/api/v1/questionnaire-versions/{versionid:[0-9]+}", controller.GetQuestionnaireVersion).Methods("GET")
	router.HandleFunc("/api/v1/questionnaire-versions/{versionid:[0-9]+}", controller.DiscardQuestionnaireVersion).Methods("DELETE")
	router.HandleFunc("/api/v1/questionnaire-versions/{versionid:[0-9]+}/publish", controller.PublishQuestionnaireVersion).Methods("PUT")
	router.HandleFunc("/api/v1/questionnaire-versions/{versionid:[0-9]+}/archive", controller.ArchiveQuestionnaireVersion).Methods("PUT")

	router.HandleFunc("/api/v1/datacenterenvironments", controller.ListDataCenterEnvironments).Methods("GET")

	router.HandleFunc("/api/v1/systemattributes", controller.ListSystemAttributes).Methods("GET")

	router.HandleFunc("/api/v1/datacentermismatches", controller.ListDataCenterMismatches).Methods("GET")

	router.HandleFunc("/api/v1/events", controller.GetEvents).Methods("GET")
	// records that a user opened a questionnaire question (time-spent analytics)
	router.HandleFunc("/api/v1/events/view", controller.RecordQuestionView).Methods("POST")

	router.HandleFunc("/api/v1/systemenrichment/{fisma_uuid:[a-zA-Z0-9-]+}", controller.GetSystemEnrichment).Methods("GET")

	router.HandleFunc("/api/v1/insights", controller.ListSystemInsights).Methods("GET")

	// massemails resource only supports a single verb as there are no records to get list and details for, but the operation is non-idempotent
	router.HandleFunc("/api/v1/massemails", controller.SaveMassEmail).Methods("POST")

	return root
}
