package tunservice

import "time"

const (
	// coreStartupTimeout bounds one core start attempt, including the wintun
	// adapter creation that can legitimately take ten seconds on a dirty
	// machine.
	coreStartupTimeout = 25 * time.Second
	// coreGracePeriod is how long a stopping core may take to remove its
	// routes and adapter before the job object terminates it.
	coreGracePeriod = 6 * time.Second
	// coreLogLimit bounds the service-side core log. It is rotated, not
	// truncated, so the previous crash stays readable.
	coreLogLimit = 8 << 20
	// readinessPoll is the adapter probe interval while starting.
	readinessPoll = 100 * time.Millisecond
	// maxStartBudget bounds all attempts together. The host abandons an apply
	// after ~60 s, so retrying past this only turns a failure into a client
	// timeout.
	maxStartBudget = 50 * time.Second
	// resumeNetworkWait is how long a resume recovery waits for a physical
	// default route to come back before giving up. Wi-Fi reconnects within
	// seconds; the long tail covers a dock/Ethernet handoff.
	resumeNetworkWait = 5 * time.Minute
	// resumeNetworkPoll is the route-table probe interval during that wait.
	resumeNetworkPoll = 2 * time.Second
	// resumeSettleDelay lets DHCP and DNS settle before the core is restarted.
	resumeSettleDelay = 2 * time.Second
	// resumeRestartCooldown keeps two power notifications for the same wake
	// from restarting the tunnel twice.
	resumeRestartCooldown = 30 * time.Second

	// healthInitialDelay lets a freshly started core settle before its first
	// egress probe. The first seconds after start are dominated by adapter and
	// route setup, and probing then would report a failure that is not one.
	healthInitialDelay = 30 * time.Second
	// healthInterval is the steady-state probe period. A failure has to repeat
	// healthFailureThreshold times, so detection takes about a minute.
	healthInterval = 20 * time.Second
	// healthFailureThreshold rejects transient packet loss. Restarting on a
	// single failed probe would tear down a working tunnel for one dropped
	// packet.
	healthFailureThreshold = 3
	// healthRestartCooldown bounds restarts when the probe keeps failing: one
	// attempt per window, not one per probe.
	healthRestartCooldown = 2 * time.Minute
	// healthProbeTimeout bounds one probe of the core's direct outbound.
	healthProbeTimeout = 8 * time.Second
	// healthDelayTimeout is what the core is told to allow for the HTTP
	// request it performs on our behalf.
	healthDelayTimeout = 4 * time.Second
	// physicalProbeTimeout bounds one dial from the physical adapter. It is
	// the discriminator between "the tunnel is broken" and "the network is
	// down"; a slow answer is a down network.
	physicalProbeTimeout = 3 * time.Second
)

// healthTargets are probed in order through the core's direct outbound.
//
// The first two are IP literals on purpose: during the incident DNS itself
// failed, so a hostname target would have been indistinguishable from a
// broken resolver. The last one requires DNS and therefore also catches a
// tunnel whose egress works but whose resolver does not.
var healthTargets = []string{
	"http://223.5.5.5/",
	"http://119.29.29.29/",
	"http://www.baidu.com/",
}

// proxyHealthTargets are probed through the node's own outbound.
//
// The direct list is deliberately mainland-only: those are what a Chinese
// direct path must reach. A node may be located anywhere and may not be
// allowed to reach mainland addresses at all, so the proxy probe uses targets
// that every node is expected to reach and that answer with a real status.
var proxyHealthTargets = []string{
	"https://www.gstatic.com/generate_204",
	"https://www.cloudflare.com/cdn-cgi/trace",
}
