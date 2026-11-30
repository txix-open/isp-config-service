package module

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"isp-config-service/domain"
	"isp-config-service/entity"

	"github.com/txix-open/isp-kit/errors"
)

// auditVariables is the default variable set: s1 is SECRET, t1 is TEXT.
func auditVariables() map[string]entity.VariableType {
	return map[string]entity.VariableType{
		"s1": entity.SecretType,
		"t1": entity.TextType,
	}
}

// objectSchema marshals a properties map into a minimal JSON schema.
func auditObjectSchema(t *testing.T, properties map[string]any) []byte {
	t.Helper()
	schema, err := json.Marshal(map[string]any{
		"type":       "object",
		"properties": properties,
	})
	if err != nil {
		t.Fatal(err)
	}
	return schema
}

// auditModuleFixture walks a schema and a config through the public
// auditModule function with the default variable set and returns the
// violations of module m1.
func auditModuleFixture(t *testing.T, schemaData []byte, configData []byte) []domain.AuditViolation {
	t.Helper()
	leaves, err := configLeaves(configData)
	if err != nil {
		t.Fatalf("configLeaves: %v", err)
	}
	violations, err := auditModule("m1", schemaData, leaves, auditVariables())
	if err != nil {
		t.Fatalf("auditModule: %v", err)
	}
	return violations
}

func requireAuditViolations(t *testing.T, got, want []domain.AuditViolation) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("violations = %v, want %v", got, want)
	}
}

func TestAuditModuleIntersection(t *testing.T) {
	t.Parallel()
	schema := auditObjectSchema(t, map[string]any{
		"ui":    map[string]any{"type": "string", "x-ui-exposed": true},
		"plain": map[string]any{"type": "string"},
	})
	configData := []byte(`{"ui":"_Var(s1) _Var(t1)","plain":"_Var(s1)"}`)

	violations := auditModuleFixture(t, schema, configData)
	// Only the UI leaf with the secret reference is reported; the same
	// reference in the plain leaf and the TEXT reference in the UI leaf are
	// not.
	want := []domain.AuditViolation{{
		Module:    "m1",
		Path:      "ui",
		Variables: []string{"s1"},
		Reason:    "secret variable in ui-exposed field",
	}}
	requireAuditViolations(t, violations, want)
}

func TestAuditModuleSecretOutsideUI(t *testing.T) {
	t.Parallel()
	schema := auditObjectSchema(t, map[string]any{
		"plain": map[string]any{"type": "string"},
	})

	violations := auditModuleFixture(t, schema, []byte(`{"plain":"_Var(s1)"}`))
	if len(violations) != 0 {
		t.Fatalf("violations = %v, want none: a secret outside ui-exposed fields is not a violation", violations)
	}
}

func TestAuditModuleArrayPath(t *testing.T) {
	t.Parallel()
	schema := auditObjectSchema(t, map[string]any{
		"clients": map[string]any{
			"type":  "array",
			"items": map[string]any{"type": "string", "x-ui-exposed": true},
		},
	})
	configData := []byte(`{"clients":["_Var(s1)","nope"]}`)

	violations := auditModuleFixture(t, schema, configData)
	want := []domain.AuditViolation{{Module: "m1", Path: "clients.0", Variables: []string{"s1"}, Reason: "secret variable in ui-exposed field"}}
	requireAuditViolations(t, violations, want)
}

func TestAuditModuleCompositeReported(t *testing.T) {
	// the report covers references hidden inside composite JSON strings
	// (report-only for the write policy, always reported by the audit)
	t.Parallel()
	schema := auditObjectSchema(t, map[string]any{
		"secrets": map[string]any{"type": "string", "x-ui-exposed": true},
	})
	composite, err := json.Marshal(map[string]any{"a": "_Var(s1)"})
	if err != nil {
		t.Fatal(err)
	}
	// the composite is a JSON document stored as a plain string value
	configData, err := json.Marshal(map[string]any{"secrets": string(composite)})
	if err != nil {
		t.Fatal(err)
	}

	violations := auditModuleFixture(t, schema, configData)
	want := []domain.AuditViolation{{Module: "m1", Path: "secrets", Variables: []string{"s1"}, Reason: "secret variable in ui-exposed field"}}
	requireAuditViolations(t, violations, want)
}

