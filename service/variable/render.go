package variable

import (
	"encoding/json"
	"regexp"

	"isp-config-service/entity"

	"github.com/txix-open/isp-kit/errors"
)

var (
	variableRefPattern = regexp.MustCompile(`_Var\((.*?)\)`)
	stringToIntPattern = regexp.MustCompile(`"_ToInt\((\d+)\)"`)
)

// skippedRef names a UI-exposed path and a SECRET variable left unrendered there.
type skippedRef struct {
	Path     string
	Variable string
}

// Render substitutes _Var(name) references in the config's string leaves.
// On UI-exposed paths (uiPaths) references to SECRET variables are left as
// literals and reported in skipped; every other reference is substituted.
// Composite JSON string leaves are treated like any other string: the same
// UI-path rule applies to the references they contain.
func Render(input []byte, uiPaths []string, vars map[string]entity.Variable) ([]byte, []skippedRef, []string, error) {
	uiSet := make(map[string]struct{}, len(uiPaths))
	for _, path := range uiPaths {
		uiSet[path] = struct{}{}
	}

	skipped := make([]skippedRef, 0)
	skippedSeen := make(map[string]struct{})
	undefined := make([]string, 0)

	substitute := func(path, value string, policyActive bool) string {
		return variableRefPattern.ReplaceAllStringFunc(value, func(match string) string {
			name := variableRefPattern.FindStringSubmatch(match)[1]
			variable, ok := vars[name]
			if !ok {
				undefined = append(undefined, name)
				return match
			}
			if policyActive && variable.Type == entity.SecretType {
				if _, isUI := uiSet[path]; isUI {
					key := path + "\x00" + name
					if _, dup := skippedSeen[key]; !dup {
						skippedSeen[key] = struct{}{}
						skipped = append(skipped, skippedRef{Path: path, Variable: name})
					}
					return match
				}
			}
			return variable.Value
		})
	}

	var root any
	err := json.Unmarshal(input, &root)
	if err != nil {
		return nil, nil, nil, errors.WithMessage(err, "unmarshal config value")
	}

	var renderLeaves func(node any, path string) any
	renderLeaves = func(node any, path string) any {
		switch v := node.(type) {
		case map[string]any:
			for key, child := range v {
				childPath := key
				if path != "" {
					childPath = path + "." + key
				}
				v[key] = renderLeaves(child, childPath)
			}
			return v
		case []any:
			for i, item := range v {
				elementPath := "0"
				if path != "" {
					elementPath = path + ".0"
				}
				v[i] = renderLeaves(item, elementPath)
			}
			return v
		case string:
			return substitute(path, v, true)
		}
		return node
	}
	root = renderLeaves(root, "")

	out, err := json.Marshal(root)
	if err != nil {
		return nil, nil, nil, errors.WithMessage(err, "marshal config value")
	}

	return stringToIntPattern.ReplaceAll(out, []byte("$1")), skipped, undefined, nil
}
