package scroll

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content/file"
	"oras.land/oras-go/v2/content/memory"
	"oras.land/oras-go/v2/content/oci"
)

func game(t *testing.T, chunks string) (*Definition, fstest.MapFS) {
	t.Helper()
	data := []byte(`name: game
desc: Game
version: 1.0.0
app_version: "1"
ports: [{name: http, protocol: http, port: 8080, publicRoutes: [{path: {type: PathPrefix, value: /}}]}]
commands:
  start:
    run: persistent
    procedures:
      - image: node
        command: [node, /game/server.cjs]
        mounts: [{path: /game, volume: game}]
volumes:
  game:
    size: 1Gi
` + chunks)
	d, err := New().Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return d, fstest.MapFS{
		"scroll.yaml":                 {Data: data, Mode: 0644},
		"data/game/server.cjs":        {Data: []byte("node"), Mode: 0755},
		"data/game/public/index.html": {Data: []byte("ok"), Mode: 0644},
	}
}

func TestChunkSelection(t *testing.T) {
	for _, tc := range []struct {
		chunks        string
		layers        int
		warn, invalid bool
	}{
		{"", 2, true, false}, {"[]", 1, false, false}, {"[{path: .}]", 2, false, false},
		{"[{path: public}, {path: server.cjs}]", 3, false, false},
		{"[{path: missing}]", 1, true, false},
		{"[{path: public, chunks: [{path: '*.html'}]}]", 2, false, false},
		{"[{path: .}, {path: public}]", 0, false, true},
		{"[{path: ../escape}]", 0, false, true}, {"[{path: /etc}]", 0, false, true},
		{"[{path: 'C:\\foo'}]", 0, false, true},
	} {
		t.Run(tc.chunks, func(t *testing.T) {
			chunks := tc.chunks
			if chunks != "" {
				chunks = "    chunks: " + chunks + "\n"
			}
			d, src := game(t, chunks)
			raw, err := New().Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			again, err := New().Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			if (again.Volumes["game"].Chunks == nil) != (chunks == "") {
				t.Fatal("chunk presence changed")
			}
			p, err := New().Plan(t.Context(), d, src, PlanOptions{Strict: true})
			if err != nil {
				t.Fatal(err)
			}
			if tc.invalid != p.Diagnostics.HasErrors() {
				t.Fatalf("%+v", p.Diagnostics)
			}
			if !tc.invalid && (len(p.Layers) != tc.layers || (len(p.Diagnostics) > 0) != tc.warn) {
				t.Fatalf("%d layers: %+v", len(p.Layers), p.Diagnostics)
			}
		})
	}
}

func TestFrozenSelection(t *testing.T) {
	d, src := game(t, "")
	s := New()
	p, err := s.Plan(t.Context(), d, src, PlanOptions{})
	if err != nil {
		t.Fatal(err)
	}
	src["data/game/.env"] = &fstest.MapFile{Data: []byte("excluded")}
	p.Layers[1].Path = "../fake"
	store := memory.New()
	first, err := s.Pack(t.Context(), p, store, PackOptions{})
	if err != nil {
		t.Fatal(err)
	}
	next, err := s.Pack(t.Context(), p, memory.New(), PackOptions{})
	if err != nil || first.Digest != next.Digest {
		t.Fatal(next, err)
	}
	out := t.TempDir()
	if err = s.Extract(t.Context(), store, first, out, ExtractOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(out, "data/game/.env")); !os.IsNotExist(err) {
		t.Fatal("included new file")
	}
	src["data/game/server.cjs"].Data = []byte("edit")
	_, err = s.Pack(t.Context(), p, memory.New(), PackOptions{})
	var integrity *IntegrityError
	if !errors.As(err, &integrity) {
		t.Fatal(err)
	}
}

func TestSymlinkBoundary(t *testing.T) {
	d, src := game(t, "")
	src["data/game/link"] = &fstest.MapFile{Data: []byte("../../scroll.yaml"), Mode: os.ModeSymlink}
	if _, err := New().Plan(t.Context(), d, src, PlanOptions{}); err == nil {
		t.Fatal("accepted escaping symlink")
	}
}

