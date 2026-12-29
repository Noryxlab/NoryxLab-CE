package handlers

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/auth"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/app"
	noryxruntime "github.com/Noryxlab/NoryxLab-CE/backend/internal/runtime"
)

func (h Handlers) ProxyApp(w http.ResponseWriter, r *http.Request) {
	// Three natures behind one proxy: an application with a face, a dashboard,
	// and an endpoint another system calls. They differ in what the platform
	// shows around them, not in how a request reaches them - so the routing is
	// the same and only the prefix changes.
	expectedKind := "app"
	forwardedPrefix := "/apps/"
	switch {
	case strings.HasPrefix(r.URL.Path, "/dashboards/"):
		expectedKind, forwardedPrefix = "dashboard", "/dashboards/"
	case strings.HasPrefix(r.URL.Path, "/apis/"):
		expectedKind, forwardedPrefix = "api", "/apis/"
	}

	slug := normalizeAppSlug(r.PathValue("slug"))
	if slug == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "slug is required"})
		return
	}
	record, found, err := h.appStore.GetBySlug(slug)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to read app"})
		return
	}
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "app not found"})
		return
	}
	if strings.TrimSpace(record.Kind) == "" {
		record.Kind = "app"
	}
	if record.Kind != expectedKind {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "resource not found"})
		return
	}
	identity, ok := h.requireAppAccess(w, r, record)
	if !ok {
		return
	}
	if r.Method == http.MethodGet && strings.TrimSpace(r.PathValue("path")) == "" {
		actorUserID, ok := h.userIDFromSessionOrBearerNoWrite(r)
		if !ok {
			actorUserID = "anonymous"
		}
		h.emitAudit(r, actorUserID, "app.view", record.Kind, record.ID, record.ProjectID, "success", "", map[string]any{
			"slug":       record.Slug,
			"accessMode": record.AccessMode,
		})
	}

	targetHost := strings.TrimSpace(record.ServiceName)
	if targetHost == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "app service is not configured"})
		return
	}
	if !strings.Contains(targetHost, ".") {
		namespace := strings.TrimSpace(h.workspaceNamespace)
		if namespace == "" {
			namespace = "default"
		}
		targetHost = targetHost + "." + namespace + ".svc.cluster.local"
	}
	target, _ := url.Parse("http://" + targetHost + ":" + strconv.Itoa(record.Port))
	proxy := httputil.NewSingleHostReverseProxy(target)
	originalDirector := proxy.Director
	proxy.Director = func(req *http.Request) {
		originalDirector(req)
		rest := strings.TrimSpace(r.PathValue("path"))
		targetPath := "/"
		if rest != "" {
			targetPath = "/" + strings.TrimPrefix(rest, "/")
		}
		req.URL.Path = targetPath
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Forwarded-Host", r.Host)
		req.Header.Set("X-Forwarded-Port", "443")
		req.Header.Set("X-Forwarded-Prefix", forwardedPrefix+record.Slug)
		req.Header.Set("X-Forwarded-For", r.RemoteAddr)
		// Who is browsing, for the app to tailor what it shows. Always set,
		// so a value the client put on its own request never reaches the app:
		// on a public app without a session these are simply empty.
		req.Header.Set("X-Noryx-User", identity.UserID())
		req.Header.Set("X-Noryx-User-Email", identity.Email)
		req.Header.Set("X-Noryx-User-Name", identity.Username)
		req.Host = r.Host
	}
	proxy.ErrorHandler = func(rw http.ResponseWriter, _ *http.Request, err error) {
		// An app that has not finished starting is not a broken app.
		//
		// The dependencies in requirements.txt are installed at every launch,
		// before anything listens, so for the first minute the proxy dialled a
		// closed port and reported it verbatim: "dial tcp 10.43.59.108:8501:
		// connect: connection refused". That reads like a platform fault, and
		// the only cure was to know to wait.
		if h.appIsStarting(record) {
			writeJSON(rw, http.StatusServiceUnavailable, map[string]string{
				"error":  "the application is still starting; its dependencies are being installed",
				"status": "starting",
			})
			return
		}
		writeJSON(rw, http.StatusBadGateway, map[string]string{"error": "app proxy failed: " + err.Error()})
	}
	proxy.ServeHTTP(w, r)
}

