package utils

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestValidateRepoName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"valid simple", "myapp", false},
		{"valid with dash", "my-app", false},
		{"valid with numbers", "app123", false},
		{"valid mixed", "my-app-123", false},
		{"empty", "", true},
		{"starts with dash", "-myapp", true},
		{"ends with dash", "myapp-", true},
		{"uppercase", "MyApp", true},
		{"contains dot", "my.app", true},
		{"too long", "this-is-a-very-long-repository-name-that-exceeds-the-maximum-allowed-length-of-63-characters", true},
		{"contains underscore", "my_app", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateRepoName(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateRepoName(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
		})
	}
}

func TestValidateNamespace(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"valid simple", "default", false},
		{"valid with dash", "my-namespace", false},
		{"valid with numbers", "ns123", false},
		{"empty", "", true},
		{"reserved kube-system", "kube-system", true},
		{"reserved kube-public", "kube-public", true},
		{"reserved kube-node-lease", "kube-node-lease", true},
		{"uppercase", "Default", true},
		{"starts with number", "123ns", false},
		{"too long", "this-is-a-very-long-namespace-name-that-exceeds-the-maximum-allowed-length-of-63-characters", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateNamespace(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateNamespace(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
		})
	}
}

func TestValidateProjectName(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"valid simple", "myproject", false},
		{"valid with dash", "my-project", false},
		{"valid with dot", "my.project", false},
		{"valid subdomain", "my.project.name", false},
		{"empty", "", true},
		{"uppercase", "MyProject", true},
		{"starts with dash", "-myproject", true},
		{"too long", "this-is-a-very-long-project-name-that-exceeds-the-maximum-allowed-length-of-253-characters-and-should-fail-validation-because-it-is-way-too-long", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateProjectName(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateProjectName(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
		})
	}
}

func TestIsPathTraversal(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		expect bool
	}{
		{"safe path", "myrepo", false},
		{"safe nested", "my/repo", false},
		{"dot dot", "..", true},
		{"dot slash", "./", true},
		{"parent dir", "../", true},
		{"hidden parent", "/..", true},
		{"windows style", "..\\", true},
		{"windows backslash", "\\..", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := IsPathTraversal(tt.input)
			if result != tt.expect {
				t.Errorf("IsPathTraversal(%q) = %v, want %v", tt.input, result, tt.expect)
			}
		})
	}
}

func TestValidateSafePath(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{"safe path", "myrepo", false},
		{"safe nested", "my/repo", false},
		{"path traversal", "../etc", true},
		{"path traversal hidden", "..hidden", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateSafePath(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ValidateSafePath(%q) error = %v, wantErr %v", tt.input, err, tt.wantErr)
			}
		})
	}
}

func TestCreateManiplacerProject(t *testing.T) {
	tmpDir := t.TempDir()

	err := CreateManiplacerProject(tmpDir)
	if err != nil {
		t.Fatalf("CreateManiplacerProject() error = %v", err)
	}

	// Check if .maniplacer file exists
	markerPath := filepath.Join(tmpDir, ManiplacerMarker)
	if _, err := os.Stat(markerPath); os.IsNotExist(err) {
		t.Errorf("CreateManiplacerProject() did not create %s file", ManiplacerMarker)
	}

	// Verify file permissions
	info, err := os.Stat(markerPath)
	if err != nil {
		t.Fatalf("Could not stat marker file: %v", err)
	}

	if runtime.GOOS != "windows" && info.Mode().Perm() != FilePermission {
		t.Errorf("Marker file permissions = %v, want %v", info.Mode().Perm(), FilePermission)
	}
}

func TestIsValidProject(t *testing.T) {
	tmpDir := t.TempDir()

	// Test with no marker file
	if IsValidProject() {
		t.Error("IsValidProject() returned true for directory without marker file")
	}

	// Test with valid marker file
	err := CreateManiplacerProject(tmpDir)
	if err != nil {
		t.Fatalf("CreateManiplacerProject() error = %v", err)
	}

	// Change to temp directory
	origDir, _ := os.Getwd()
	defer os.Chdir(origDir)
	os.Chdir(tmpDir)

	if !IsValidProject() {
		t.Error("IsValidProject() returned false for valid project")
	}
}

