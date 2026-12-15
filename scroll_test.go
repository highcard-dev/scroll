package scroll

import (
	"encoding/json"
	"strings"
	"testing"

	"gopkg.in/yaml.v2"

	semver "github.com/Masterminds/semver/v3"
)

func TestProcedureDefaultsToContainer(t *testing.T) {
	procedure := &Procedure{
		Image:   "alpine:3.20",
		Command: []string{"echo", "hello"},
	}

	if procedure.Kind() != ProcedureTypeContainer {
		t.Fatalf("Kind() = %s, want %s", procedure.Kind(), ProcedureTypeContainer)
	}

	scroll := testScroll(t, procedure)
	if err := New().Validate(scroll).Err(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestReplicasBelongToTheFinalPersistentContainer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		run   RunMode
		count int32
		init  bool
		valid bool
	}{
		{name: "scaled to zero", run: RunModePersistent, valid: true},
		{name: "scaled up", run: RunModePersistent, count: 3, valid: true},
		{name: "negative", run: RunModePersistent, count: -1},
		{name: "finite", run: RunModeOnce, count: 1},
		{name: "init", run: RunModePersistent, count: 2, init: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scroll := testScroll(t, &Procedure{Image: "busybox", Replicas: &tc.count})
			command := scroll.Commands["start"]
			command.Run = tc.run
			if tc.init {
				command.Procedures = append(command.Procedures, &Procedure{Image: "busybox"})
			}
			if err := New().Validate(scroll).Err(); (err == nil) != tc.valid {
				t.Fatalf("Validate() = %v, want valid %t", err, tc.valid)
			}
		})
	}
}

func TestPrivateUIPackagePathValidation(t *testing.T) {
	valid := testScroll(t, &Procedure{Image: "alpine:3.20"})
	valid.Volumes = map[string]Volume{"game": {Size: "1Gi"}}
	valid.UI = &UIPackageDeclaration{Volume: "game", WASM: "private/dist/app.wasm"}
	if err := New().Validate(valid).Err(); err != nil {
		t.Fatalf("Validate() valid UI error = %v", err)
	}

	for _, invalidPath := range []string{"", "../private/app.wasm", "/public/app.wasm", "private/app.js"} {
		scroll := testScroll(t, &Procedure{Image: "alpine:3.20"})
		scroll.Volumes = map[string]Volume{"game": {Size: "1Gi"}}
		scroll.UI = &UIPackageDeclaration{Volume: "game", WASM: invalidPath}
		if err := New().Validate(scroll).Err(); err == nil {
			t.Fatalf("Validate() path %q error = nil", invalidPath)
		}
	}
}

func TestUIRequiresExistingBuildCommand(t *testing.T) {
	scroll := testScroll(t, &Procedure{Image: "alpine:3.20"})
	declaration := &UIPackageDeclaration{Volume: "game", WASM: "private/artifact.wasm"}
	scroll.Volumes = map[string]Volume{"game": {Size: "1Gi"}}
	scroll.UI = declaration
	if err := New().Validate(scroll).Err(); err != nil {
		t.Fatal(err)
	}
	declaration.BuildCommand = "missing"
	if err := New().Validate(scroll).Err(); err == nil {
		t.Fatal("accepted missing buildcommand")
	}
	declaration.BuildCommand = ""

}

