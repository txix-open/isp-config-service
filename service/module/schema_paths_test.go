package module

import (
	"encoding/json"
	"reflect"
	"testing"
)

// rawSchema marshals a schema document; the reader tests build the schemas
// by hand so that they do not depend on the kit's generator.
func rawSchema(t *testing.T, document map[string]any) []byte {
	t.Helper()
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("marshal schema: %v", err)
	}
	return data
}

func stringLeaf(xUiExposed bool) map[string]any {
	leaf := map[string]any{"type": "string"}
	if xUiExposed {
		leaf["x-ui-exposed"] = true
	}
	return leaf
}

func TestUIExposedPaths(t *testing.T) {
	t.Parallel()

	schema := rawSchema(t, map[string]any{
		"type": "object",
		"properties": map[string]any{
			"secrets": stringLeaf(true),
			"plain":   stringLeaf(false),
			"extras":  stringLeaf(true),
			"oauth": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"host": stringLeaf(false),
					"clients": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"clientId":     stringLeaf(true),
								"clientSecret": stringLeaf(false),
								"setting": map[string]any{
									"type": "object",
									"properties": map[string]any{
										"loginEndpoint":  stringLeaf(true),
										"logoutEndpoint": stringLeaf(false),
									},
								},
							},
						},
					},
				},
			},
		},
	})

	paths, err := UIExposedPaths(schema)
	if err != nil {
		t.Fatalf("UIExposedPaths: %v", err)
	}

	want := []string{
		"extras",
		"oauth.clients.0.clientId",
		"oauth.clients.0.setting.loginEndpoint",
		"secrets",
	}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
}

func TestUIExposedPathsUnmarked(t *testing.T) {
	t.Parallel()

	schema := rawSchema(t, map[string]any{
		"type":       "object",
		"properties": map[string]any{"value": stringLeaf(false)},
	})

	paths, err := UIExposedPaths(schema)
	if err != nil {
		t.Fatalf("UIExposedPaths: %v", err)
	}
	if len(paths) != 0 {
		t.Fatalf("paths = %v, want empty", paths)
	}
}

// A ui-exposed mark on an array node marks the elements: the path must match
// configLeaves's element paths under the array's own field.
func TestUIExposedPathsStringArray(t *testing.T) {
	t.Parallel()

	schema := rawSchema(t, map[string]any{
		"type": "object",
		"properties": map[string]any{
			"tags": map[string]any{
				"type":         "array",
				"items":        map[string]any{"type": "string"},
				"x-ui-exposed": true,
			},
		},
	})

	paths, err := UIExposedPaths(schema)
	if err != nil {
		t.Fatalf("UIExposedPaths: %v", err)
	}
	want := []string{"tags.0"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
}

func TestSensitivePaths(t *testing.T) {
	t.Parallel()

	schema := rawSchema(t, map[string]any{
		"type": "object",
		"properties": map[string]any{
			"token":  map[string]any{"type": "string", "x-sensitive": true},
			"login":  stringLeaf(true),
			"tokens": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "x-sensitive": true},
			"plain":  stringLeaf(false),
			"oauth": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"clients": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"secret": map[string]any{"type": "string", "x-sensitive": true},
								"host":   stringLeaf(true),
							},
						},
					},
				},
			},
		},
	})

	paths, err := SensitivePaths(schema)
	if err != nil {
		t.Fatalf("SensitivePaths: %v", err)
	}

	want := []string{
		"oauth.clients.0.secret",
		"token",
		"tokens.0",
	}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
}

// The reader is keyed by the keyword: a schema carrying both marks must
// yield each wrapper only its own paths, with no cross-leak.
func TestPathsKeywordIsolation(t *testing.T) {
	t.Parallel()

	schema := rawSchema(t, map[string]any{
		"type": "object",
		"properties": map[string]any{
			"token":  map[string]any{"type": "string", "x-sensitive": true},
			"login":  stringLeaf(true),
			"tokens": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "x-sensitive": true},
			"plain":  stringLeaf(false),
			"oauth": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"clients": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"secret": map[string]any{"type": "string", "x-sensitive": true},
								"host":   stringLeaf(true),
							},
						},
					},
				},
			},
		},
	})

	uiPaths, err := UIExposedPaths(schema)
	if err != nil {
		t.Fatalf("UIExposedPaths: %v", err)
	}
	wantUI := []string{
		"login",
		"oauth.clients.0.host",
	}
	if !reflect.DeepEqual(uiPaths, wantUI) {
		t.Fatalf("ui-exposed paths = %v, want %v", uiPaths, wantUI)
	}

	sensitivePaths, err := SensitivePaths(schema)
	if err != nil {
		t.Fatalf("SensitivePaths: %v", err)
	}
	wantSensitive := []string{
		"oauth.clients.0.secret",
		"token",
		"tokens.0",
	}
	if !reflect.DeepEqual(sensitivePaths, wantSensitive) {
		t.Fatalf("sensitive paths = %v, want %v", sensitivePaths, wantSensitive)
	}
}