func TestCreateConfigFile(t *testing.T) {
	tests := []struct {
		name     string
		filetype string
		wantFile string
	}{
		{"json", FormatJSON, "config.json"},
		{"yaml", FormatYAML, "config.yaml"},
		{"yml", FormatYML, "config.yml"},
		{"unknown falls back to json", "toml", "config.json"},
		{"leading dot is tolerated", ".yaml", "config.yaml"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tmpDir := t.TempDir()

			if err := CreateConfigFile(tmpDir, tt.filetype); err != nil {
				t.Fatalf("CreateConfigFile() error = %v", err)
			}

			data, err := os.ReadFile(filepath.Join(tmpDir, tt.wantFile))
			if err != nil {
				t.Fatalf("could not read created config file: %v", err)
			}

			var config map[string]any
			if filepath.Ext(tt.wantFile) == ".json" {
				err = json.Unmarshal(data, &config)
			} else {
				err = yaml.Unmarshal(data, &config)
			}
			if err != nil {
				t.Fatalf("starter config is not parseable: %v", err)
			}

			for _, key := range []string{
				"name", "namespace", "image", "replicas", "containerPort",
				"servicePort", "configValue", "secretPlaceholder", "minReplicas",
				"maxReplicas", "cpuUtilization", "memoryUtilization", "gatewayName",
				"gatewayNamespace", "hostname", "pathPrefix", "healthPath",
			} {
				if _, ok := config[key]; !ok {
					t.Errorf("starter config is missing %q", key)
				}
			}
		})
	}
}

func TestPromptsShareInput(t *testing.T) {
	// Answers piped in together must reach successive prompts rather than being
	// buffered away by the first one.
	restore := SetInput(strings.NewReader("y\napi\nyes"))
	defer restore()

	if !ConfirmMessage("first?") {
		t.Error("ConfirmMessage() = false, want true for the first answer")
	}
	if got, err := Prompt("name? "); err != nil || got != "api" {
		t.Errorf("Prompt() = %q, %v; want %q", got, err, "api")
	}
	if !ConfirmMessage("last line without a newline?") {
		t.Error("ConfirmMessage() = false, want true for a final answer without a newline")
	}
	if _, err := Prompt("more? "); !errors.Is(err, io.EOF) {
		t.Errorf("Prompt() error = %v, want io.EOF once input is exhausted", err)
	}
	if ConfirmMessage("anything else?") {
		t.Error("ConfirmMessage() = true, want the default (no) once input is exhausted")
	}
}

func TestConfirmMessageAnswers(t *testing.T) {
	tests := map[string]bool{"y\n": true, "YES\n": true, " y \n": true, "n\n": false, "\n": false, "maybe\n": false}

	for answer, want := range tests {
		restore := SetInput(strings.NewReader(answer))
		if got := ConfirmMessage("continue?"); got != want {
			t.Errorf("ConfirmMessage() with %q = %v, want %v", answer, got, want)
		}
		restore()
	}
}

func TestCreateManiplacerProjectKeepsExistingMarker(t *testing.T) {
	tmpDir := t.TempDir()
	markerPath := filepath.Join(tmpDir, ManiplacerMarker)
	if err := os.WriteFile(markerPath, []byte(`{"author":"Real Author"}`), FilePermission); err != nil {
		t.Fatalf("could not write marker: %v", err)
	}

	if err := CreateManiplacerProject(tmpDir); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("CreateManiplacerProject() error = %v, want fs.ErrExist", err)
	}

	data, err := os.ReadFile(markerPath)
	if err != nil || string(data) != `{"author":"Real Author"}` {
		t.Errorf("marker = %q, %v; want it unchanged", data, err)
	}
}

func TestCreateConfigFileKeepsExistingConfig(t *testing.T) {
	tmpDir := t.TempDir()
	configPath := filepath.Join(tmpDir, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"name":"custom-app"}`), FilePermission); err != nil {
		t.Fatalf("could not write config: %v", err)
	}

	if err := CreateConfigFile(tmpDir, FormatJSON); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("CreateConfigFile() error = %v, want fs.ErrExist", err)
	}

	data, err := os.ReadFile(configPath)
	if err != nil || string(data) != `{"name":"custom-app"}` {
		t.Errorf("config = %q, %v; want it unchanged", data, err)
	}
}