func TestGatewayAccess(t *testing.T) {
	p := Port{Name: "web", Protocol: "http", Port: 80}
	for _, tc := range []struct {
		internal            bool
		method, kind, value string
		valid               bool
	}{
		{false, "", "PathPrefix", "/", true}, {true, "", "", "", true}, {true, "GET", "Exact", "/", false},
		{false, "GET", "Exact", "/", true}, {false, "POST", "PathPrefix", "/hooks", true}, {false, "GET", "PathPrefix", "/", true},
		{false, "TRACE", "Exact", "/foo", false}, {false, "GET", "Exact", "/../foo", false}, {false, "GET", "Exact", "/%2e", false},
	} {
		p.Internal = tc.internal
		p.PublicRoutes = nil
		if tc.kind != "" {
			p.PublicRoutes = []PublicRoute{{tc.method, RoutePath{tc.kind, tc.value}}}
		}
		if New().ValidatePort(p).HasErrors() == tc.valid {
			t.Fatalf("%+v", tc)
		}
	}
}

func TestArtifactExchange(t *testing.T) {
	dir := os.Getenv("SCROLL_EXCHANGE")
	if dir == "" {
		dir = t.TempDir()
	}
	store, err := oci.New(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := New()
	ctx := t.Context()
	if os.Getenv("SCROLL_READ_ONLY") == "" {
		d, src := game(t, "")
		root := t.TempDir()
		for n, f := range src {
			dst := filepath.Join(root, n)
			if err = os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(dst, f.Data, f.Mode); err != nil {
				t.Fatal(err)
			}
		}
		plan, err := s.Plan(ctx, d, os.DirFS(root), PlanOptions{Strict: true})
		if err != nil {
			t.Fatal(err)
		}
		desc, err := s.Pack(ctx, plan, store, PackOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err = store.Tag(ctx, desc, "fixture"); err != nil {
			t.Fatal(err)
		}
	}
	desc, err := store.Resolve(ctx, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	data, err := s.ReadFile(ctx, store, desc, "scroll.yaml")
	if err != nil || !strings.Contains(string(data), "/game/server.cjs") {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err = s.Extract(ctx, store, desc, dst, ExtractOptions{}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dst, "data/game/public/index.html")); err != nil || string(data) != "ok" {
		t.Fatal(string(data), err)
	}
}

func TestExistingORASArtifact(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "data/game"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "data/game/save"), []byte("world"), 0644); err != nil {
		t.Fatal(err)
	}
	store, err := file.New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	layer, err := store.Add(ctx, "data/game", string(ArtifactTypeScrollData), "data/game")
	if err != nil {
		t.Fatal(err)
	}
	desc, err := oras.PackManifest(ctx, store, oras.PackManifestVersion1_1, string(ArtifactTypeRuntimeRoot), oras.PackManifestOptions{Layers: []v1.Descriptor{layer}})
	if err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if err = New().Extract(ctx, store, desc, target, ExtractOptions{}); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(target, "data/game/save")); err != nil || string(b) != "world" {
		t.Fatal(string(b), err)
	}
}

func TestMetadataAndSnapshots(t *testing.T) {
	s := New()
	d, src := game(t, "    chunks: []\n")
	src["data/game/.env"] = &fstest.MapFile{Data: []byte("example")}
	p, err := s.Plan(t.Context(), d, src, PlanOptions{Mode: Snapshot})
	if err != nil || !p.Includes("data/game/.env") || len(p.Diagnostics) != 1 || p.Diagnostics[0].Code != "sensitive_file" {
		t.Fatal(p, err)
	}
	src["en-US.md"] = &fstest.MapFile{Data: []byte("English")}
	p, err = s.Plan(t.Context(), nil, src, PlanOptions{Mode: Category})
	if err != nil || len(p.Layers) != 1 || p.Layers[0].Path != "en-US.md" {
		t.Fatal(p, err)
	}
}

func TestOnlyNamedVolumes(t *testing.T) {
	svc := New()
	for _, src := range []string{"chunks: []", "chunks: null", "chunks: [{path: .}]"} {
		if _, err := svc.Parse([]byte(src)); err == nil {
			t.Fatalf("accepted %s", src)
		}
	}
	d, src := game(t, "")
	d.Volumes = nil
	for _, cmd := range d.Commands {
		for _, p := range cmd.Procedures {
			for i := range p.Mounts {
				p.Mounts[i].Volume = ""
			}
		}
	}
	if !svc.Validate(d).HasErrors() {
		t.Fatal("accepted unnamed mount")
	}
	d, src = game(t, "")
	src["data/unowned"] = &fstest.MapFile{Data: []byte("private")}
	plan, err := svc.Plan(t.Context(), d, src, PlanOptions{})
	if err != nil || !plan.Diagnostics.HasErrors() {
		t.Fatalf("undeclared file: %v %v", plan, err)
	}
}
