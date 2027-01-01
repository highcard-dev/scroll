package scroll

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	semver "github.com/Masterminds/semver/v3"
)

type RunMode string

const (
	RunModeAlways     RunMode = "always"     //default
	RunModeOnce       RunMode = "once"       //runs only once
	RunModeRestart    RunMode = "restart"    //restarts on failure
	RunModePersistent RunMode = "persistent" //restarts on failure and on program restart
)

type Chunks struct {
	Name       string    `yaml:"name" json:"name"`
	Path       string    `yaml:"path" json:"path"`
	SkipUpdate bool      `yaml:"skip_update,omitempty" json:"skip_update,omitempty"`
	Chunks     []*Chunks `yaml:"chunks,omitempty" json:"chunks,omitempty"`
}

type Port struct {
	RequestTimeoutSeconds *int32        `yaml:"requestTimeoutSeconds,omitempty" json:"requestTimeoutSeconds,omitempty" jsonschema:"minimum=1,maximum=600"`
	MCPPath               string        `yaml:"mcpPath,omitempty" json:"mcpPath,omitempty" jsonschema:"pattern=^/[a-zA-Z0-9._/-]*$,maxLength=1024"`
	PublicRoutes          []PublicRoute `yaml:"publicRoutes,omitempty" json:"publicRoutes,omitempty"`
	Internal              bool          `yaml:"internal,omitempty" json:"internal,omitempty"`
	Port                  int           `yaml:"port" json:"port"`
	Protocol              string        `yaml:"protocol" json:"protocol" jsonschema:"enum=http,enum=https,enum=tcp,enum=udp,enum=mcp"`
	Name                  string        `yaml:"name" json:"name"`
	Description           string        `yaml:"description,omitempty" json:"description,omitempty"`
}

type Definition struct {
	Secrets     []SecretDeclaration               `yaml:"secrets,omitempty" json:"secrets,omitempty"`
	Name        string                            `yaml:"name" json:"name"`
	Desc        string                            `yaml:"desc" json:"desc"`
	PullChannel map[string]string                 `yaml:"pull_channel,omitempty" json:"pull_channel,omitempty"`
	Version     *semver.Version                   `yaml:"version" json:"version"`
	AppVersion  string                            `yaml:"app_version" json:"app_version"` //don't make this a semver, it's not allways
	Serve       string                            `yaml:"serve,omitempty" json:"serve,omitempty"`
	Ports       []Port                            `yaml:"ports,omitempty" json:"ports,omitempty"`
	Commands    map[string]*CommandInstructionSet `yaml:"commands" json:"commands"`

	Volumes map[string]Volume     `yaml:"volumes,omitempty" json:"volumes,omitempty"`
	UI      *UIPackageDeclaration `yaml:"ui,omitempty" json:"ui,omitempty"`
}

type Volume struct {
	Size   string    `yaml:"size" json:"size"`
	Chunks []*Chunks `yaml:"chunks,omitempty" json:"chunks,omitempty"`
}

// Storage quantities follow decimal SI, binary SI or decimal exponent syntax.
// Parse the grammar without linking the cluster client into local publishers.
var quantity = regexp.MustCompile(`^\+?([0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[numkMGTPE]|[KMGTPE]i|[eE]([+-]?[0-9]+))?$`)

func positiveQuantity(value string) bool {
	parts := quantity.FindStringSubmatch(value)
	if parts == nil || !strings.ContainsAny(parts[1], "123456789") {
		return false
	}
	if parts[2] != "" {
		_, err := strconv.ParseInt(parts[2], 10, 32)
		return err == nil
	}
	return true
}

var volumeNamePattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func ValidVolumeName(name string) bool {
	return volumeNamePattern.MatchString(name)
}

type UIPackageDeclaration struct {
	Volume       string        `yaml:"volume" json:"volume"`
	BuildCommand string        `yaml:"buildcommand,omitempty" json:"buildcommand,omitempty"`
	WASM         string        `yaml:"wasm" json:"wasm"`
	Assets       []string      `yaml:"assets,omitempty" json:"assets,omitempty"`
	Appearance   *UIAppearance `yaml:"appearance,omitempty" json:"appearance,omitempty"`
}

// UIAppearance is App-level branding applied by an owner when publishing a bundle.
type UIAppearance struct {
	AccentColor string `yaml:"accentColor,omitempty" json:"accentColor,omitempty"`
	Icon        string `yaml:"icon,omitempty" json:"icon,omitempty"`
	Wallpaper   string `yaml:"wallpaper,omitempty" json:"wallpaper,omitempty"`
}

var accentColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func (appearance UIAppearance) Validate() error {
	if appearance.AccentColor != "" && !accentColorPattern.MatchString(appearance.AccentColor) {
		return fmt.Errorf("ui.appearance.accentColor must be a six-digit hex color")
	}
	for _, image := range []struct{ field, file string }{
		{"icon", appearance.Icon}, {"wallpaper", appearance.Wallpaper},
	} {
		if image.file != "" && (!fs.ValidPath(image.file) || strings.ContainsRune(image.file, '\\') ||
			!strings.EqualFold(path.Ext(image.file), ".png")) {
			return fmt.Errorf("ui.appearance.%s must be a relative PNG path", image.field)
		}
	}
	return nil
}

// Legacy pairs cannot be interpreted as self-contained UI artifacts.
func (d *UIPackageDeclaration) UnmarshalYAML(unmarshal func(interface{}) error) error {
	var fields map[string]interface{}
	if err := unmarshal(&fields); err != nil {
		return err
	}
	if _, legacy := fields["openui"]; legacy {
		return fmt.Errorf("ui.openui is no longer supported; rebuild with --document and declare only wasm")
	}
	type plain UIPackageDeclaration
	return unmarshal((*plain)(d))
}

func (d *UIPackageDeclaration) UnmarshalJSON(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	if _, legacy := fields["openui"]; legacy {
		return fmt.Errorf("ui.openui is no longer supported; rebuild with --document and declare only wasm")
	}
	type plain UIPackageDeclaration
	return json.Unmarshal(data, (*plain)(d))
}

type ProcedureType string

const (
	ProcedureTypeContainer ProcedureType = "container"
	ProcedureTypeSignal    ProcedureType = "signal"
)

const ProcedureRuntimeWasmtime = "wasmtime"

type Procedure struct {
	Runtime                 string          `yaml:"runtime,omitempty" json:"runtime,omitempty"`
	RuntimeMCPSigningSecret string          `yaml:"-" json:"-"`
	RuntimeAISecret         string          `yaml:"-" json:"-"`
	RuntimeWorkload         bool            `yaml:"-" json:"-"`
	Readiness               *ReadinessProbe `yaml:"readiness,omitempty" json:"readiness,omitempty" jsonschema:"Optional application readiness check on the final serving container."`
	RuntimeSecretName       string          `yaml:"-" json:"-"`
	RuntimeSecretKeys       []string        `yaml:"-" json:"-"`

	Type          ProcedureType     `yaml:"type,omitempty" json:"type,omitempty" jsonschema:"Procedure kind; omitted means container."`
	Id            *string           `yaml:"id,omitempty" json:"id,omitempty" jsonschema:"Optional unique procedure identifier, not name. Omission uses command.index."`
	IgnoreFailure bool              `yaml:"ignore_failure" json:"ignore_failure"`
	Image         string            `yaml:"image,omitempty" json:"image,omitempty" jsonschema:"Container image, required for container procedures."`
	Replicas      *int32            `yaml:"replicas,omitempty" json:"replicas,omitempty" jsonschema:"Desired StatefulSet pod count on the final container of a persistent command. Defaults to one. Docker runs one replica and warns if another count is requested."`
	Command       []string          `yaml:"command,omitempty" json:"command,omitempty" jsonschema:"Executable and arguments as a string array, not a command string. For shell syntax, explicitly invoke sh -c."`
	WorkingDir    string            `yaml:"working_dir,omitempty" json:"working_dir,omitempty"`
	Env           map[string]string `yaml:"env,omitempty" json:"env,omitempty" jsonschema:"Environment variables as a string-to-string map."`
	ExpectedPorts []ExpectedPort    `yaml:"expectedPorts,omitempty" json:"expectedPorts,omitempty" jsonschema:"References existing deployment port names; this does not declare or expose new ports."`
	Mounts        []Mount           `yaml:"mounts,omitempty" json:"mounts,omitempty" jsonschema:"Mount deployment data into a container; sub_path is relative to deployment data, not a host path."`
	Target        string            `yaml:"target,omitempty" json:"target,omitempty" jsonschema:"Existing procedure identifier to signal; required for signal procedures."`
	Signal        string            `yaml:"signal,omitempty" json:"signal,omitempty" jsonschema:"Signal to send, e.g. SIGTERM; required for signal procedures."`
	TTY           bool              `yaml:"tty,omitempty" json:"tty,omitempty"`
}

