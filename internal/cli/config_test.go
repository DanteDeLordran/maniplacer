package cli

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dantedelordran/maniplacer/internal/utils"
	"github.com/spf13/cobra"
)

func TestDetectConfigFormat(t *testing.T) {
	tests := []struct {
		name     string
		filename string
		expect   ConfigFormat
	}{
		{"json file", "config.json", FormatJSON},
		{"yaml file", "config.yaml", FormatYAML},
		{"yml file", "config.yml", FormatYML},
		{"unknown extension", "config.txt", FormatJSON},
		{"no extension", "config", FormatJSON},
		{"uppercase", "config.JSON", FormatJSON},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := DetectConfigFormat(tt.filename)
			if result != tt.expect {
				t.Errorf("DetectConfigFormat(%q) = %v, want %v", tt.filename, result, tt.expect)
			}
		})
	}
}

func TestConfigLoader_LoadConfig_JSON(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	configData := map[string]any{
		"name":      "test-app",
		"namespace": "production",
		"replicas":  3,
	}

	content, _ := json.MarshalIndent(configData, "", "  ")
	if err := os.WriteFile(configPath, content, 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	loader := &ConfigLoader{
		FilePath: configPath,
		Format:   FormatJSON,
	}

	result, err := loader.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}

	if result["name"] != "test-app" {
		t.Errorf("Expected name = 'test-app', got %v", result["name"])
	}

	if result["namespace"] != "production" {
		t.Errorf("Expected namespace = 'production', got %v", result["namespace"])
	}

	if replicas, ok := result["replicas"].(float64); !ok || replicas != 3 {
		t.Errorf("Expected replicas = 3, got %v", result["replicas"])
	}
}

func TestConfigLoader_LoadConfig_YAML(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yaml")

	configData := `
name: test-app
namespace: staging
replicas: 5
`
	if err := os.WriteFile(configPath, []byte(configData), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	loader := &ConfigLoader{
		FilePath: configPath,
		Format:   FormatYAML,
	}

	result, err := loader.LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}

	if result["name"] != "test-app" {
		t.Errorf("Expected name = 'test-app', got %v", result["name"])
	}

	if result["namespace"] != "staging" {
		t.Errorf("Expected namespace = 'staging', got %v", result["namespace"])
	}

	// YAML parses numbers as interface{}, check with type assertion
	replicas := result["replicas"]
	if replicas == nil {
		t.Errorf("Expected replicas to exist")
	}
}

