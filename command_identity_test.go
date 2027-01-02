package scroll

import (
	"strings"
	"testing"
)

func TestCommandIdentityValidation(t *testing.T) {
	for _, permission := range []string{"queue:read", "commands:run", "app:publish"} {
		if !ValidCommandPermission(permission) {
			t.Fatalf("known permission rejected: %s", permission)
		}
	}
	if ValidCommandPermission("owner:all") {
		t.Fatal("unknown permission accepted")
	}
	scroll, err := New().Parse([]byte("name: identity\ndesc: Identity fixture\nversion: 0.1.0\napp_version: 1.0\ncommands:\n  automation:\n    identity:\n      permissions: [owner:all]\n    procedures:\n      - image: busybox\n"))
	if err == nil {
		err = New().Validate(scroll).Err()
	}
	if err == nil || !strings.Contains(err.Error(), "unknown identity permission") {
		t.Fatalf("unknown permission was not rejected: %v", err)
	}
}

func TestPersistentCommandPermissions(t *testing.T) {
	for _, p := range []string{"storage:read", "storage:write", "ai:inference, storage:read, storage:write", "ai:inference", "commands:run", "queue:read", "app:create", "app:publish", "ai:inference, commands:run"} {
		scroll, err := New().Parse([]byte("name: identity\ndesc: Identity fixture\nversion: 0.1.0\napp_version: 1.0\ncommands:\n  agent:\n    run: persistent\n    identity:\n      permissions: [" + p + "]\n    procedures:\n      - image: busybox\n"))
		if err == nil {
			err = New().Validate(scroll).Err()
		}
		if (err == nil) != (p == "ai:inference" || p == "storage:read" || p == "storage:write" || p == "ai:inference, storage:read, storage:write") {
			t.Errorf("%s: %v", p, err)
		}
	}
}

func TestCreateIdentity(t *testing.T) {
	for _, tc := range []struct {
		identity string
		valid    bool
	}{
		{"permissions: [app:create]", true},
		{"permissions: [app:create, app:publish]", false},
		{"permissions: [app:create, app:create]", false},
		{"permissions: [app:create], app_id: 0ed58962-7633-403f-b88e-10639a9902ad", false},
	} {
		doc, err := New().Parse([]byte("name: creator\ndesc: Create app\nversion: 0.1.0\napp_version: 1.0\ncommands:\n  create:\n    run: once\n    identity: {" + tc.identity + "}\n    procedures:\n      - image: busybox\n"))
		if err == nil {
			err = New().Validate(doc).Err()
		}
		if (err == nil) != tc.valid {
			t.Errorf("%s: %v", tc.identity, err)
		}
	}
}
