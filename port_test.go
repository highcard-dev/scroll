package scroll

import "testing"

func TestValidateFixedPorts(t *testing.T) {
	tests := []struct {
		name  string
		ports []Port
	}{
		{name: "unsafe name", ports: []Port{{Name: "../ssh", Port: 2222, Protocol: "tcp"}}},
		{name: "dynamic", ports: []Port{{Name: "ssh", Protocol: "tcp"}}},
		{name: "protocol", ports: []Port{{Name: "ssh", Port: 2222, Protocol: "smtp"}}},
		{name: "duplicate name", ports: []Port{{Name: "ssh", Port: 2222, Protocol: "tcp"}, {Name: "ssh", Port: 2223, Protocol: "tcp"}}},
		{name: "duplicate binding", ports: []Port{{Name: "ssh", Port: 2222, Protocol: "tcp"}, {Name: "shell", Port: 2222, Protocol: "tcp"}}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := ValidateFixedPorts(test.ports); err == nil {
				t.Fatal("expected validation error")
			}
		})
	}
	if err := ValidateFixedPorts([]Port{{Name: "ssh", Port: 2222, Protocol: "tcp"}}); err != nil {
		t.Fatal(err)
	}
}

func TestMCP(t *testing.T) {
	p := Port{Name: "tools", Protocol: "mcp", Port: 8000}
	if path, public := p.MCPEndpoint(); path != "/mcp" || public || p.Transport() != "http" {
		t.Fatal(p)
	}
	for _, v := range []string{"a", "/../path", "//host", "/a/", "/a//b", "/a/./b", "/x?y", "/x#z", "/%2f", "/m cp", "/a\\b"} {
		p.MCPPath = v
		if validatePort(p) == nil {
			t.Errorf("accepted %q", v)
		}
	}
	p.MCPPath = "/api/mcp"
	for _, tc := range []struct {
		method, kind, path string
		want               bool
	}{
		{"GET", "Exact", "/health", false}, {"GET", "Exact", "/api/mcp", false}, {"POST", "Exact", "/api/mcp", true}, {"", "Exact", "/api/mcp", true}, {"", "PathPrefix", "/", true}, {"POST", "PathPrefix", "/api", true}, {"POST", "PathPrefix", "/ap", false}, {"POST", "Exact", "/api", false},
	} {
		p.PublicRoutes = []PublicRoute{{Method: tc.method, Path: RoutePath{Type: tc.kind, Value: tc.path}}}
		if path, got := p.MCPEndpoint(); path != p.MCPPath || got != tc.want {
			t.Error(tc)
		}
	}
	p.PublicRoutes = nil
	p.Internal = true
	if path, public := p.MCPEndpoint(); path == "" || public {
		t.Fatal(p)
	}
	q := Port{Name: "other", Protocol: "mcp", Port: 8001}
	if err := ValidateFixedPorts([]Port{p, q}); err != nil {
		t.Fatal(err)
	}
	for _, proto := range []string{"mcp", "http", "https", "tcp"} {
		q.Protocol = proto
		q.Port = p.Port
		if ValidateFixedPorts([]Port{p, q}) == nil {
			t.Error(proto)
		}
	}
	p.Protocol = "http"
	if validatePort(p) == nil {
		t.Fatal("mcpPath on HTTP")
	}
	if validatePort(Port{Name: "dynamic", Protocol: "mcp"}) == nil {
		t.Fatal("dynamic")
	}
	for _, v := range []string{"null", "''"} {
		if _, err := New().Parse([]byte("ports: [{name: a, protocol: mcp, port: 80, mcpPath: " + v + "}]")); err == nil {
			t.Error(v)
		}
	}
}

func TestExistingPortAliases(t *testing.T) {
	ports := []Port{{Name: "main", Port: 26900, Protocol: "udp"}, {Name: "query", Port: 26900, Protocol: "udp"}}
	if err := validateBindings(ports, false); err != nil {
		t.Fatal(err)
	}
	ports[0].Protocol = "http"
	ports[1].Protocol = "mcp"
	if validateBindings(ports, false) == nil {
		t.Fatal("MCP shares a TCP listener")
	}
}

func TestRequestTimeout(t *testing.T) {
	for _, tc := range []struct {
		protocol string
		internal bool
		seconds  int32
		valid    bool
	}{
		{"http", false, 1, true}, {"http", false, 600, true}, {"mcp", false, 300, true},
		{"http", false, 0, false}, {"http", false, -1, false}, {"http", false, 601, false},
		{"tcp", false, 30, false}, {"udp", false, 30, false}, {"https", false, 30, false}, {"http", true, 30, false},
	} {
		p := Port{Name: "gateway", Port: 8000, Protocol: tc.protocol, Internal: tc.internal, RequestTimeoutSeconds: &tc.seconds}
		if err := ValidateFixedPorts([]Port{p}); (err == nil) != tc.valid {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}
