package tango

import (
	"errors"
	"fmt"
	"io"
	"net"

	"github.com/angvp/tango/internal/security"
)

// minSecretKeyBytes is the shortest SecretKey the production audit accepts.
const minSecretKeyBytes = 32

// productionAudit is what `tango check` verifies about a config whose
// Environment is "production". It reports lengths, never the key itself.
func productionAudit(config Config) []AppCheck {
	var checks []AppCheck
	switch n := config.SecretKey.Len(); {
	case n == 0:
		checks = append(checks, AppCheck{
			Description: "production: SecretKey",
			Err:         errors.New("SecretKey is not set (TANGO_SECRET_KEY), so cookies stay unsigned"),
			Level:       Warning,
		})
	case n < minSecretKeyBytes:
		checks = append(checks, AppCheck{
			Description: "production: SecretKey",
			Err:         fmt.Errorf("SecretKey is %d bytes, want at least %d", n, minSecretKeyBytes),
		})
	}
	if addrIsLoopback(config.Addr) {
		checks = append(checks, AppCheck{
			Description: "production: Addr",
			Err:         fmt.Errorf("Addr %q is a loopback address; fine behind a proxy on the same host, unreachable otherwise", config.Addr),
			Level:       Warning,
		})
	}
	return checks
}

func addrIsLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	return err == nil && security.IsLoopbackHost(host)
}

// printWarnings writes each Warning-level finding to w.
func printWarnings(w io.Writer, checks []AppCheck) {
	for _, check := range checks {
		if check.Err != nil && check.Level == Warning {
			fmt.Fprintf(w, "warning: %s: %v\n", check.Description, check.Err)
		}
	}
}
