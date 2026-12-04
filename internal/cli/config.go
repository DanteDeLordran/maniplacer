package cli

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dantedelordran/maniplacer/internal/utils"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

type ConfigFormat string

const (
	FormatJSON ConfigFormat = "json"
	FormatYAML ConfigFormat = "yaml"
	FormatYML  ConfigFormat = "yml"
)

type ConfigLoader struct {
	FilePath string
	Format   ConfigFormat
}

func (cl *ConfigLoader) LoadConfig() (map[string]any, error) {
	content, err := os.ReadFile(cl.FilePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file '%s': %w", cl.FilePath, err)
	}

	var config map[string]any

	switch cl.Format {
	case FormatJSON:
		if err := json.Unmarshal(content, &config); err != nil {
			return nil, fmt.Errorf("failed to parse JSON config file '%s': %w", cl.FilePath, err)
		}
	case FormatYAML, FormatYML:
		if err := yaml.Unmarshal(content, &config); err != nil {
			return nil, fmt.Errorf("failed to parse YAML config file '%s': %w", cl.FilePath, err)
		}
	default:
		return nil, fmt.Errorf("unsupported config format: %s", cl.Format)
	}

	return config, nil
}

func DetectConfigFormat(filePath string) ConfigFormat {
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".json":
		return FormatJSON
	case ".yaml":
		return FormatYAML
	case ".yml":
		return FormatYML
	default:
		return FormatJSON // Default fallback
	}
}

// promptForConfigChoice asks the user to choose between multiple config files
func promptForConfigChoice(candidates []ConfigLoader) (ConfigLoader, error) {
	fmt.Printf("\nMultiple configuration files found:\n")
	for i, candidate := range candidates {
		fmt.Printf("  %d) %s\n", i+1, filepath.Base(candidate.FilePath))
	}

	input, err := utils.Prompt(fmt.Sprintf("\nPlease choose which config file to use (1-%d): ", len(candidates)))
	if err != nil {
		return ConfigLoader{}, fmt.Errorf("failed to read user input: %w", err)
	}

	choice, err := strconv.Atoi(input)
	if err != nil {
		return ConfigLoader{}, fmt.Errorf("invalid input '%s': please enter a number", input)
	}

	if choice < 1 || choice > len(candidates) {
		return ConfigLoader{}, fmt.Errorf("invalid choice %d: please choose between 1 and %d", choice, len(candidates))
	}

	selected := candidates[choice-1]
	fmt.Printf("Selected: %s\n", filepath.Base(selected.FilePath))

	return selected, nil
}

// AutoDetectConfigFormat attempts to detect format by parsing the file content
func AutoDetectConfigFormat(filePath string) (ConfigFormat, error) {
	content, err := os.ReadFile(filePath)
	if err != nil {
		return "", fmt.Errorf("failed to read file for format detection: %w", err)
	}

	// Try JSON first
	var jsonTest map[string]any
	if err := json.Unmarshal(content, &jsonTest); err == nil {
		return FormatJSON, nil
	}

	// Try YAML
	var yamlTest map[string]any
	if err := yaml.Unmarshal(content, &yamlTest); err == nil {
		return FormatYAML, nil
	}

	// If both fail, default to extension-based detection
	return DetectConfigFormat(filePath), nil
}

func ValidateConfig(config map[string]any) error {
	if len(config) == 0 {
		return fmt.Errorf("configuration file is empty or contains no valid data")
	}
	return nil
}

const manifestConfigHelp = `Use --config to select a file by absolute path or relative to the repository.
Otherwise, -n prefers config.<namespace>.{json,yaml,yml}, then a generic
config.{json,yaml,yml}. Without -n, a generic config takes priority. If only
environment configs exist, select the environment with -n or -c when there are several.
If multiple files qualify for that environment or generic config, choose one at the prompt.

The namespace comes from an explicit -n, the filename suffix, the config's namespace
field, or default, in that order. A suffix and field that disagree require an explicit -n.`

func addConfigFlag(cmd *cobra.Command) {
	cmd.Flags().StringP("config", "c", "", "Config file path (relative to the repository or absolute)")
}

// configFilename recognizes the generic and environment-specific repository filenames.
// An empty format means the name has no role in discovery or namespace inference.
func configFilename(name string) (namespace string, format ConfigFormat) {
	ext := filepath.Ext(name)
	format = ConfigFormat(strings.TrimPrefix(ext, "."))
	switch format {
	case FormatJSON, FormatYAML, FormatYML:
	default:
		return "", ""
	}
	stem := strings.TrimSuffix(name, ext)
	if stem == "config" {
		return "", format
	}
	if namespace, ok := strings.CutPrefix(stem, "config."); ok && namespace != "" {
		return namespace, format
	}
	return "", ""
}

