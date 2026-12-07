package controller

import (
	"encoding/json"
	"os"
	"sort"
	"strings"

	"github.com/gin-gonic/gin"
)

// apiRoutes holds the panel's registered routes, captured by the web
// layer once the engine is built (gin.Context does not expose the engine).
// ServeOpenAPISpec generates the spec from this table.
var apiRoutes []gin.RouteInfo

// SetAPIRoutes records the engine's route table for spec generation.
func SetAPIRoutes(routes []gin.RouteInfo) { apiRoutes = routes }

// GenerateOpenAPISpec is the exported wrapper used by tests.
func GenerateOpenAPISpec(routes []gin.RouteInfo) ([]byte, error) {
	return buildOpenAPISpec(routes)
}

// buildOpenAPISpec generates an OpenAPI 3.0 document from the live gin
// route table. It replaces the hand-written endpoint catalog that used to
// feed scripts/build-openapi.mjs (wave 1): paths, methods, path params
// and tags are exact (they come from the registered routes themselves);
// request/response schemas are best-effort — the panel's uniform
// {success, msg, obj} envelope — because handlers bind anonymous forms
// that no static registry describes.
func buildOpenAPISpec(routes []gin.RouteInfo) ([]byte, error) {
	paths := map[string]map[string]any{}
	tagSet := map[string]bool{}

	envelope := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"success": map[string]any{"type": "boolean"},
			"msg":     map[string]any{"type": "string"},
			"obj":     map[string]any{"description": "Endpoint payload; shape varies by route."},
		},
	}

	for _, r := range routes {
		rel := relAPIPath(r.Path)
		if rel == "" || rel == "/openapi.json" {
			continue
		}
		openPath := ginPathToOpenAPI(rel)
		tag := firstSegment(rel)
		tagSet[tag] = true

		op := map[string]any{
			"tags":        []string{tag},
			"operationId": operationID(r.Handler),
			"responses": map[string]any{
				"200": map[string]any{
					"description": "Panel response envelope",
					"content": map[string]any{
						"application/json": map[string]any{"schema": envelope},
					},
				},
			},
		}
		if params := openAPIPathParams(openPath); len(params) > 0 {
			op["parameters"] = params
		}
		switch r.Method {
		case "POST", "PUT", "PATCH":
			op["requestBody"] = map[string]any{
				"content": map[string]any{
					"application/json":                  map[string]any{"schema": map[string]any{"type": "object"}},
					"application/x-www-form-urlencoded": map[string]any{"schema": map[string]any{"type": "object"}},
					"multipart/form-data":               map[string]any{"schema": map[string]any{"type": "object"}},
				},
			}
		}
		item, ok := paths[openPath]
		if !ok {
			item = map[string]any{}
			paths[openPath] = item
		}
		item[strings.ToLower(r.Method)] = op
	}

	tags := make([]map[string]any, 0, len(tagSet))
	for name := range tagSet {
		tags = append(tags, map[string]any{"name": name})
	}
	sort.Slice(tags, func(i, j int) bool { return tags[i]["name"].(string) < tags[j]["name"].(string) })

	version := os.Getenv("X_UI_VERSION")
	if version == "" {
		version = "3.x"
	}

	doc := map[string]any{
		"openapi": "3.0.3",
		"info": map[string]any{
			"title":       "PW-Panel API",
			"version":     version,
			"description": "Generated at runtime from the panel's registered routes. Paths and methods are exact; body/response schemas are best-effort (uniform {success, msg, obj} envelope).",
		},
		"servers": []map[string]any{{"url": "/", "description": "Current panel"}},
		"tags":    tags,
		"paths":   paths,
		"components": map[string]any{
			"securitySchemes": map[string]any{
				"bearerAuth": map[string]any{
					"type":        "http",
					"scheme":      "bearer",
					"description": "Scoped API token from Settings → Security → API Token. Send as `Authorization: Bearer <token>`.",
				},
				"cookieAuth": map[string]any{
					"type":        "apiKey",
					"in":          "cookie",
					"name":        "pw-panel",
					"description": "Session cookie set by POST /login. Browser-only.",
				},
			},
		},
		"security": []map[string]any{{"bearerAuth": []string{}}, {"cookieAuth": []string{}}},
	}
	return json.Marshal(doc)
}

func ginPathToOpenAPI(path string) string {
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if strings.HasPrefix(p, ":") {
			parts[i] = "{" + p[1:] + "}"
		} else if strings.HasPrefix(p, "*") {
			parts[i] = "{" + p[1:] + "}"
		}
	}
	return strings.Join(parts, "/")
}

func openAPIPathParams(openPath string) []map[string]any {
	var params []map[string]any
	for _, p := range strings.Split(openPath, "/") {
		if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}") {
			params = append(params, map[string]any{
				"name":     p[1 : len(p)-1],
				"in":       "path",
				"required": true,
				"schema":   map[string]any{"type": "string"},
			})
		}
	}
	return params
}

func firstSegment(rel string) string {
	rel = strings.TrimPrefix(rel, "/")
	if i := strings.Index(rel, "/"); i >= 0 {
		return rel[:i]
	}
	return rel
}

// operationID derives a stable id from the handler name
// (e.g. "...controller.(*ClientController).addClient-fm" → "ClientController.addClient").
func operationID(handler string) string {
	if i := strings.LastIndex(handler, "/"); i >= 0 {
		handler = handler[i+1:]
	}
	handler = strings.TrimSuffix(handler, "-fm")
	handler = strings.ReplaceAll(handler, "(*", "")
	handler = strings.ReplaceAll(handler, ")", "")
	handler = strings.TrimPrefix(handler, "controller.")
	return handler
}
