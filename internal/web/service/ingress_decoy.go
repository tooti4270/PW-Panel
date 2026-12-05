package service

import (
	"fmt"
	"net"
	"net/http"
	"sync"

	"github.com/tooti4270/pw-panel/v3/internal/logger"
)

// Ingress decoy (§10, research §2d recommendation: decoy ONLY — v3's
// stored fallbacks cover managed routes, so the fork's managed-route
// layer is NOT ported).
//
// DecoyPort is the fixed loopback port of the default-route decoy.
// Fixed (not a setting) on purpose: rendered configs name it, so it
// must be one number everywhere. FallbackService.BuildFallbacksJSON
// appends a matcher-less fallback to 127.0.0.1:DecoyPort LAST whenever
// a master inbound has fallbacks but no operator-set catch-all —
// unmatched fallback traffic is answered by this plausible static page
// instead of a refusal or, worse, the panel's own login page (a
// fingerprint, not a website).
const DecoyPort = 18099

// DecoyDest is the fallback destination the render appends.
func DecoyDest() string { return fmt.Sprintf("127.0.0.1:%d", DecoyPort) }

// decoyPage is the whole website the decoy serves: a generic static
// page with no panel fingerprints — no product name, no version,
// nothing that ties it to this software (carried from the fork,
// frozen; the node agent serves the same page on nodes).
const decoyPage = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>Welcome</title>
<style>
body{font-family:system-ui,-apple-system,"Segoe UI",Roboto,sans-serif;margin:0;background:#f7f7f5;color:#333}
main{max-width:640px;margin:18vh auto 0;padding:0 24px;text-align:center}
h1{font-size:28px;font-weight:600}
p{line-height:1.6;color:#666}
</style>
</head>
<body>
<main>
<h1>Welcome</h1>
<p>This site is temporarily unavailable while we carry out scheduled maintenance. Please check back soon.</p>
</main>
</body>
</html>
`

// DecoyHandler serves the static decoy page for every request.
// Exported so the handler is unit-testable without opening the port.
func DecoyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Server", "nginx")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(decoyPage))
	})
}

var decoyOnce sync.Once

// StartDecoyListener starts the panel-local decoy on 127.0.0.1:DecoyPort
// (loopback ONLY — the page is a fallback dest, never a public site).
// Non-fatal and idempotent.
func StartDecoyListener() {
	decoyOnce.Do(func() {
		ln, err := net.Listen("tcp", DecoyDest())
		if err != nil {
			logger.Warningf("ingress decoy unavailable on %s: %v", DecoyDest(), err)
			return
		}
		logger.Infof("ingress decoy listening on %s", DecoyDest())
		go func() {
			_ = http.Serve(ln, DecoyHandler())
		}()
	})
}

// fallbackIsCatchAll reports whether a rendered fallback entry matches
// everything (no name/alpn/path matcher) — an operator-set default
// route suppresses the decoy default.
func fallbackIsCatchAll(entry map[string]any) bool {
	for _, k := range []string{"name", "alpn", "path"} {
		if v, _ := entry[k].(string); v != "" {
			return false
		}
	}
	return true
}

// withDecoyDefault appends the decoy catch-all to a rendered fallback
// list when none of the entries is already a catch-all. Pure function
// of the list — the render path and tests share it.
func withDecoyDefault(fallbacks []map[string]any) []map[string]any {
	for _, f := range fallbacks {
		if fallbackIsCatchAll(f) {
			return fallbacks
		}
	}
	return append(fallbacks, map[string]any{"dest": DecoyDest(), "xver": 0})
}