// discoverConfig chooses the environment before considering the format. A zero
// loader means the repository has no config applicable to this target.
func discoverConfig(repoDir, namespace string, preferred ConfigFormat) (ConfigLoader, error) {
	entries, err := os.ReadDir(repoDir)
	if err != nil {
		return ConfigLoader{}, fmt.Errorf("could not read repository: %w", err)
	}
	groups := make(map[string][]ConfigLoader)
	for _, entry := range entries {
		ns, format := configFilename(entry.Name())
		if format != "" && !entry.IsDir() {
			groups[ns] = append(groups[ns], ConfigLoader{
				FilePath: filepath.Join(repoDir, entry.Name()),
				Format:   format,
			})
		}
	}

	candidates := groups[""]
	if matching := groups[namespace]; len(matching) > 0 {
		candidates = matching
	} else if namespace == "" && len(groups) > 0 {
		environments := slices.Sorted(maps.Keys(groups))
		if len(environments) > 1 {
			return ConfigLoader{}, fmt.Errorf("multiple config environments (%s); select one with --namespace or --config", strings.Join(environments, ", "))
		}
		candidates = groups[environments[0]]
	}
	if len(candidates) == 0 {
		return ConfigLoader{}, nil
	}
	if preferred != "" {
		for _, candidate := range candidates {
			if candidate.Format == preferred {
				return candidate, nil
			}
		}
		fmt.Printf("Warning: Preferred config format '%s' not found, auto-detecting...\n", preferred)
	}
	if len(candidates) == 1 {
		return candidates[0], nil
	}
	return promptForConfigChoice(candidates)
}

func selectConfig(repoDir, path, namespace string, format ConfigFormat) (ConfigLoader, error) {
	switch format {
	case "", FormatJSON, FormatYAML, FormatYML:
	default:
		return ConfigLoader{}, fmt.Errorf("unsupported format %q; use json, yaml or yml", format)
	}
	if path == "" {
		return discoverConfig(repoDir, namespace, format)
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(repoDir, path)
	}
	if err := utils.ValidateSafePath(path); err != nil {
		return ConfigLoader{}, err
	}
	if format == "" {
		var err error
		format, err = AutoDetectConfigFormat(path)
		if err != nil {
			return ConfigLoader{}, err
		}
	}
	return ConfigLoader{FilePath: path, Format: format}, nil
}

func resolveConfigNamespace(explicit, path string, config map[string]any) (string, error) {
	if explicit != "" {
		// resolveRepoTarget has already validated the explicit override.
		return explicit, nil
	}
	ns, _ := configFilename(filepath.Base(path))
	field, ok := config["namespace"].(string)
	if !ok && config["namespace"] != nil {
		return "", fmt.Errorf("%s: config value 'namespace' must be a string", path)
	}
	if ns == "" {
		ns = field
	} else if field != "" && ns != field {
		return "", fmt.Errorf("%s: filename namespace %q conflicts with config namespace %q; set --namespace to override", path, ns, field)
	}
	if ns == "" {
		ns = utils.DefaultNamespace
	}
	if err := utils.ValidateNamespace(ns); err != nil {
		return "", fmt.Errorf("%s: invalid namespace %q: %w", path, ns, err)
	}
	return ns, nil
}

// loadManifestConfig resolves the target namespace and returns the template values.
// With no applicable config it leaves the flag/default target in place and returns
// nil values, allowing apply to operate on a repository containing only manifests.
func (t *target) loadManifestConfig(cmd *cobra.Command, format ConfigFormat) (map[string]any, error) {
	path, err := cmd.Flags().GetString("config")
	if err != nil {
		return nil, err
	}
	if path == "" && cmd.Flags().Changed("config") {
		return nil, fmt.Errorf("--config requires a file path")
	}
	var explicit string
	if cmd.Flags().Changed("namespace") {
		explicit = t.Namespace
	}
	loader, err := selectConfig(t.RepoPath(), path, explicit, format)
	if err != nil || loader.FilePath == "" {
		return nil, err
	}
	values, err := loader.LoadConfig()
	if err != nil {
		return nil, err
	}
	if err := ValidateConfig(values); err != nil {
		return nil, fmt.Errorf("%s: %w", loader.FilePath, err)
	}
	ns, err := resolveConfigNamespace(explicit, loader.FilePath, values)
	if err != nil {
		return nil, err
	}
	t.Namespace = ns
	values["namespace"] = ns
	fmt.Fprintf(cmd.OutOrStdout(), "Using %s config file: %s (namespace: %s)\n", strings.ToUpper(string(loader.Format)), loader.FilePath, ns)
	return values, nil
}
