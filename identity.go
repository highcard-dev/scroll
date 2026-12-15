package scroll

// CommandIdentity is an opt-in permission request, never a credential.
type CommandIdentity struct {
	AppID       string   `yaml:"app_id,omitempty" json:"app_id,omitempty"`
	Permissions []string `yaml:"permissions" json:"permissions"`
}

func ValidCommandPermission(p string) bool {
	return p == "commands:run" || p == "queue:read" || p == "app:publish"
}