// requireAppAccess answers whether the caller may reach the app, and who the
// caller is: on a public app the identity is whatever session exists, possibly
// none.
func (h Handlers) requireAppAccess(w http.ResponseWriter, r *http.Request, record app.App) (auth.Identity, bool) {
	mode := strings.ToLower(strings.TrimSpace(record.AccessMode))
	if mode == "public" {
		identity, _ := h.identityFromSessionOrBearerNoWrite(r)
		return identity, true
	}
	identity, ok := h.identityFromSessionOrBearerNoWrite(r)
	if !ok {
		if shouldRedirectToInteractiveLogin(r) {
			redirectToInteractiveLogin(w, r)
			return auth.Identity{}, false
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "missing authenticated session"})
		return auth.Identity{}, false
	}
	// A project token reaches its own project's applications, and stops there.
	//
	// This is the credential another system holds, so it is checked before
	// anything that could widen it: it never becomes an administrator, and it
	// never inherits the rights of the person who created it. If the token
	// belongs to project A, an application of project B answers as if the token
	// were unknown.
	if project := strings.TrimSpace(identity.TokenProjectID); project != "" {
		if project == strings.TrimSpace(record.ProjectID) {
			return identity, true
		}
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "this token belongs to another project",
		})
		return auth.Identity{}, false
	}
	if h.isGlobalAdmin(identity) {
		return identity, true
	}
	// The effective owner, which is no longer necessarily the person who
	// launched it: an app transferred to an organization or to a service
	// account is reached by whoever that owner covers.
	if h.appOwnerCovers(record, identity) {
		return identity, true
	}
	switch mode {
	case "private":
		// Falls through to the refusal below rather than returning here: an
		// early return left the response untouched, so a refused private app
		// answered 200 with an empty body. A browser showed a blank page and a
		// client read it as success - the worst possible way to be denied.
	case "authenticated":
		// What the interface has been promising all along.
		//
		// "public" is labelled "any authenticated person" and grants access
		// without requiring a session at all: an operator who read the screen
		// and chose it opened an application to the whole internet, including
		// a prospect's prototype and the customer names in its sample data.
		// The label was wrong rather than the operator.
		//
		// The promise now has a mode that keeps it. Reaching this point means
		// an identity was resolved above - an unauthenticated caller was
		// already refused - so there is nothing left to check: being signed in
		// is the whole condition.
		return identity, true
	case "users":
		for _, userID := range record.AllowedUsers {
			if appIdentityMatches(identity, userID) {
				return identity, true
			}
		}
	case "organization":
		for _, organizationID := range record.AllowedOrganizations {
			if h.userBelongsToOrganization(identity.Subject, organizationID) || h.userBelongsToOrganization(identity.UserID(), organizationID) {
				return identity, true
			}
		}
	default:
		return identity, h.requireProjectRole(w, record.ProjectID, identity.UserID(), actionLaunch, "app access")
	}
	writeJSON(w, http.StatusForbidden, map[string]string{"error": "app access denied"})
	return auth.Identity{}, false
}

// appOwnerCovers reports whether this caller is somebody the app's owner
// covers.
//
// It used to compare the owner identifier against the caller's names and
// ignore OwnerType altogether. For an app handed to an organization that
// identifier is an organization id, which matches no person, so the line that
// promises "reached by whoever that owner covers" admitted nobody - and a
// caller whose username happened to equal an organization id would have been
// let in.
func (h Handlers) appOwnerCovers(record app.App, identity auth.Identity) bool {
	switch strings.ToLower(strings.TrimSpace(record.OwnerType)) {
	case "organization":
		return h.userBelongsToOrganization(identity.Subject, record.OwnerID) ||
			h.userBelongsToOrganization(identity.UserID(), record.OwnerID)
	case "team":
		for _, teamID := range h.callerTeamIDs(identity) {
			if strings.EqualFold(teamID, strings.TrimSpace(record.OwnerID)) {
				return true
			}
		}
		return false
	}
	return appIdentityMatches(identity, firstNonEmpty(record.OwnerID, record.OwnerUserID))
}

func appIdentityMatches(identity auth.Identity, expected string) bool {
	expected = strings.TrimSpace(expected)
	return expected != "" && (strings.EqualFold(identity.UserID(), expected) || strings.EqualFold(identity.Subject, expected) || identity.MatchesUsername(expected) || identity.MatchesEmail(expected))
}

func shouldRedirectToInteractiveLogin(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get(authHeader)) != "" {
		return false
	}
	accept := strings.ToLower(r.Header.Get("Accept"))
	if strings.Contains(accept, "application/json") {
		return false
	}
	return r.Method == http.MethodGet || r.Method == http.MethodHead
}

func redirectToInteractiveLogin(w http.ResponseWriter, r *http.Request) {
	target := safeLocalReturnTo(r.URL.RequestURI())
	if target == "" {
		target = "/"
	}
	http.Redirect(w, r, "/api/v1/auth/login?returnTo="+url.QueryEscape(target), http.StatusFound)
}

// appIsStarting reports whether the pod exists but is not serving yet, which
// is the difference between "wait a moment" and "this is broken".
func (h Handlers) appIsStarting(record app.App) bool {
	operator, ok := h.runtime.(noryxruntime.PodOperator)
	if !ok || strings.TrimSpace(record.PodName) == "" {
		return false
	}
	status, err := operator.GetPodStatus(record.PodName)
	if err != nil {
		return false
	}
	phase := strings.ToLower(strings.TrimSpace(status.Phase))
	return phase == "pending" || phase == "running"
}

// appIsServing reports whether the app's service has a ready endpoint behind
// it, which is the moment its logs stop being a live event.
func (h Handlers) appIsServing(record app.App) bool {
	readiness, ok := h.runtime.(noryxruntime.WorkspaceReadiness)
	if !ok || strings.TrimSpace(record.ServiceName) == "" {
		return false
	}
	ready, err := readiness.IsServiceReady(record.ServiceName)
	return err == nil && ready
}