func TestAuditModuleEmptySchema(t *testing.T) {
	t.Parallel()

	violations := auditModuleFixture(t, nil, []byte(`{"a":"_Var(s1)"}`))
	if len(violations) != 0 {
		t.Fatalf("violations = %v, want none: an empty schema exposes no fields", violations)
	}
}

func auditSensitiveSchema(t *testing.T) []byte {
	t.Helper()
	return auditObjectSchema(t, map[string]any{
		"token": map[string]any{"type": "string", "x-sensitive": true},
	})
}

func TestAuditModuleSensitiveLiteral(t *testing.T) {
	t.Parallel()

	violations := auditModuleFixture(t, auditSensitiveSchema(t), []byte(`{"token":"legacy-pass-123"}`))
	want := []domain.AuditViolation{{
		Module:    "m1",
		Path:      "token",
		Variables: []string{},
		Reason:    "plain value in sensitive field",
	}}
	requireAuditViolations(t, violations, want)
}

func TestAuditModuleSensitiveNonSecretRef(t *testing.T) {
	t.Parallel()

	violations := auditModuleFixture(t, auditSensitiveSchema(t), []byte(`{"token":"_Var(t1)"}`))
	want := []domain.AuditViolation{{
		Module:    "m1",
		Path:      "token",
		Variables: []string{"t1"},
		Reason:    "references non-SECRET variable t1",
	}}
	requireAuditViolations(t, violations, want)
}

