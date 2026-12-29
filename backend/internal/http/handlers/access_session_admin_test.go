package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/auth"
	"github.com/Noryxlab/NoryxLab-CE/backend/internal/iam/keycloak"
)

// A directory with one administrator in it, and nothing else.
func directoryNaming(t *testing.T, administrator string) *keycloak.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/protocol/openid-connect/token"):
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "t", "expires_in": 300})
		case strings.Contains(r.URL.Path, "/roles/"+globalAdminRole+"/users"):
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"username": administrator, "enabled": true},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)

	client, err := keycloak.New(keycloak.Config{
		BaseURL: server.URL, Realm: "noryx", AdminRealm: "master",
		AdminUsername: "admin", AdminPassword: "x",
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

// An administrator arriving by browser session is still an administrator.
//
// A session holds a token, a username and an expiry - no roles - so the identity
// built from one has an empty role set by construction. Every path that
// authenticates by session therefore saw an administrator as an ordinary user:
// the console worked, because the application attaches a bearer token whose
// claims carry the role, and the application proxy did not, because a browser
// sends a cookie. The owner of one installation never saw it - he matches the
// bootstrap account - while every other administrator was refused a private
// application with "app access denied".
func TestAnAdministratorIsOneThroughASessionToo(t *testing.T) {
	forgetAdministrators()
	t.Cleanup(forgetAdministrators)
	h := Handlers{keycloak: directoryNaming(t, "guy"), bootstrapAdminUser: "stef"}

	// The shape a session produces: a username, and not one claim.
	session := auth.Identity{Username: "guy", Roles: map[string]struct{}{}}
	if !h.defaultIsGlobalAdmin(session) {
		t.Fatal("an administrator named in the directory was refused through a session")
	}

	// The owner still passes without the directory being asked about him.
	if !h.defaultIsGlobalAdmin(auth.Identity{Username: "stef", Roles: map[string]struct{}{}}) {
		t.Error("the bootstrap account stopped being an administrator")
	}

	// And somebody the directory does not name is not promoted by this.
	if h.defaultIsGlobalAdmin(auth.Identity{Username: "amandine", Roles: map[string]struct{}{}}) {
		t.Error("an account the directory does not name was treated as an administrator")
	}
}

// A directory that will not answer must not promote anybody.
func TestAnUnreachableDirectoryPromotesNobody(t *testing.T) {
	forgetAdministrators()
	t.Cleanup(forgetAdministrators)
	h := Handlers{keycloak: nil, bootstrapAdminUser: "stef"}
	if h.defaultIsGlobalAdmin(auth.Identity{Username: "guy", Roles: map[string]struct{}{}}) {
		t.Fatal("no directory, and still an administrator")
	}
}
