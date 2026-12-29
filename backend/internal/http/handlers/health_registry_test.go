package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func registryAlertsAgainst(t *testing.T, handler http.HandlerFunc) []healthAlert {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return Handlers{harborURL: server.URL}.registryAlerts()
}

// A registry that requires a credential answers 401, and that is the healthy
// answer. Reading it as a failure would fire this alert permanently on every
// properly closed registry, and an alert that is always on gets turned off.
func TestAGuardedRegistryIsHealthy(t *testing.T) {
	for _, code := range []int{http.StatusOK, http.StatusUnauthorized} {
		alerts := registryAlertsAgainst(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
		})
		if len(alerts) != 0 {
			t.Errorf("HTTP %d should raise nothing, got %q", code, alerts[0].Summary)
		}
	}
}

// The state EMSE was in for five days: three Harbor containers had failed to
// come back after a reboot, so the port refused connections. No workspace could
// start, three nights of environment rebuilds failed at the push, and nothing
// told anybody - because no check looked at the registry.
func TestARegistryThatRefusesConnectionsIsCritical(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	address := server.URL
	server.Close() // nothing listens here now, which is the condition under test

	alerts := Handlers{harborURL: address}.registryAlerts()
	if len(alerts) != 1 {
		t.Fatalf("expected one alert, got %d", len(alerts))
	}
	if alerts[0].Severity != healthCritical {
		t.Errorf("a registry nothing can reach is an outage, got %v", alerts[0].Severity)
	}
	// The address is in the message: the first question is always whether the
	// registry is down or this platform is looking at the wrong one.
	if !strings.Contains(alerts[0].Detail, address) {
		t.Errorf("detail does not name the registry: %q", alerts[0].Detail)
	}
	if !strings.Contains(alerts[0].Detail, "can start") {
		t.Errorf("detail does not say what stops: %q", alerts[0].Detail)
	}
}

// Reachable and answering something else - a portal where the registry API
// should be, a path that moved. Worth saying, not worth calling an outage.
func TestAnEndpointThatIsNotARegistryIsAWarning(t *testing.T) {
	alerts := registryAlertsAgainst(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTeapot)
	})
	if len(alerts) != 1 || alerts[0].Severity != healthWarning {
		t.Fatalf("expected one warning, got %+v", alerts)
	}
}

func TestAnInstallationWithNoRegistryRaisesNothing(t *testing.T) {
	if alerts := (Handlers{harborURL: "  "}).registryAlerts(); len(alerts) != 0 {
		t.Fatalf("unmeasurable is not unhealthy, got %q", alerts[0].Summary)
	}
}
