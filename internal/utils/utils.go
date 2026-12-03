package utils

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type ManiplacerProject struct {
	Version     string `json:"version"`
	Author      string `json:"author"`
	Description string `json:"description"`
}

// CreateManiplacerProject writes the project marker into path. It fails with an
// error wrapping fs.ErrExist if path is already a project, so an existing
// marker is never overwritten.
func CreateManiplacerProject(path string) error {
	config := ManiplacerProject{
		Version:     Version,
		Author:      "Your name",
		Description: "Some nice description",
	}
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	return writeNewFile(filepath.Join(path, ManiplacerMarker), data)
}

// writeNewFile creates path and writes data to it, failing with an error that
// wraps fs.ErrExist instead of replacing a file that is already there.
func writeNewFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, FilePermission)
	if err != nil {
		return err
	}

	if _, err := f.Write(data); err != nil {
		f.Close()
		os.Remove(path)
		return err
	}

	return f.Close()
}

func IsValidProject() bool {
	data, err := os.ReadFile(ManiplacerMarker)
	if err != nil {
		return false
	}

	var cfg ManiplacerProject
	if err := json.Unmarshal(data, &cfg); err != nil {
		return false
	}

	return true
}

// input is shared by every prompt. A reader per prompt would buffer ahead and
// swallow answers meant for later prompts when they are piped in together.
var input = bufio.NewReader(os.Stdin)

// SetInput makes prompts read from r instead of standard input and returns a
// function that restores the previous source. It exists for tests.
func SetInput(r io.Reader) (restore func()) {
	previous := input
	input = bufio.NewReader(r)
	return func() { input = previous }
}

// Prompt prints message and returns the next line of input with surrounding
// whitespace trimmed. A last line without a trailing newline is still returned;
// io.EOF is returned only when no input is left.
func Prompt(message string) (string, error) {
	fmt.Print(message)

	line, err := input.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		// Keep later output off the prompt line
		fmt.Println()
		return "", err
	}

	return strings.TrimSpace(line), nil
}

// ConfirmMessage asks a yes/no question that defaults to no. When there is no
// answer to read, such as when input is closed or piped answers run out, the
// default applies.
func ConfirmMessage(message string) bool {
	answer, err := Prompt(fmt.Sprintf("%s [y/N]: ", message))
	if err != nil {
		if !errors.Is(err, io.EOF) {
			fmt.Fprintf(os.Stderr, "Could not read input: %s\n", err)
		}
		return false
	}

	answer = strings.ToLower(answer)
	return answer == "y" || answer == "yes"
}

// starterConfig is the seed content written into a new repo's config file. An
// empty file is not valid JSON or a usable YAML mapping, so 'generate' would
// fail on it straight away; this gives a parseable document to build on.
const (
	starterConfigJSON = `{
  "name": "my-app",
  "namespace": "default",
  "image": "nginx:1.27-alpine",
  "replicas": 2,
  "containerPort": 8080,
  "servicePort": 80,
  "configValue": "development",
  "secretPlaceholder": "replace-at-render-time",
  "minReplicas": 2,
  "maxReplicas": 5,
  "cpuUtilization": 75,
  "memoryUtilization": 80,
  "gatewayName": "main-gateway",
  "gatewayNamespace": "default",
  "hostname": "my-app.example.com",
  "pathPrefix": "/",
  "healthPath": "/healthz"
}
`
	starterConfigYAML = `name: my-app
namespace: default
image: nginx:1.27-alpine
replicas: 2
containerPort: 8080
servicePort: 80
configValue: development
secretPlaceholder: replace-at-render-time
minReplicas: 2
maxReplicas: 5
cpuUtilization: 75
memoryUtilization: 80
gatewayName: main-gateway
gatewayNamespace: default
hostname: my-app.example.com
pathPrefix: /
healthPath: /healthz
`
)

// CreateConfigFile writes a starter config file of the given type (json, yaml or
// yml; anything else falls back to json) into path. An existing config file is
// left untouched and reported as an error.
func CreateConfigFile(path string, filetype string) error {
	filetype = strings.ToLower(strings.TrimPrefix(filetype, "."))

	content := starterConfigJSON
	switch filetype {
	case "yaml", "yml":
		content = starterConfigYAML
	default:
		filetype = "json"
	}

	configPath := filepath.Join(path, fmt.Sprintf("%s.%s", ConfigFileName, filetype))
	if err := writeNewFile(configPath, []byte(content)); err != nil {
		return fmt.Errorf("failed to create config file: %w", err)
	}

	return nil
}
