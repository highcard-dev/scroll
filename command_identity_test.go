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
	for _, p := range []string{"storage:read", "storage:write", "ai:inference, storage:read, storage:write", "ai:inference", "commands:run", "queue:read", "app:publish", "ai:inference, commands:run"} {
		scroll, err := New().Parse([]byte("name: identity\ndesc: Identity fixture\nversion: 0.1.0\napp_version: 1.0\ncommands:\n  agent:\n    run: persistent\n    identity:\n      permissions: [" + p + "]\n    procedures:\n      - image: busybox\n"))
		if err == nil {
			err = New().Validate(scroll).Err()
		}
		if (err == nil) != (p == "ai:inference" || p == "storage:read" || p == "storage:write" || p == "ai:inference, storage:read, storage:write") {
			t.Errorf("%s: %v", p, err)
		}
	}
}
