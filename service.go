// Package scroll defines the Druid Scroll format and builds portable OCI artifacts.
package scroll

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"

	"github.com/invopop/jsonschema"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"gopkg.in/yaml.v2"
	"oras.land/oras-go/v2/content"
)

// Service is the shared, stateless Scroll contract. Operations never log in or connect to a registry.
type Service interface {
	Load(string) (*Definition, error)
	Parse([]byte) (*Definition, error)
	Marshal(*Definition) ([]byte, error)
	Validate(*Definition) Diagnostics
	ValidatePort(Port) Diagnostics
	Plan(context.Context, *Definition, fs.FS, PlanOptions) (*Plan, error)
	Pack(context.Context, *Plan, content.Storage, PackOptions) (v1.Descriptor, error)
	Extract(context.Context, content.ReadOnlyStorage, v1.Descriptor, string, ExtractOptions) error
	ReadFile(context.Context, content.ReadOnlyStorage, v1.Descriptor, string) ([]byte, error)
	Schema() ([]byte, error)
}

type service struct{}

func New() Service { return service{} }

type Severity string

const (
	Warning Severity = "warning"
	Error   Severity = "error"
)

type Diagnostic struct {
	Severity Severity `json:"severity"`
	Code     string   `json:"code"`
	Path     string   `json:"path"`
	Message  string   `json:"message"`
	Hint     string   `json:"hint,omitempty"`
}

type Diagnostics []Diagnostic

func (d Diagnostics) HasErrors() bool { return d.Err() != nil }

type ValidationError struct{ Diagnostics Diagnostics }

func (e *ValidationError) Error() string {
	for _, v := range e.Diagnostics {
		if v.Severity == Error {
			return v.Path + ": " + v.Message
		}
	}
	return "invalid Scroll"
}

func (d Diagnostics) Err() error {
	for _, v := range d {
		if v.Severity == Error {
			return &ValidationError{d}
		}
	}
	return nil
}

type ParseError struct{ Err error }

func (e *ParseError) Error() string { return "scroll.yaml: " + e.Err.Error() }
func (e *ParseError) Unwrap() error { return e.Err }
func (service) Parse(b []byte) (*Definition, error) {
	var def Definition
	var fields map[string]any
	if err := yaml.Unmarshal(b, &fields); err != nil {
		return nil, &ParseError{err}
	}
	if v, ok := fields["secrets"]; ok && v == nil {
		return nil, &ParseError{fmt.Errorf("secrets must be a sequence")}
	}
	if volumes, ok := fields["volumes"].(map[any]any); ok {
		for k, v := range volumes {
			if m, ok := v.(map[any]any); ok {
				if chunks, present := m["chunks"]; present && chunks == nil {
					return nil, &ParseError{fmt.Errorf("volume %v: use chunks: [] to opt out", k)}
				}
			}
		}
	}
	ports, _ := fields["ports"].([]any)
	for _, raw := range ports {
		port, _ := raw.(map[any]any)
		if value, ok := port["internal"]; ok && value == nil {
			return nil, &ParseError{fmt.Errorf("internal must be boolean")}
		}
		if v, ok := port["mcpPath"]; ok && (v == nil || v == "") {
			return nil, &ParseError{fmt.Errorf("omit mcpPath to use /mcp")}
		}
		for _, field := range []string{"privateRoutes", "publicRoutes"} {
			routes, _ := port[field].([]any)
			if _, present := port[field]; field == "privateRoutes" && present && len(routes) == 0 {
				return nil, &ParseError{fmt.Errorf("privateRoutes requires at least one route")}
			}
			for _, rawRoute := range routes {
				route, _ := rawRoute.(map[any]any)
				if v, ok := route["method"]; ok && (v == nil || v == "") {
					return nil, &ParseError{fmt.Errorf("omit method for all methods, or specify an HTTP verb")}
				}
			}
		}
	}
	if err := yaml.UnmarshalStrict(b, &def); err != nil {
		return nil, &ParseError{err}
	}
	return &def, nil
}

func (service) Marshal(def *Definition) ([]byte, error) { return yaml.Marshal(def) }

// A nil slice inherits automatic packaging. An explicit empty list opts out.
func (v Volume) MarshalYAML() (any, error) {
	m := map[string]any{"size": v.Size}
	if v.Chunks != nil {
		m["chunks"] = v.Chunks
	}
	return m, nil
}

