package scroll

import (
	"fmt"
	"regexp"
	"strings"
)

var portIdentifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// Transport returns the routing protocol without changing the declaration.
func (p Port) Transport() string {
	if p.Protocol == "mcp" {
		return "http"
	}
	return p.Protocol
}

// MCPEndpoint returns the effective path and anonymous POST access.
// Internal services have a path but never allow external access.
func (p Port) MCPEndpoint() (string, bool) {
	if p.Protocol != "mcp" || validatePort(p) != nil {
		return "", false
	}
	v := p.MCPPath
	if v == "" {
		v = "/mcp"
	}
	for _, r := range p.PublicRoutes {
		if r.Method != "" && r.Method != "POST" {
			continue
		}
		prefix := r.Path.Value
		if prefix == v || (r.Path.Type == "PathPrefix" && (prefix == "/" || strings.HasPrefix(v, prefix+"/"))) {
			return v, true
		}
	}
	return v, false
}

func ValidateFixedPorts(ports []Port) error {
	for _, p := range ports {
		if err := validatePort(p); err != nil {
			return err
		}
		if p.Port == 0 {
			return fmt.Errorf("port %s requires a fixed port", p.Name)
		}
	}
	return validateBindings(ports)
}

func validateBindings(ports []Port) error {
	names := map[string]bool{}
	bindings := map[int]map[bool]string{}
	for _, p := range ports {
		if names[p.Name] {
			return fmt.Errorf("duplicate port %q", p.Name)
		}
		names[p.Name] = true
		if p.Port == 0 {
			continue
		}
		if bindings[p.Port] == nil {
			bindings[p.Port] = map[bool]string{}
		}
		udp := p.Protocol == "udp"
		if name, ok := bindings[p.Port][udp]; ok {
			return fmt.Errorf("ports %s and %s share binding %d", name, p.Name, p.Port)
		}
		bindings[p.Port][udp] = p.Name
	}
	return nil
}
