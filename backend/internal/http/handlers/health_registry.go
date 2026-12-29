package handlers

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Noryxlab/NoryxLab-CE/backend/internal/domain/health"
)

// The registry, which every other component depends on without saying so.
//
// Nothing in this platform starts without a pull and nothing is built without a
// push, so a registry that stops answering stops the whole installation - and
// stops it quietly. One installation ran five days that way: three Harbor
// containers had failed to restart after a reboot, workspaces would not start,
// three nights of environment rebuilds failed at the push, and not one alert
// was raised, because no check here looked at the registry at all. The platform
// was perfectly healthy and could do nothing.
//
// The other families watch what runs inside the cluster. The registry usually
// does not, which is exactly why it has to be named here rather than assumed.

// registryProbeTimeout bounds the probe. A registry that needs longer than this
// to answer its version endpoint is already failing the pulls that matter.
const registryProbeTimeout = 5 * time.Second

func (h Handlers) registryAlerts() []healthAlert {
	base := strings.TrimRight(strings.TrimSpace(h.harborURL), "/")
	if base == "" {
		// Unmeasurable is not unhealthy, as with storage: an installation that
		// names no registry is configured differently, not broken, and saying
		// "critical" about a reading that does not exist is how an operator
		// learns to ignore this alert.
		return nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), registryProbeTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v2/", nil)
	if err != nil {
		return nil
	}

	response, err := h.harborHTTPClient(registryProbeTimeout).Do(request)
	if err != nil {
		return []healthAlert{{
			Scope:    health.ScopePlatform,
			Severity: healthCritical,
			Source:   "registry",
			Summary:  "the registry does not answer",
			// The address, because the first question is always whether the
			// registry is down or this platform is looking at the wrong one.
			Detail: base + ": " + err.Error() +
				". No workspace, application or job can start, and no build can be published.",
			Action: "registry",
		}}
	}
	defer response.Body.Close()

	switch {
	// 401 is the correct answer from a registry that requires a credential:
	// the service is up and guarding itself. Treating it as a failure would
	// make this alert fire permanently on every properly closed registry.
	case response.StatusCode == http.StatusOK, response.StatusCode == http.StatusUnauthorized:
		return nil
	case response.StatusCode >= 500:
		return []healthAlert{{
			Scope:    health.ScopePlatform,
			Severity: healthCritical,
			Source:   "registry",
			Summary:  "the registry is answering with an error",
			Detail: base + " returned HTTP " + strconv.Itoa(response.StatusCode) +
				". Pulls and pushes will fail while it does.",
			Action: "registry",
		}}
	default:
		// Reachable and answering something else: a proxy in front of it, a
		// portal where the registry API should be, a path that moved. Worth
		// saying, not worth calling an outage.
		return []healthAlert{{
			Scope:    health.ScopePlatform,
			Severity: healthWarning,
			Source:   "registry",
			Summary:  "the registry answers, but not as a registry",
			Detail: base + "/v2/ returned HTTP " + strconv.Itoa(response.StatusCode) +
				", where a registry answers 200 or 401.",
			Action: "registry",
		}}
	}
}
