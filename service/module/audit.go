package module

import (
	"context"
	"fmt"
	"sort"

	"isp-config-service/domain"
	"isp-config-service/entity"

	"github.com/txix-open/isp-kit/errors"
)

// Audit reports the active configs that reference SECRET variables on
// ui-exposed fields or hold non-SECRET values in sensitive fields. Those
// values were already rendered into module browsers, so the variables must
// be rotated. A module without an active config or a schema is skipped; the
// report does not depend on the config write policy. An empty moduleName
// reports every module.
func (s Service) Audit(ctx context.Context, moduleName string) ([]domain.AuditViolation, error) {
	modules, err := s.moduleRepo.All(ctx)
	if err != nil {
		return nil, errors.WithMessage(err, "get modules")
	}

	violations := make([]domain.AuditViolation, 0)
	for _, module := range modules {
		if moduleName != "" && module.Name != moduleName {
			continue
		}

		config, err := s.configRepo.GetActive(ctx, module.Id)
		if err != nil {
			return nil, errors.WithMessage(err, "get active config")
		}
		if config == nil {
			continue // no active config — nothing to audit
		}

		schema, err := s.configSchemaRepo.GetByModuleId(ctx, module.Id)
		if err != nil {
			return nil, errors.WithMessage(err, "find module schema")
		}
		schemaData := []byte{}
		if schema != nil {
			schemaData = schema.Data
		}

		leaves, err := configLeaves(config.Data)
		if err != nil {
			return nil, errors.WithMessagef(err, "module [%s]", module.Name)
		}
		variableTypes, err := s.referencedVariableTypes(ctx, leafVariableNames(leaves))
		if err != nil {
			return nil, err
		}

		moduleViolations, err := auditModule(module.Name, schemaData, leaves, variableTypes)
		if err != nil {
			return nil, errors.WithMessagef(err, "module [%s]", module.Name)
		}
		violations = append(violations, moduleViolations...)
	}

	sort.Slice(violations, func(i, j int) bool {
		if violations[i].Module != violations[j].Module {
			return violations[i].Module < violations[j].Module
		}
		return violations[i].Path < violations[j].Path
	})
	return violations, nil
}

// leafVariableNames collects every variable name referenced anywhere in the
// leaves.
func leafVariableNames(leaves map[string][]configLeaf) map[string]struct{} {
	names := make(map[string]struct{})
	for _, leafs := range leaves {
		for _, leaf := range leafs {
			for _, name := range leaf.Refs {
				names[name] = struct{}{}
			}
		}
	}
	return names
}

// auditModule returns the violations of a single module: ui-exposed paths whose
// config references SECRET variables, and sensitive paths whose config value is
// not a single reference to a SECRET variable. Unlike the write policy, the
// audit reports composite JSON strings: refs inside a composite on a UI path
// were rendered into module browsers, and a composite value in a sensitive
// field is reported as a plain value. Any array element with a violating
// value reports the path.
func auditModule(
	moduleName string,
	schemaData []byte,
	leaves map[string][]configLeaf,
	variableTypes map[string]entity.VariableType,
) ([]domain.AuditViolation, error) {
	var uiPaths, sensitivePaths []string
	if len(schemaData) > 0 {
		var err error
		uiPaths, err = UIExposedPaths(schemaData)
		if err != nil {
			return nil, err
		}
		sensitivePaths, err = SensitivePaths(schemaData)
		if err != nil {
			return nil, err
		}
	}

	violations := make([]domain.AuditViolation, 0)
	for _, path := range uiPaths {
		seen := make(map[string]struct{})
		secretNames := make([]string, 0)
		for _, leaf := range leaves[path] {
			for _, name := range leaf.Refs {
				if variableTypes[name] != entity.SecretType {
					continue
				}
				if _, dup := seen[name]; dup {
					continue
				}
				seen[name] = struct{}{}
				secretNames = append(secretNames, name)
			}
		}
		if len(secretNames) == 0 {
			continue
		}
		sort.Strings(secretNames)
		violations = append(violations, domain.AuditViolation{
			Module:    moduleName,
			Path:      path,
			Variables: secretNames,
			Reason:    "secret variable in ui-exposed field",
		})
	}

	for _, path := range sensitivePaths {
		for _, leaf := range leaves[path] {
			if leaf.Value == "" {
				continue // absent or empty element
			}
			if name, isRef := singleVariableRef(leaf.Value); isRef {
				if variableTypes[name] == entity.SecretType {
					continue // a reference to a SECRET variable is compliant
				}
				violations = append(violations, domain.AuditViolation{
					Module:    moduleName,
					Path:      path,
					Variables: []string{name},
					Reason:    fmt.Sprintf("references non-SECRET variable %s", name),
				})
				break
			}
			// A plain value, including composite JSON strings, is reported.
			violations = append(violations, domain.AuditViolation{
				Module:    moduleName,
				Path:      path,
				Variables: []string{},
				Reason:    "plain value in sensitive field",
			})
			break
		}
	}
	return violations, nil
}
