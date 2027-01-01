package scroll

// CommandIdentity is an opt-in permission request, never a credential.
type CommandIdentity struct {
	AppID       string   `yaml:"app_id,omitempty" json:"app_id,omitempty"`
	Permissions []string `yaml:"permissions" json:"permissions" jsonschema:"required,minItems=1,enum=commands:run,enum=queue:read,enum=app:create,enum=app:publish,enum=ai:inference,enum=storage:read,enum=storage:write"`
}

func ValidCommandPermission(p string) bool {
	return p == "storage:read" || p == "storage:write" || p == "ai:inference" || p == "commands:run" || p == "queue:read" || p == "app:create" || p == "app:publish"
}
