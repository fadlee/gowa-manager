package supervisor

import (
	"os"
	"strings"
	"time"
)

// stopGracePeriod is how long a process may take to exit after a polite stop
// request before it is killed. GOWA needs a moment to close its WhatsApp
// connections and SQLite session database cleanly.
const stopGracePeriod = 5 * time.Second

// managerOnlyEnv lists the manager's own credentials. They must never reach
// an instance process: instances run third-party code and can run commands.
var managerOnlyEnv = []string{"ADMIN_USERNAME", "ADMIN_PASSWORD", "ADMIN_LINK_SECRET"}

// inheritedEnvironment returns the manager's environment without its own
// credentials. An instance can still set these names in its own config.
func inheritedEnvironment() []string {
	base := os.Environ()
	kept := make([]string, 0, len(base))
	for _, entry := range base {
		name, _, _ := strings.Cut(entry, "=")
		if !isManagerOnlyEnv(name) {
			kept = append(kept, entry)
		}
	}
	return kept
}

func isManagerOnlyEnv(name string) bool {
	for _, secret := range managerOnlyEnv {
		if strings.EqualFold(name, secret) {
			return true
		}
	}
	return false
}