func (p *Procedure) Kind() ProcedureType {
	if p.Type == "" {
		return ProcedureTypeContainer
	}
	return p.Type
}

func (p *Procedure) IsContainer() bool {
	return p.Kind() == ProcedureTypeContainer
}

func (p *Procedure) IsSignal() bool {
	return p.Kind() == ProcedureTypeSignal
}

func ProcedureName(commandName string, idx int, procedure *Procedure) string {
	name := fmt.Sprintf("%s.%d", commandName, idx)
	if procedure != nil && procedure.Id != nil {
		name = *procedure.Id
	}
	return name
}

func (p *Procedure) hasContainerFields() bool {
	return p.Image != "" ||
		len(p.Command) > 0 ||
		p.WorkingDir != "" ||
		len(p.Env) > 0 ||
		len(p.ExpectedPorts) > 0 ||
		len(p.Mounts) > 0 ||
		p.TTY
}

type Mount struct {
	Volume   string `yaml:"volume" json:"volume"`
	Path     string `yaml:"path" json:"path"`
	SubPath  string `yaml:"sub_path,omitempty" json:"sub_path,omitempty"`
	ReadOnly bool   `yaml:"read_only,omitempty" json:"read_only,omitempty"`
}

type ExpectedPort struct {
	Name             string `yaml:"name" json:"name"`
	KeepAliveTraffic string `yaml:"keepAliveTraffic,omitempty" json:"keepAliveTraffic,omitempty"`
}

type TrafficThreshold struct {
	Bytes  uint64
	Window time.Duration
}

var trafficThresholdPattern = regexp.MustCompile(`(?i)^([0-9]+)(b|kb|mb|gb)/(.+)$`)

func ParseKeepAliveTraffic(value string) (*TrafficThreshold, error) {
	if value == "" {
		return nil, nil
	}
	matches := trafficThresholdPattern.FindStringSubmatch(strings.TrimSpace(value))
	if len(matches) != 4 {
		return nil, fmt.Errorf("invalid keepAliveTraffic %q, expected format like 10kb/5m", value)
	}
	amount, err := strconv.ParseUint(matches[1], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("invalid keepAliveTraffic amount %q: %w", matches[1], err)
	}
	switch strings.ToLower(matches[2]) {
	case "kb":
		amount *= 1000
	case "mb":
		amount *= 1000 * 1000
	case "gb":
		amount *= 1000 * 1000 * 1000
	}
	window, err := time.ParseDuration(matches[3])
	if err != nil || window <= 0 {
		return nil, fmt.Errorf("invalid keepAliveTraffic window %q", matches[3])
	}
	return &TrafficThreshold{Bytes: amount, Window: window}, nil
}

type CommandInstructionSet struct {
	RestartOnUpdate *bool            `yaml:"restart_on_update,omitempty" json:"restart_on_update,omitempty"`
	Identity        *CommandIdentity `yaml:"identity,omitempty" json:"identity,omitempty"`
	Procedures      []*Procedure     `yaml:"procedures" json:"procedures" jsonschema:"One or more procedures. Container procedures require image; signal procedures require target and signal."`
	Needs           []string         `yaml:"needs,omitempty" json:"needs,omitempty" jsonschema:"Existing command names to schedule as dependencies."`
	Run             RunMode          `yaml:"run,omitempty" json:"run,omitempty" jsonschema:"Scheduling mode, NOT a shell command. Omitted means always; persistent survives daemon restart."`
}

