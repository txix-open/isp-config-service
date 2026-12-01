package module

import (
	"encoding/json"
	"regexp"

	"github.com/txix-open/bellows"
	"github.com/txix-open/isp-kit/errors"
)

var (
	variableRefPattern = regexp.MustCompile(`_Var\((.*?)\)`)
	arrayIndexPattern  = regexp.MustCompile(`\.\[\d+\]`)
)

type configLeaf struct {
	Value string
	Refs  []string
}

func configLeaves(data []byte) (map[string][]configLeaf, error) {
	var root any
	err := json.Unmarshal(data, &root)
	if err != nil {
		return nil, errors.WithMessage(err, "unmarshal config value")
	}

	leaves := make(map[string][]configLeaf)
	for key, value := range bellows.Flatten(root) {
		value, ok := value.(string)
		if !ok {
			continue
		}
		path := arrayIndexPattern.ReplaceAllString(key, ".0")
		leaves[path] = append(leaves[path], configLeaf{
			Value: value,
			Refs:  variableRefs(value),
		})
	}

	return leaves, nil
}

func variableRefs(value string) []string {
	matches := variableRefPattern.FindAllStringSubmatch(value, -1)
	if len(matches) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(matches))
	names := make([]string, 0, len(matches))
	for _, match := range matches {
		name := match[1]
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	return names
}

func singleVariableRef(value string) (string, bool) {
	match := variableRefPattern.FindStringSubmatch(value)
	if match == nil || match[0] != value {
		return "", false
	}
	return match[1], true
}