func (v Volume) MarshalJSON() ([]byte, error) { m, _ := v.MarshalYAML(); return json.Marshal(m) }
func (s service) Validate(def *Definition) Diagnostics {
	if def != nil {
		for _, p := range def.Ports {
			if ds := s.ValidatePort(p); ds.HasErrors() {
				return ds
			}
		}
	}

	if err := def.validate(); err != nil {
		return Diagnostics{{Error, "invalid_definition", "scroll.yaml", err.Error(), "Correct the declaration before packaging."}}
	}
	return nil
}

func (service) ValidatePort(p Port) Diagnostics {
	if err := validatePort(p); err != nil {
		return Diagnostics{{Error, "invalid_port", "ports." + p.Name, err.Error(), "Check port exposure and access."}}
	}
	return nil
}

func (service) Schema() ([]byte, error) {
	r := jsonschema.Reflector{RequiredFromJSONSchemaTags: true}
	schema := r.Reflect(&Definition{})
	schema.Definitions["Version"] = &jsonschema.Schema{Type: "string"}
	for key, fields := range map[string][]string{
		"Volume":                {"size"},
		"Chunks":                {"path"},
		"Port":                  {"name", "protocol"},
		"PublicRoute":           {"path"},
		"RoutePath":             {"type", "value"},
		"CommandInstructionSet": {"procedures"},
		"Mount":                 {"volume", "path"},
		"ExpectedPort":          {"name"},
		"UIPackageDeclaration":  {"volume", "wasm"},
		"SecretDeclaration":     {"name"},
	} {
		schema.Definitions[key].Required = fields
	}
	schema.Definitions["Definition"].Required = []string{"name", "desc", "version", "app_version", "commands"}
	return json.MarshalIndent(schema, "", "  ")
}

type PublicRoute struct {
	Method string    `json:"method,omitempty" yaml:"method,omitempty" jsonschema:"enum=GET,enum=HEAD,enum=POST,enum=PUT,enum=PATCH,enum=DELETE,enum=OPTIONS"`
	Path   RoutePath `json:"path" yaml:"path"`
}

type RoutePath struct {
	Type  string `json:"type" yaml:"type"`
	Value string `json:"value" yaml:"value"`
}

var literal = regexp.MustCompile("^[a-zA-Z0-9._/-]+$")

func validateAccess(p Port) error {
	if p.Port < 0 || p.Port > 65535 {
		return fmt.Errorf("invalid port %d", p.Port)
	}
	routes := p.PublicRoutes
	if p.PrivateRoutes != nil {
		if p.Protocol != "http" || len(routes) != 0 || len(p.PrivateRoutes) == 0 {
			return fmt.Errorf("privateRoutes requires an HTTP port with at least one private route and no public routes")
		}
		routes = p.PrivateRoutes
	}
	if len(routes) == 0 {
		return nil
	}
	if p.Transport() != "http" || p.Internal {
		return fmt.Errorf("HTTP access requires an exposed HTTP port")
	}
	if len(routes) > 16 {
		return fmt.Errorf("at most 16 HTTP routes per port")
	}
	seen := map[PublicRoute]bool{}
	for _, r := range routes {
		switch r.Method {
		case "", "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS":
		default:
			return fmt.Errorf("invalid HTTP method %q", r.Method)
		}
		v := r.Path.Value
		if !canonicalPath(v) || seen[r] || !(r.Path.Type == "Exact" || r.Path.Type == "PathPrefix") {
			return fmt.Errorf("invalid or duplicate HTTP route %q", v)
		}
		seen[r] = true
	}
	return nil
}

func dependencies(commands map[string]*CommandInstructionSet) error {
	seen := map[string]bool{}
	var visit func(string) error
	visit = func(k string) error {
		if done, ok := seen[k]; ok {
			if !done {
				return fmt.Errorf("dependency cycle involving %q", k)
			}
			return nil
		}
		c := commands[k]
		if c == nil {
			return fmt.Errorf("missing command %q", k)
		}
		seen[k] = false
		for _, n := range c.Needs {
			if err := visit(n); err != nil {
				return err
			}
		}
		seen[k] = true
		return nil
	}
	for k := range commands {
		if err := visit(k); err != nil {
			return err
		}
	}
	return nil
}

func (s service) Load(folder string) (*Definition, error) {
	b, err := os.ReadFile(filepath.Join(folder, "scroll.yaml"))
	if err != nil {
		return nil, err
	}
	return s.Parse(b)
}

func canonicalPath(v string) bool {
	return path.IsAbs(v) && path.Clean(v) == v && literal.MatchString(v)
}