func (sc *Definition) validate() error {
	if sc == nil {
		return fmt.Errorf("definition is required")
	}
	if sc.Name == "" {
		return fmt.Errorf("scroll name is required")
	}
	if sc.Desc == "" {
		return fmt.Errorf("scroll description is required")
	}
	if sc.Version == nil {
		return fmt.Errorf("scroll version is required")
	}
	if sc.AppVersion == "" {
		return fmt.Errorf("scroll app_version is required")
	}
	if len(sc.Commands) == 0 {
		return fmt.Errorf("scroll commands are required")
	}
	if sc.Serve != "" {
		if _, ok := sc.Commands[sc.Serve]; !ok {
			return fmt.Errorf("scroll serve command %s is not defined", sc.Serve)
		}
	}
	for name, volume := range sc.Volumes {
		if !ValidVolumeName(name) {
			return fmt.Errorf("invalid volume name %q", name)
		}
		if !positiveQuantity(volume.Size) {
			return fmt.Errorf("invalid size for volume %q", name)
		}
	}
	if ui := sc.UI; ui != nil {
		if ui.BuildCommand != "" && sc.Commands[ui.BuildCommand] == nil {
			return fmt.Errorf("unknown UI build command %q", ui.BuildCommand)
		}
		if _, exists := sc.Volumes[ui.Volume]; !exists {
			return fmt.Errorf("unknown UI volume %q", ui.Volume)
		}

		if path.Ext(ui.WASM) != ".wasm" {
			return fmt.Errorf("ui.wasm must point to a WASM entry point")
		}
		if ui.Appearance != nil {
			if err := ui.Appearance.Validate(); err != nil {
				return err
			}
		}
		seen := map[string]bool{}
		for _, name := range append([]string{ui.WASM}, ui.Assets...) {
			if !fs.ValidPath(name) || name == "." || seen[name] || strings.ContainsRune(name, '\\') {
				return fmt.Errorf("invalid or duplicate UI file %q", name)
			}
			seen[name] = true
		}
	}

	if err := dependencies(sc.Commands); err != nil {
		return err
	}
	ids := make(map[string]bool)
	if err := validateBindings(sc.Ports, false); err != nil {
		return err
	}
	portsByName := make(map[string]bool, len(sc.Ports))
	for _, port := range sc.Ports {

		if portsByName[port.Name] {
			return fmt.Errorf("duplicate port %q", port.Name)
		}
		if port.Name != "" {
			portsByName[port.Name] = true
		}
	}
	secretKeys := make(map[string]bool, len(sc.Secrets))
	for _, d := range sc.Secrets {
		if !ValidSecretKey(d.Name) || secretKeys[d.Name] {
			return fmt.Errorf("invalid, reserved or duplicate secret name %q", d.Name)
		}
		if d.Default != nil && strings.ContainsRune(*d.Default, 0) {
			return fmt.Errorf("default for %s contains NUL", d.Name)
		}
		secretKeys[d.Name] = true
	}
	for cmd, cis := range sc.Commands {
		if cmd == "" {
			return fmt.Errorf("command name is required")
		}
		if cis == nil {
			return fmt.Errorf("command instruction set is required")
		}
		switch cis.Run {
		case "", RunModePersistent, RunModeOnce, RunModeAlways, RunModeRestart:
		default:
			return fmt.Errorf("invalid run mode %q", cis.Run)
		}
		if cis.Identity != nil {
			if cis.Run == RunModePersistent && (cis.Identity.AppID != "" || len(cis.Procedures) != 1) {
				return fmt.Errorf("persistent command identity requires one procedure and no app id")
			}
			if len(cis.Identity.Permissions) == 0 {
				return fmt.Errorf("command identity requires at least one permission")
			}
			for _, permission := range cis.Identity.Permissions {
				if cis.Run == RunModePersistent && permission != "ai:inference" && permission != "storage:read" && permission != "storage:write" {
					return fmt.Errorf("persistent command identity permits only inference and storage")
				}
				if permission == "app:create" && (cis.Identity.AppID != "" || len(cis.Identity.Permissions) != 1) {
					return fmt.Errorf("app:create requires a dedicated command identity without app_id")
				}
				if !ValidCommandPermission(permission) {
					return fmt.Errorf("command %s requests unknown identity permission %q", cmd, permission)
				}
			}
		}
		if len(cis.Procedures) == 0 {
			return fmt.Errorf("command procedures are required")
		}
		for idx, p := range cis.Procedures {
			if p == nil {
				return fmt.Errorf("procedure is required")
			}
			if p.Runtime != "" && (p.Runtime != ProcedureRuntimeWasmtime || !p.IsContainer()) {
				return fmt.Errorf("unsupported runtime %q", p.Runtime)
			}
			if p.Replicas != nil {
				if cis.Run != RunModePersistent || idx != len(cis.Procedures)-1 || !p.IsContainer() {
					return fmt.Errorf("replicas requires the final container procedure of a persistent command")
				}
				if *p.Replicas < 0 {
					return fmt.Errorf("replicas cannot be negative")
				}
			}
			if p.Readiness != nil {
				if cis.Run != RunModePersistent || idx != len(cis.Procedures)-1 || p.IsSignal() {
					return fmt.Errorf("readiness requires the final serving container of a persistent command")
				}
				if _, err := p.Readiness.Resolve(p, sc.Ports); err != nil {
					return fmt.Errorf("command %s: %w", cmd, err)
				}

			}
			switch p.Kind() {
			case ProcedureTypeContainer:
				for key := range p.Env {
					if secretKeys[key] {
						return fmt.Errorf("procedure env conflicts with deployment secret %s", key)
					}
				}
				if p.Image == "" {
					return fmt.Errorf("container procedure image is required")
				}
				if p.Target != "" || p.Signal != "" {
					return fmt.Errorf("container procedure cannot set target or signal; use type: signal")
				}
				mountPaths := map[string]bool{}
				for _, mount := range p.Mounts {
					if _, exists := sc.Volumes[mount.Volume]; !exists {
						return fmt.Errorf("mount %s references undeclared volume %q", mount.Path, mount.Volume)
					}

					if mount.Path == "" {
						return fmt.Errorf("mount path is required")
					}
					if !path.IsAbs(mount.Path) || strings.Contains(mount.Path, "\\") {
						return fmt.Errorf("mount path %s must be absolute", mount.Path)
					}
					if mountPaths[mount.Path] {
						return fmt.Errorf("mount path %s is duplicated", mount.Path)
					}
					mountPaths[mount.Path] = true
					if mount.SubPath == "" {
						continue
					}
					if strings.ContainsAny(mount.SubPath, "\\:") || path.IsAbs(mount.SubPath) {
						return fmt.Errorf("mount sub_path %s must be relative", mount.SubPath)
					}
					clean := path.Clean(mount.SubPath)
					if clean == ".." || strings.HasPrefix(clean, "../") {
						return fmt.Errorf("mount sub_path %s escapes runtime root", mount.SubPath)
					}
				}
				for _, expectedPort := range p.ExpectedPorts {
					if expectedPort.Name == "" {
						return fmt.Errorf("expected port name is required")
					}
					if !portsByName[expectedPort.Name] {
						return fmt.Errorf("expected port %s is not defined in top-level ports", expectedPort.Name)
					}
					if _, err := ParseKeepAliveTraffic(expectedPort.KeepAliveTraffic); err != nil {
						return err
					}
				}
			case ProcedureTypeSignal:
				if p.Target == "" {
					return fmt.Errorf("signal procedure target is required")
				}
				if p.Signal == "" {
					return fmt.Errorf("signal procedure signal is required")
				}
				if p.hasContainerFields() {
					return fmt.Errorf("signal procedure cannot set container fields")
				}
			default:
				return fmt.Errorf("unsupported procedure type %q", p.Type)
			}
			if p.Id == nil {
				continue
			}
			if _, ok := ids[*p.Id]; ok {
				return fmt.Errorf("procedure id %s is not unique", *p.Id)
			}
			ids[*p.Id] = true
		}
	}
	return nil
}