func TestAuditModuleSensitiveCompliant(t *testing.T) {
	t.Parallel()
	for name, config := range map[string]string{
		"s1 reference": `{"token":"_Var(s1)"}`,
		"empty value":  `{"token":""}`,
		"absent field": `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			violations := auditModuleFixture(t, auditSensitiveSchema(t), []byte(config))
			if len(violations) != 0 {
				t.Fatalf("violations = %v, want none", violations)
			}
		})
	}
}

func TestAuditModuleBothClasses(t *testing.T) {
	t.Parallel()
	schema := auditObjectSchema(t, map[string]any{
		"secrets": map[string]any{"type": "string", "x-ui-exposed": true},
		"token":   map[string]any{"type": "string", "x-sensitive": true},
	})
	configData := []byte(`{"secrets":"_Var(s1)","token":"plain-pass"}`)

	violations := auditModuleFixture(t, schema, configData)
	want := []domain.AuditViolation{
		{Module: "m1", Path: "secrets", Variables: []string{"s1"}, Reason: "secret variable in ui-exposed field"},
		{Module: "m1", Path: "token", Variables: []string{}, Reason: "plain value in sensitive field"},
	}
	requireAuditViolations(t, violations, want)
}

// auditFakeModuleRepo implements the module Repo contract with static data.
type auditFakeModuleRepo struct {
	modules []entity.Module
}

func (r auditFakeModuleRepo) Upsert(ctx context.Context, module entity.Module) (string, error) {
	return "", errors.New("not used in tests")
}

func (r auditFakeModuleRepo) SetDisconnectedAtNow(ctx context.Context, moduleId string) error {
	return errors.New("not used in tests")
}

func (r auditFakeModuleRepo) All(ctx context.Context) ([]entity.Module, error) {
	return r.modules, nil
}

// auditFakeConfigRepo implements the ConfigRepo contract with static data.
type auditFakeConfigRepo struct {
	active map[string]*entity.Config
}

func (r auditFakeConfigRepo) Insert(ctx context.Context, cfg entity.Config) error {
	return errors.New("not used in tests")
}

func (r auditFakeConfigRepo) GetActive(ctx context.Context, moduleId string) (*entity.Config, error) {
	return r.active[moduleId], nil
}

// auditFakeSchemaRepo implements the ConfigSchemaRepo contract with static
// data; absent modules yield a nil schema, as the real repository does.
type auditFakeSchemaRepo struct {
	schemas map[string]*entity.ConfigSchema
}

func (r auditFakeSchemaRepo) Upsert(ctx context.Context, schema entity.ConfigSchema) error {
	return errors.New("not used in tests")
}

func (r auditFakeSchemaRepo) GetByModuleId(ctx context.Context, moduleId string) (*entity.ConfigSchema, error) {
	return r.schemas[moduleId], nil
}

// auditFakeVariableRepo implements the VariableRepo contract with static
// data.
type auditFakeVariableRepo struct {
	variables []entity.Variable
}

func (r auditFakeVariableRepo) GetVariablesByName(ctx context.Context, names map[string]struct{}) ([]entity.Variable, error) {
	var result []entity.Variable
	for _, variable := range r.variables {
		if _, ok := names[variable.Name]; ok {
			result = append(result, variable)
		}
	}
	return result, nil
}

func newAuditTestService(
	moduleRepo auditFakeModuleRepo,
	configRepo auditFakeConfigRepo,
	schemaRepo auditFakeSchemaRepo,
	variableRepo auditFakeVariableRepo,
) Service {
	return NewService(moduleRepo, nil, configRepo, schemaRepo, nil, NewEmitter(nil), nil, variableRepo, false, nil)
}

func TestAuditSkipsModuleWithoutActiveConfig(t *testing.T) {
	t.Parallel()
	service := newAuditTestService(
		auditFakeModuleRepo{modules: []entity.Module{{Id: "id-1", Name: "m1"}}},
		auditFakeConfigRepo{active: map[string]*entity.Config{}},
		auditFakeSchemaRepo{schemas: map[string]*entity.ConfigSchema{
			"id-1": {Id: "schema-1", ModuleId: "id-1", Data: auditSensitiveSchema(t)},
		}},
		auditFakeVariableRepo{variables: []entity.Variable{{Name: "s1", Type: entity.SecretType}}},
	)

	violations, err := service.Audit(context.Background(), "")
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if len(violations) != 0 {
		t.Fatalf("violations = %v, want none: a module without an active config is skipped", violations)
	}
}

func TestAuditModuleNameFilter(t *testing.T) {
	t.Parallel()
	uiSchema := auditObjectSchema(t, map[string]any{
		"secrets": map[string]any{"type": "string", "x-ui-exposed": true},
	})
	service := newAuditTestService(
		auditFakeModuleRepo{modules: []entity.Module{
			{Id: "id-1", Name: "m1"},
			{Id: "id-2", Name: "m2"},
		}},
		auditFakeConfigRepo{active: map[string]*entity.Config{
			"id-1": {Id: "c1", ModuleId: "id-1", Data: []byte(`{"secrets":"_Var(s1)"}`)},
			"id-2": {Id: "c2", ModuleId: "id-2", Data: []byte(`{"secrets":"_Var(s1)"}`)},
		}},
		auditFakeSchemaRepo{schemas: map[string]*entity.ConfigSchema{
			"id-1": {Id: "schema-1", ModuleId: "id-1", Data: uiSchema},
			"id-2": {Id: "schema-2", ModuleId: "id-2", Data: uiSchema},
		}},
		auditFakeVariableRepo{variables: []entity.Variable{{Name: "s1", Type: entity.SecretType}}},
	)

	all, err := service.Audit(context.Background(), "")
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("violations = %v, want 2 (one per module)", all)
	}

	filtered, err := service.Audit(context.Background(), "m1")
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if len(filtered) != 1 || filtered[0].Module != "m1" {
		t.Fatalf("violations = %v, want the single m1 violation", filtered)
	}

	absent, err := service.Audit(context.Background(), "m3")
	if err != nil {
		t.Fatalf("Audit: %v", err)
	}
	if len(absent) != 0 {
		t.Fatalf("violations = %v, want none: unknown module name matches nothing", absent)
	}
}
