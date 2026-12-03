package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// writeTemplate writes a template file into a temp dir and returns its path.
func writeTemplate(t *testing.T, dir, name, content string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		t.Fatalf("could not write template: %v", err)
	}

	return path
}

// render renders content as a template for the "staging" namespace.
func render(t *testing.T, content string, data map[string]any, strict bool) (string, error) {
	t.Helper()

	path := writeTemplate(t, t.TempDir(), "manifest.yaml", content)
	out, err := renderTemplate(path, "manifest.yaml", data, strict, "staging")
	return string(out), err
}

func TestRenderTemplateStrictRejectsMissingKey(t *testing.T) {
	if _, err := render(t, "name: {{ .doesNotExist }}\n", map[string]any{"name": "myapp"}, true); err == nil {
		t.Fatal("renderTemplate() error = nil, want an error for the missing key")
	}
}

func TestRenderTemplateLenientAllowsMissingKey(t *testing.T) {
	out, err := render(t, "name: {{ .doesNotExist }}\n", map[string]any{}, false)
	if err != nil {
		t.Fatalf("renderTemplate() error = %v, want nil in lenient mode", err)
	}
	if !strings.Contains(out, "<no value>") {
		t.Errorf("lenient render = %q, want it to contain %q", out, "<no value>")
	}
}

func TestRenderTemplateRendersConfig(t *testing.T) {
	out, err := render(t, "kind: Service\nmetadata:\n  name: {{ .name }}\n", map[string]any{"name": "myapp"}, true)
	if err != nil {
		t.Fatalf("renderTemplate() error = %v", err)
	}
	if !strings.Contains(out, "name: myapp") {
		t.Errorf("rendered manifest = %q, want it to contain %q", out, "name: myapp")
	}
}

func TestRenderTemplateStrictRejectsInvalidYAML(t *testing.T) {
	if _, err := render(t, "kind: Service\n  name: {{ .name }}\n\tbad: indent\n", map[string]any{"name": "myapp"}, true); err == nil {
		t.Fatal("renderTemplate() error = nil, want an error for output that is not valid YAML")
	}
}

func TestRenderTemplateStrictRejectsInvalidLaterDocument(t *testing.T) {
	_, err := render(t, "kind: Service\nmetadata: {name: a}\n---\nbroken: [\n", map[string]any{}, true)
	if err == nil {
		t.Fatal("renderTemplate() error = nil, want an error for the malformed second document")
	}
	if !strings.Contains(err.Error(), "document 2") {
		t.Errorf("renderTemplate() error = %q, want it to name document 2", err)
	}
}

