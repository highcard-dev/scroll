package scroll

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v2"
)

type SecretDeclaration struct {
	Name        string  `yaml:"name" json:"name"`
	Description string  `yaml:"description,omitempty" json:"description,omitempty"`
	Default     *string `yaml:"default,omitempty" json:"default,omitempty"`
}

// Decode through interface values because yaml.v2 coerces numbers and booleans
// into strings when unmarshalling directly into a string field.
func (d *SecretDeclaration) UnmarshalYAML(decode func(any) error) error {
	var fields yaml.MapSlice
	if err := decode(&fields); err != nil {
		return errors.New("invalid secret declaration")
	}
	seen := map[string]bool{}
	for _, field := range fields {
		key, ok := field.Key.(string)
		if !ok || seen[key] {
			return errors.New("invalid or duplicate secret declaration field")
		}
		seen[key] = true
		value, ok := field.Value.(string)
		if !ok || strings.ContainsRune(value, 0) {
			return fmt.Errorf("secret declaration field %s must be a string without NUL", key)
		}
		switch key {
		case "name":
			d.Name = value
		case "description":
			d.Description = value
		case "default":
			d.Default = &value
		default:
			return errors.New("unknown secret declaration field")
		}
	}
	return nil
}

var secretKeyPattern = regexp.MustCompile("^[a-zA-Z_][a-zA-Z0-9_]*$")

func ValidSecretKey(key string) bool {
	return secretKeyPattern.MatchString(key) && !strings.HasPrefix(key, "DRUID_")
}
