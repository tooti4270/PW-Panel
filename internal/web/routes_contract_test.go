package web

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/robfig/cron/v3"

	"github.com/tooti4270/pw-panel/v3/internal/database/dbtest"
	"github.com/tooti4270/pw-panel/v3/internal/web/controller"
	"github.com/tooti4270/pw-panel/v3/internal/web/global"
)

/*
The OpenAPI spec served at /panel/api/openapi.json is generated at runtime
from the gin route table (wave 1 replaced the hand-written endpoints.ts
catalog). This test constructs the real router, generates the spec from
its routes, and diffs both ways: every registered /panel/api route must
appear in the spec, and the spec must not document a route the server
does not register.
*/

// newTestEngine builds the real panel router on a throwaway database.
func newTestEngine(t *testing.T) *gin.Engine {
	t.Helper()
	dbtest.InitDB(t, filepath.Join(t.TempDir(), "pw-panel.db"))

	previous := global.GetWebServer()
	s := NewServer(nil)
	s.cron = cron.New(cron.WithLocation(time.Local), cron.WithSeconds())
	global.SetWebServer(s)
	t.Cleanup(func() {
		s.cancel()
		global.SetWebServer(previous)
	})

	engine, err := s.initRouter()
	if err != nil {
		t.Fatalf("init router: %v", err)
	}
	return engine
}

func registeredRouteInfos(t *testing.T) []gin.RouteInfo {
	t.Helper()
	return newTestEngine(t).Routes()
}

func registeredContractRoutes(t *testing.T) map[string]bool {
	t.Helper()
	routes := make(map[string]bool)
	for _, r := range registeredRouteInfos(t) {
		routes[r.Method+" "+r.Path] = true
	}
	if len(routes) == 0 {
		t.Fatal("no routes registered; router construction is broken")
	}
	return routes
}

func specContractRoutes(t *testing.T, routes []gin.RouteInfo) map[string]bool {
	t.Helper()
	body, err := controller.GenerateOpenAPISpec(routes)
	if err != nil {
		t.Fatalf("generate spec: %v", err)
	}
	var doc struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("parse generated spec: %v", err)
	}
	out := make(map[string]bool)
	for path, ops := range doc.Paths {
		ginPath := "/panel/api" + openAPIToGinPath(path)
		for method := range ops {
			out[strings.ToUpper(method)+" "+ginPath] = true
		}
	}
	if len(out) == 0 {
		t.Fatal("generated spec has no paths")
	}
	return out
}

func openAPIToGinPath(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}") {
			parts[i] = ":" + p[1:len(p)-1]
		}
	}
	return strings.Join(parts, "/")
}

func TestGeneratedOpenAPIMatchesRoutes(t *testing.T) {
	infos := registeredRouteInfos(t)
	registered := make(map[string]bool, len(infos))
	for _, r := range infos {
		registered[r.Method+" "+r.Path] = true
	}
	if len(registered) == 0 {
		t.Fatal("no routes registered; router construction is broken")
	}
	documented := specContractRoutes(t, infos)

	t.Run("every API route is in the generated spec", func(t *testing.T) {
		var missing []string
		for route := range registered {
			fields := strings.Fields(route)
			if strings.HasPrefix(fields[1], "/panel/api/") && fields[1] != "/panel/api/openapi.json" && !documented[route] {
				missing = append(missing, route)
			}
		}
		sort.Strings(missing)
		for _, route := range missing {
			t.Error(fmt.Errorf("route %s is registered but absent from the generated OpenAPI spec", route))
		}
	})

	t.Run("generated spec documents only registered routes", func(t *testing.T) {
		var stale []string
		for route := range documented {
			if !registered[route] {
				stale = append(stale, route)
			}
		}
		sort.Strings(stale)
		for _, route := range stale {
			t.Error(fmt.Errorf("generated OpenAPI spec documents %s but the server does not register it", route))
		}
	})
}