func TestRenderTemplateStrictRejectsOtherNamespace(t *testing.T) {
	content := "kind: Service\nmetadata:\n  name: a\n  namespace: staging\n---\nkind: ConfigMap\nmetadata:\n  name: b\n  namespace: production\n"

	_, err := render(t, content, map[string]any{}, true)
	if err == nil {
		t.Fatal("renderTemplate() error = nil, want an error for a resource in another namespace")
	}
	for _, want := range []string{"document 2", `"production"`, `"staging"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("renderTemplate() error = %q, want it to contain %s", err, want)
		}
	}
}

func TestRenderTemplateAllowsTargetOrMissingNamespace(t *testing.T) {
	content := "kind: Service\nmetadata:\n  name: a\n  namespace: {{ .namespace }}\n---\nkind: ClusterRole\nmetadata:\n  name: b\n"

	if _, err := render(t, content, map[string]any{"namespace": "staging"}, true); err != nil {
		t.Fatalf("renderTemplate() error = %v", err)
	}
}

func TestTemplateData(t *testing.T) {
	tests := []struct {
		name     string
		config   map[string]any
		explicit bool
		want     string
		wantErr  string
	}{
		{"explicit flag overrides config", map[string]any{"namespace": "default"}, true, "staging", ""},
		{"matching config", map[string]any{"namespace": "staging"}, false, "staging", ""},
		{"config without namespace", map[string]any{"name": "web"}, false, "staging", ""},
		{"empty config namespace", map[string]any{"namespace": ""}, false, "staging", ""},
		{"conflicting config", map[string]any{"namespace": "production"}, false, "", "--namespace production"},
		{"non-string namespace", map[string]any{"namespace": 3}, false, "", "must be a string"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original, hadNamespace := tt.config["namespace"]

			data, err := templateData(tt.config, "staging", tt.explicit)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("templateData() error = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("templateData() error = %v", err)
			}

			if data["namespace"] != tt.want {
				t.Errorf("templateData() namespace = %v, want %q", data["namespace"], tt.want)
			}
			if got, ok := tt.config["namespace"]; ok != hadNamespace || got != original {
				t.Errorf("templateData() changed the config's namespace to %v", got)
			}
		})
	}
}

const (
	serviceTemplate   = "apiVersion: v1\nkind: Service\nmetadata:\n  name: {{ .name }}\n  namespace: {{ .namespace }}\n"
	configMapTemplate = "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: {{ .name }}-config\n"
)

// newGeneration lays out a repo with the given templates for the "staging"
// namespace and returns options that generate from it.
func newGeneration(t *testing.T, templates map[string]string) generateOptions {
	t.Helper()

	repo := t.TempDir()
	templateDir := filepath.Join(repo, "templates", "staging")
	if err := os.MkdirAll(templateDir, 0755); err != nil {
		t.Fatalf("could not create template dir: %v", err)
	}
	for name, content := range templates {
		writeTemplate(t, templateDir, name, content)
	}

	return generateOptions{
		TemplateDir: templateDir,
		OutputDir:   filepath.Join(repo, "manifests", "staging"),
		StagingRoot: filepath.Join(repo, "manifests", stagingDirName),
		Namespace:   "staging",
		Data:        map[string]any{"name": "web", "namespace": "staging"},
		Strict:      true,
		Now:         time.Now,
		Out:         io.Discard,
	}
}

// dirNames returns the names of the entries in dir, or nil if it doesn't exist.
func dirNames(t *testing.T, dir string) []string {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatalf("could not read %s: %v", dir, err)
	}

	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func readFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("could not read %s: %v", path, err)
	}
	return string(data)
}

func TestGenerateManifestsPublishesEveryTemplateTogether(t *testing.T) {
	opts := newGeneration(t, map[string]string{"service.yaml": serviceTemplate, "configmap.yaml": configMapTemplate})

	versionDir, err := generateManifests(context.Background(), opts)
	if err != nil {
		t.Fatalf("generateManifests() error = %v", err)
	}

	if got, want := dirNames(t, versionDir), []string{"configmap.yaml", "service.yaml"}; !slices.Equal(got, want) {
		t.Errorf("published files = %v, want %v", got, want)
	}
	if !strings.Contains(readFile(t, filepath.Join(versionDir, "service.yaml")), "namespace: staging") {
		t.Error("service.yaml was not rendered with the target namespace")
	}

	latest, err := getLatestManifest(opts.OutputDir)
	if err != nil || latest != versionDir {
		t.Errorf("getLatestManifest() = %q, %v; want %q", latest, err, versionDir)
	}
	if leftovers := dirNames(t, opts.StagingRoot); len(leftovers) != 0 {
		t.Errorf("staging directory still holds %v", leftovers)
	}
}

func TestGenerateManifestsFailureKeepsPreviousVersion(t *testing.T) {
	opts := newGeneration(t, map[string]string{"service.yaml": serviceTemplate, "configmap.yaml": configMapTemplate})

	first, err := generateManifests(context.Background(), opts)
	if err != nil {
		t.Fatalf("first generateManifests() error = %v", err)
	}

	writeTemplate(t, opts.TemplateDir, "configmap.yaml", "name: {{ .missingValue }}\n")
	opts.Data = map[string]any{"name": "web-v2", "namespace": "staging"}

	if _, err := generateManifests(context.Background(), opts); err == nil {
		t.Fatal("second generateManifests() error = nil, want an error for the broken template")
	}

	if got, want := dirNames(t, opts.OutputDir), []string{filepath.Base(first)}; !slices.Equal(got, want) {
		t.Errorf("versions after failed run = %v, want only %v", got, want)
	}
	latest, err := getLatestManifest(opts.OutputDir)
	if err != nil || latest != first {
		t.Errorf("getLatestManifest() = %q, %v; want the previous version %q", latest, err, first)
	}
	if got := readFile(t, filepath.Join(first, "service.yaml")); strings.Contains(got, "web-v2") {
		t.Errorf("failed run changed the previous version: %q", got)
	}
	if leftovers := dirNames(t, opts.StagingRoot); len(leftovers) != 0 {
		t.Errorf("staging directory still holds %v", leftovers)
	}
}

func TestGenerateManifestsSameInstantDoesNotMerge(t *testing.T) {
	opts := newGeneration(t, map[string]string{"service.yaml": serviceTemplate, "configmap.yaml": configMapTemplate})

	// Both runs first ask for the same instant; the clock only moves on once
	// the second run finds that name taken.
	instant := time.Date(2026, 12, 2, 18, 9, 3, 0, time.UTC)
	calls := 0
	opts.Now = func() time.Time {
		calls++
		if calls <= 2 {
			return instant
		}
		return instant.Add(time.Microsecond)
	}

	first, err := generateManifests(context.Background(), opts)
	if err != nil {
		t.Fatalf("first generateManifests() error = %v", err)
	}

	opts.Data = map[string]any{"name": "web-v2", "namespace": "staging"}
	second, err := generateManifests(context.Background(), opts)
	if err != nil {
		t.Fatalf("second generateManifests() error = %v", err)
	}

	if first == second {
		t.Fatalf("both runs published to %s", first)
	}
	for dir, name := range map[string]string{first: "web", second: "web-v2"} {
		for _, file := range []string{"service.yaml", "configmap.yaml"} {
			got := readFile(t, filepath.Join(dir, file))
			if !strings.Contains(got, "name: "+name) || (name == "web" && strings.Contains(got, "web-v2")) {
				t.Errorf("%s in %s = %q, want only output from the run that rendered %q", file, filepath.Base(dir), got, name)
			}
		}
	}

	latest, err := getLatestManifest(opts.OutputDir)
	if err != nil || latest != second {
		t.Errorf("getLatestManifest() = %q, %v; want the later version %q", latest, err, second)
	}
}

func TestGenerateManifestsDryRunWritesNothing(t *testing.T) {
	opts := newGeneration(t, map[string]string{"service.yaml": serviceTemplate})
	opts.DryRun = true

	versionDir, err := generateManifests(context.Background(), opts)
	if err != nil {
		t.Fatalf("generateManifests() error = %v", err)
	}
	if versionDir != "" {
		t.Errorf("generateManifests() = %q, want no version for a dry run", versionDir)
	}

	for _, dir := range []string{opts.OutputDir, opts.StagingRoot} {
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("dry run created %s", dir)
		}
	}
}

func TestGenerateManifestsCancelledWritesNothing(t *testing.T) {
	opts := newGeneration(t, map[string]string{"service.yaml": serviceTemplate})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := generateManifests(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("generateManifests() error = %v, want context.Canceled", err)
	}
	if versions := dirNames(t, opts.OutputDir); len(versions) != 0 {
		t.Errorf("cancelled run published %v", versions)
	}
}

func TestGenerateManifestsRejectsNamespaceWithoutTemplates(t *testing.T) {
	opts := newGeneration(t, nil)
	if err := os.Mkdir(filepath.Join(opts.TemplateDir, "nested"), 0755); err != nil {
		t.Fatalf("could not create nested dir: %v", err)
	}

	if _, err := generateManifests(context.Background(), opts); err == nil {
		t.Fatal("generateManifests() error = nil, want an error when there are no templates")
	}
	if versions := dirNames(t, opts.OutputDir); len(versions) != 0 {
		t.Errorf("generation without templates published %v", versions)
	}
}