func TestSignalProcedureValidation(t *testing.T) {
	scroll := testScroll(t, &Procedure{
		Type:   ProcedureTypeSignal,
		Target: "start",
		Signal: "SIGTERM",
	})

	if err := New().Validate(scroll).Err(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestUnsupportedProcedureFieldsRejected(t *testing.T) {
	for _, key := range []string{"mode", "wait", "data"} {
		if _, err := New().Parse([]byte("commands: {run: {procedures: [{image: alpine, " + key + ": value}]}}")); err == nil {
			t.Fatal(key)
		}
	}
}

func TestScrollValidateAllowsMissingServe(t *testing.T) {
	scroll := testScroll(t, &Procedure{
		Image:   "alpine:3.20",
		Command: []string{"true"},
	})
	scroll.Serve = ""

	if err := New().Validate(scroll).Err(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestScrollValidateRejectsUnknownServeCommand(t *testing.T) {
	scroll := testScroll(t, &Procedure{
		Image:   "alpine:3.20",
		Command: []string{"true"},
	})
	scroll.Serve = "missing"

	err := New().Validate(scroll).Err()
	if err == nil {
		t.Fatal("Validate() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "serve command missing is not defined") {
		t.Fatalf("Validate() error = %q, want missing serve command", err.Error())
	}
}

func TestScrollValidateAllowsDynamicTransportPorts(t *testing.T) {
	scroll := testScroll(t, &Procedure{
		Image:   "alpine:3.20",
		Command: []string{"true"},
	})
	scroll.Ports = []Port{
		{Name: "tcp", Protocol: "tcp"},
		{Name: "udp", Protocol: "udp"},
		{Name: "web", Protocol: "http", Port: 8080},
	}

	if err := New().Validate(scroll).Err(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}

func TestScrollValidateRejectsDynamicHTTPPorts(t *testing.T) {
	for _, protocol := range []string{"http", "https"} {
		t.Run(protocol, func(t *testing.T) {
			scroll := testScroll(t, &Procedure{
				Image:   "alpine:3.20",
				Command: []string{"true"},
			})
			scroll.Ports = []Port{{Name: "web", Protocol: protocol}}

			err := New().Validate(scroll).Err()
			if err == nil || !strings.Contains(err.Error(), "requires a fixed port") {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func testScroll(t *testing.T, procedure *Procedure) *Definition {
	t.Helper()
	version, err := semver.NewVersion("0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	return &Definition{
		Name:       "test-scroll",
		Desc:       "test scroll",
		Version:    version,
		AppVersion: "1.0.0",
		Serve:      "start",
		Commands: map[string]*CommandInstructionSet{
			"start": {
				Procedures: []*Procedure{procedure},
			},
		},
	}
}

func TestPortContract(t *testing.T) {
	for _, field := range []string{"visibility: public", "visibility: private", "access: public", "internal: null", "publicRoutes: [{method: null, path: {type: Exact, value: /}}]", "publicRoutes: [{method: '', path: {type: Exact, value: /}}]"} {
		if _, err := New().Parse([]byte("ports: [{name: api, protocol: http, port: 80, " + field + "}]")); err == nil {
			t.Errorf("accepted %s", field)
		}
	}
	p := Port{Name: "api", Protocol: "tcp", Internal: true}
	if !New().ValidatePort(p).HasErrors() {
		t.Fatal("dynamic internal port")
	}
	p.Port = 4191
	if err := New().ValidatePort(p).Err(); err != nil {
		t.Fatal(err)
	}
	def, err := New().Parse([]byte("ports: [{name: api, protocol: http, port: 80, publicRoutes: [{path: {type: PathPrefix, value: /}}]}]"))
	if err != nil {
		t.Fatal(err)
	}
	data, err := New().Marshal(def)
	if err != nil || strings.Contains(string(data), "method:") {
		t.Fatalf("%s %v", data, err)
	}
}

func TestLegacyUIDeclarationsRequireRebuild(t *testing.T) {
	for _, source := range []string{
		"wasm: private/app.wasm\nopenui: private/app.openui\n",
		"wasm: private/app.wasm\nopenui: \"\"\n",
	} {
		var declaration UIPackageDeclaration
		if err := yaml.Unmarshal([]byte(source), &declaration); err == nil || !strings.Contains(err.Error(), "rebuild with --document") {
			t.Fatalf("legacy YAML accepted: %v", err)
		}
	}
	var declaration UIPackageDeclaration
	if err := json.Unmarshal([]byte(`{"wasm":"private/app.wasm","openui":"private/app.openui"}`), &declaration); err == nil {
		t.Fatal("legacy JSON accepted")
	}
}
