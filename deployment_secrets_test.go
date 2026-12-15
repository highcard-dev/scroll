package scroll

import (
	"testing"
)

const secretTestManifest = "name: test\ndesc: test\nversion: 1.0.0\napp_version: test\ncommands: { run: { procedures: [{image: busybox}] } }\n"

func TestSecretDeclarationsStayLiteral(t *testing.T) {
	t.Setenv("HOST_ONLY", "private-host-content\"\nunsafe")
	scroll, err := New().Parse([]byte(secretTestManifest + "secrets:\n  - name: FOO\n    description: '${HOST_ONLY}'\n    default: '${HOST_ONLY}'\n  - name: EMPTY\n    default: \"\"\n  - name: REQUIRED\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := New().Validate(scroll).Err(); err != nil {
		t.Fatal(err)
	}
	if scroll.Secrets[0].Description != "${HOST_ONLY}" || *scroll.Secrets[0].Default != "${HOST_ONLY}" || *scroll.Secrets[1].Default != "" {
		t.Fatal("declarations were rewritten")
	}

}

func TestRejectInvalidSecretDeclaration(t *testing.T) {
	for _, list := range []string{"null", "{}", "[null]", "[{name: DRUID_TOKEN}]", "[{name: A-B}]", "[{name: FOO}, {name: FOO}]", "[{name: FOO, default: null}]", "[{name: FOO, default: 42}]", "[{name: FOO, description: true}]", "[{name: FOO, name: BAR}]"} {
		raw := secretTestManifest + "secrets: " + list + "\n"
		scroll, err := New().Parse([]byte(raw))
		if err == nil {
			err = New().Validate(scroll).Err()
		}
		if err == nil {
			t.Errorf("accepted invalid declaration %s", list)
		}
	}
}
