package handlers

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/session"
)

const sessionTTL = 8 * time.Hour

// DirectLogin sends somebody who reached a proxied address without a session
// to the console, which signs them in and then brings them back.
//
// It used to serve a small page of its own that drove the OIDC flow itself.
// That page opened with `<script src="/vendor/keycloak.js">`, and no such
// file has ever existed - not in the repository, not in the image. The SPA
// fallback answered it with the application shell: HTML, HTTP 200. The
// browser got a document where it expected a script, the global was never
// defined, and the page showed its own catch clause:
//
//	Erreur de connexion: Keycloak is not defined
//
// It stayed invisible because this is the only entry point that is reached
// without going through the console first; everybody who signs in at the root
// gets the SPA, which carries keycloak-js in its own bundle and opens the
// session cookie itself. Reported on 2026-11-30 by somebody following a
// direct link to a published application.
//
// So the flow is handed to the one implementation that works. The console
// authenticates, creates the session cookie the proxy needs, and only then
// jumps to the address asked for - see frontend/src/lib/return-to.ts.
func (h Handlers) DirectLogin(w http.ResponseWriter, r *http.Request) {
	returnTo := safeLocalReturnTo(r.URL.Query().Get("returnTo"))
	if returnTo == "" || returnTo == "/" {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	http.Redirect(w, r, "/?returnTo="+url.QueryEscape(returnTo), http.StatusFound)
}

func (h Handlers) CreateWebSession(w http.ResponseWriter, r *http.Request) {
	identity, ok := h.requireIdentity(w, r)
	if !ok {
		return
	}

	if h.sessionStore == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "session store is not configured"})
		return
	}

	token := shortID() + shortID() + shortID()
	userID := identity.UserID()
	if userID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid authenticated identity"})
		return
	}

	expiresAt := time.Now().UTC().Add(sessionTTL)
	if err := h.sessionStore.Create(session.Session{
		Token:     token,
		Identity:  userID,
		ExpiresAt: expiresAt,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to create authenticated session"})
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		Expires:  expiresAt,
	})

	writeJSON(w, http.StatusCreated, map[string]any{
		"expiresAt": expiresAt,
	})
	h.emitAudit(r, userID, "auth.login", "session", sessionFingerprint(token), "", "success", "", map[string]any{
		"expiresAt": expiresAt,
	})
}

func (h Handlers) DeleteWebSession(w http.ResponseWriter, r *http.Request) {
	actorUserID, _ := h.userIDFromSessionOrBearerNoWrite(r)
	cookie, err := r.Cookie(sessionCookie)
	sessionToken := ""
	sessionIdentity := ""
	if err == nil && strings.TrimSpace(cookie.Value) != "" && h.sessionStore != nil {
		sessionToken = strings.TrimSpace(cookie.Value)
		if existing, ok, getErr := h.sessionStore.Get(sessionToken); getErr == nil && ok {
			sessionIdentity = strings.TrimSpace(existing.Identity)
		}
		_ = h.sessionStore.Delete(sessionToken)
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
	})

	w.WriteHeader(http.StatusNoContent)
	if actorUserID == "" {
		actorUserID = sessionIdentity
	}
	h.emitAudit(r, actorUserID, "auth.logout", "session", sessionFingerprint(sessionToken), "", "success", "", nil)
}

func safeLocalReturnTo(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") {
		return ""
	}
	// A leading slash alone does not prove a local path. Browsers read both
	// "//host" and "/\host" as protocol-relative URLs, so either one turns
	// this into an open redirect: sign in here, then get sent anywhere.
	// Only the first form was refused.
	if strings.HasPrefix(raw, "//") || strings.HasPrefix(raw, `/\`) {
		return ""
	}
	if strings.Contains(raw, "://") {
		return ""
	}
	if strings.HasPrefix(raw, "/auth") || strings.HasPrefix(raw, "/api/v1/auth/login") {
		return ""
	}
	return raw
}

// sessionFingerprint names a session in the journal without putting its key
// in it.
//
// The login and logout events recorded the session token itself as the
// resource identifier, and the session table looks a token up directly - so
// the audit journal held usable credentials. Anybody who could read the
// journal, export it to CSV or restore a backup of it could have replayed a
// session that had not yet expired. On the DC 178 of them were in there; all
// had expired by the time this was found, which is luck and not a design.
//
// A short digest keeps what the journal actually needs - pairing a logout
// with its login, counting sessions per person - and cannot be presented to
// anything.
func sessionFingerprint(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])[:12]
}