func TestConfigLoader_LoadConfig_InvalidJSON(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")

	if err := os.WriteFile(configPath, []byte("{invalid json}"), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	loader := &ConfigLoader{
		FilePath: configPath,
		Format:   FormatJSON,
	}

	_, err := loader.LoadConfig()
	if err == nil {
		t.Error("Expected error for invalid JSON, got nil")
	}
}

func TestConfigLoader_LoadConfig_InvalidYAML(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.yaml")

	if err := os.WriteFile(configPath, []byte("invalid: yaml: :"), 0644); err != nil {
		t.Fatalf("Failed to write config file: %v", err)
	}

	loader := &ConfigLoader{
		FilePath: configPath,
		Format:   FormatYAML,
	}

	_, err := loader.LoadConfig()
	if err == nil {
		t.Error("Expected error for invalid YAML, got nil")
	}
}

func TestConfigLoader_LoadConfig_NonExistent(t *testing.T) {
	loader := &ConfigLoader{
		FilePath: "/non/existent/path/config.json",
		Format:   FormatJSON,
	}

	_, err := loader.LoadConfig()
	if err == nil {
		t.Error("Expected error for non-existent file, got nil")
	}
}

func TestValidateConfig(t *testing.T) {
	tests := []struct {
		name    string
		config  map[string]any
		wantErr bool
	}{
		{"valid config", map[string]any{"key": "value"}, false},
		{"empty config", map[string]any{}, true},
		{"nil config", nil, true},
		{"multiple keys", map[string]any{"key1": "value1", "key2": "value2"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateConfig(tt.config)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateConfig() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestAutoDetectConfigFormat(t *testing.T) {
	tmpDir := t.TempDir()

	// Test JSON detection
	jsonPath := filepath.Join(tmpDir, "config.json")
	jsonContent := `{"name": "test"}`
	if err := os.WriteFile(jsonPath, []byte(jsonContent), 0644); err != nil {
		t.Fatalf("Failed to write JSON file: %v", err)
	}

	format, err := AutoDetectConfigFormat(jsonPath)
	if err != nil {
		t.Fatalf("AutoDetectConfigFormat() error = %v", err)
	}
	if format != FormatJSON {
		t.Errorf("AutoDetectConfigFormat() JSON = %v, want %v", format, FormatJSON)
	}

	// Test YAML detection
	yamlPath := filepath.Join(tmpDir, "config.yaml")
	yamlContent := "name: test"
	if err := os.WriteFile(yamlPath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("Failed to write YAML file: %v", err)
	}

	format, err = AutoDetectConfigFormat(yamlPath)
	if err != nil {
		t.Fatalf("AutoDetectConfigFormat() error = %v", err)
	}
	if format != FormatYAML {
		t.Errorf("AutoDetectConfigFormat() YAML = %v, want %v", format, FormatYAML)
	}
}

func TestDiscoverConfig(t *testing.T) {
	for _, ext := range []ConfigFormat{FormatJSON, FormatYAML, FormatYML} {
		for _, stem := range []string{"config", "config.production"} {
			name := stem + "." + string(ext)
			t.Run(name, func(t *testing.T) {
				dir := t.TempDir()
				content := "name: web\n"
				if ext == FormatJSON {
					content = `{"name":"web"}`
				}
				path := writeTemplate(t, dir, name, content)
				got, err := discoverConfig(dir, "", "")
				if err != nil || got.FilePath != path || got.Format != ext {
					t.Fatalf("discovered %+v, %v; want %s in %s format", got, err, path, ext)
				}
				data, err := got.LoadConfig()
				if err != nil || data["name"] != "web" {
					t.Fatalf("loaded %v, %v", data, err)
				}
			})
		}
	}
}

func TestConfigSelection(t *testing.T) {
	tests := []struct {
		name                  string
		files                 []string
		namespace, path       string
		format                ConfigFormat
		answer, want, wantErr string
	}{
		{name: "generic before environments", files: []string{"config.json", "config.dev.yaml", "config.prod.yaml"}, want: "config.json"},
		{name: "environment before generic or format", files: []string{"config.json", "config.dev.yaml"}, namespace: "dev", format: FormatJSON, want: "config.dev.yaml"},
		{name: "no match uses generic", files: []string{"config.json", "config.dev.yaml"}, namespace: "prod", want: "config.json"},
		{name: "no match never picks another environment", files: []string{"config.dev.yaml"}, namespace: "prod"},
		{name: "format within chosen environment", files: []string{"config.dev.yaml", "config.dev.yml"}, format: FormatYML, want: "config.dev.yml"},
		{name: "ambiguity across environments even with format", files: []string{"config.dev.json", "config.prod.yaml"}, format: FormatYAML, wantErr: "multiple config environments (dev, prod)"},
		{name: "generic format preference", files: []string{"config.yml", "config.json"}, format: FormatYML, want: "config.yml"},
		{name: "generic format prompt", files: []string{"config.yml", "config.json"}, answer: "2\n", want: "config.yml"},
		{name: "environment format prompt", files: []string{"config.dev.json", "config.dev.yml"}, answer: "1\n", want: "config.dev.json"},
		{name: "exact file before namespace match", files: []string{"config.prod.json", "config.dev.json"}, namespace: "prod", path: "config.dev.json", want: "config.dev.json"},
		{name: "arbitrary explicit path", files: []string{"settings", "config.json"}, path: "settings", want: "settings"},
		{name: "missing explicit path", files: []string{"config.yml"}, path: "missing.yml", wantErr: "missing.yml"},
		{name: "unsupported format", files: []string{"config.json"}, format: "xml", wantErr: "unsupported format"},
		{name: "ignore unrelated files", files: []string{"custom.prod.yml", "config.dev.txt"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, file := range tt.files {
				writeTemplate(t, dir, file, `{"name":"web"}`)
			}
			t.Cleanup(utils.SetInput(strings.NewReader(tt.answer)))
			got, err := selectConfig(dir, tt.path, tt.namespace, tt.format)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("selectConfig() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			want := tt.want
			if want != "" {
				want = filepath.Join(dir, want)
			}
			if err != nil || got.FilePath != want {
				t.Fatalf("selectConfig() = %q, %v; want %q", got.FilePath, err, want)
			}
		})
	}
}

func TestResolveConfigNamespace(t *testing.T) {
	tests := []struct {
		name, file, flag string
		field            any
		want, wantErr    string
	}{
		{"explicit default overrides both", "config.prod.json", "default", "dev", "default", ""},
		{"explicit override of non-string", "config.yml", "staging", 5, "staging", ""},
		{"filename only", "config.prod.yml", "", nil, "prod", ""},
		{"matching field", "config.prod.json", "", "prod", "prod", ""},
		{"generic config", "config.json", "", "staging", "staging", ""},
		{"custom filename", "settings.prod.yml", "", "dev", "dev", ""},
		{"fallback", "config.yaml", "", nil, "default", ""},
		{"empty field", "config.yml", "", "", "default", ""},
		{"conflicting field", "config.prod.yaml", "", "dev", "", "filename namespace \"prod\" conflicts with config namespace \"dev\""},
		{"non-string", "config.yaml", "", 5, "", "must be a string"},
		{"invalid field", "config.yml", "", "../dev", "", "invalid namespace"},
		{"invalid suffix", "config.Prod.yaml", "", nil, "", "invalid namespace"},
		{"reserved suffix", "config.kube-public.json", "", nil, "", "reserved"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveConfigNamespace(tt.flag, tt.file, map[string]any{"namespace": tt.field})
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("resolveConfigNamespace() error = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Fatalf("resolveConfigNamespace() = %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func runConfigCommand(cmd *cobra.Command, args ...string) error {
	cmd.SetArgs(args)
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	return cmd.Execute()
}

func TestGenerateAndApplyResolveSameTarget(t *testing.T) {
	root := chdirToProject(t)
	repo := filepath.Join(root, "app")
	// A valid apply preflight should advance as far as client initialization.
	// Always isolate that step from the user's real kubeconfig.
	t.Setenv("KUBECONFIG", writeTemplate(t, t.TempDir(), "kubeconfig", "invalid: ["))
	for _, ns := range []string{"production", "staging", "default"} {
		dir := filepath.Join(repo, "templates", ns)
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		writeTemplate(t, dir, ns+".yaml", serviceTemplate)
	}
	config := writeTemplate(t, repo, "config.production.yaml", "name: from-production-config\n")
	writeTemplate(t, repo, "config.staging.yml", "name: from-staging-config\n")
	writeTemplate(t, repo, "config.json", `{"namespace":"production","name":"from-generic-config"}`)
	tests := []struct {
		name, ns, resourceName string
		flags                  []string
	}{
		{"generic config field", "production", "from-generic-config", nil},
		{"relative config", "production", "from-production-config", []string{"-c", "config.production.yaml"}},
		{"absolute config and explicit override", "staging", "from-production-config", []string{"-c", config, "-n", "staging"}},
		{"namespace selects config", "staging", "from-staging-config", []string{"-n", "staging"}},
		{"explicit default overrides generic field", "default", "from-generic-config", []string{"-n", "default"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := runConfigCommand(newGenerateCmd(), append([]string{"-r", "app"}, tt.flags...)...); err != nil {
				t.Fatal(err)
			}
			history := filepath.Join(repo, "manifests", tt.ns)
			version, err := getLatestManifest(history)
			if err != nil {
				t.Fatal(err)
			}
			manifest := tt.ns + ".yaml"
			got := readFile(t, filepath.Join(version, manifest))
			if !strings.Contains(got, "namespace: "+tt.ns) || !strings.Contains(got, "name: "+tt.resourceName) {
				t.Fatalf("generated manifest used the wrong config or namespace:\n%s", got)
			}

			args := append([]string{"app"}, tt.flags...)
			if err := runConfigCommand(newApplyCmd(), args...); err == nil || !strings.Contains(err.Error(), "error initializing Kubernetes client") {
				t.Fatalf("apply preflight error = %v, want to reach the isolated kubeconfig", err)
			}
			writeTemplate(t, version, manifest, strings.Replace(got, "namespace: "+tt.ns, "namespace: elsewhere", 1))
			err = runConfigCommand(newApplyCmd(), args...)
			if err == nil || !strings.Contains(err.Error(), `target namespace is "`+tt.ns+`"`) {
				t.Fatalf("apply error = %v, want to reject the edited manifest for %s", err, tt.ns)
			}
			latest, err := getLatestManifest(history)
			if err != nil || latest != version {
				t.Fatalf("apply changed the latest version: %s, %v", latest, err)
			}
		})
	}
	writeTemplate(t, repo, "config.production.yaml", "namespace: staging\n")
	if err := runConfigCommand(newApplyCmd(), "app", "-c", "config.production.yaml"); err == nil || !strings.Contains(err.Error(), "conflicts with config namespace") {
		t.Fatalf("apply accepted edited config: %v", err)
	}
}

func TestApplyWithoutConfigUsesManifestHistory(t *testing.T) {
	root := chdirToProject(t)
	t.Setenv("KUBECONFIG", writeTemplate(t, t.TempDir(), "kubeconfig", "invalid: ["))
	for _, ns := range []string{"default", "staging"} {
		dir := filepath.Join(root, "app", "manifests", ns, "2024-01-15_14-30-45")
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		writeTemplate(t, dir, "legacy.yaml", "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: legacy, namespace: elsewhere}\n")
		args := []string{"app"}
		if ns != "default" {
			args = append(args, "-n", ns)
		}
		err := runConfigCommand(newApplyCmd(), args...)
		if err == nil || !strings.Contains(err.Error(), `target namespace is "`+ns+`"`) {
			t.Fatalf("apply error = %v, want a preflight check of %s history", err, ns)
		}
	}
	if err := runConfigCommand(newGenerateCmd(), "-r", "app"); err == nil || !strings.Contains(err.Error(), "no configuration file found") {
		t.Fatalf("generate without a config: %v", err)
	}
}