const ScrollDataDir = "data"

var scrollFiles = map[string]ArtifactType{
	"update":                            ArtifactTypeScrollFs,
	"scroll.yaml":                       ArtifactTypeScrollFs,
	"public":                            ArtifactTypeScrollFs,
	"private":                           ArtifactTypeScrollFs,
	"packet_handler":                    ArtifactTypeScrollFs,
	"scroll-config.yml.scroll_template": ArtifactTypeScrollFs,
	"data":                              ArtifactTypeScrollData,
	".meta":                             ArtifactTypeScrollFs,
}

func validatePort(port Port) error {
	if !portIdentifier.MatchString(port.Name) {
		return fmt.Errorf("invalid port name %q", port.Name)
	}
	switch port.Protocol {
	case "tcp", "udp", "http", "https", "mcp":
	default:
		return fmt.Errorf("invalid protocol %q", port.Protocol)
	}

	if seconds := port.RequestTimeoutSeconds; seconds != nil && (port.Transport() != "http" || port.Internal || *seconds < 1 || *seconds > 600) {
		return fmt.Errorf("port %s requestTimeoutSeconds requires an exposed HTTP transport and 1 to 600 seconds", port.Name)
	}
	if port.MCPPath != "" && (port.Protocol != "mcp" || !canonicalPath(port.MCPPath) || len(port.MCPPath) > 1024) {
		return fmt.Errorf("invalid mcpPath on %s", port.Name)
	}
	if port.Internal && port.Port == 0 {
		return fmt.Errorf("internal port %s requires a fixed port", port.Name)
	}
	protocol := port.Transport()
	if port.Port == 0 && (protocol == "http" || protocol == "https") {
		return fmt.Errorf("port %s uses %s and requires a fixed port", port.Name, protocol)
	}
	return validateAccess(port)
}
