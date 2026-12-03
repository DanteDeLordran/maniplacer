package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/template"
	"time"

	"github.com/dantedelordran/maniplacer/internal/templates"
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

type ConfigCandidate struct {
	Path     string
	Filename string
	Format   ConfigFormat
}

func FindConfigFile(baseDir, repo string, preferredFormat ConfigFormat) (string, ConfigFormat, error) {
	configDir := filepath.Join(baseDir, repo)

	// If a specific format is requested, try that first
	if preferredFormat != "" {
		configPath := filepath.Join(configDir, fmt.Sprintf("config.%s", preferredFormat))
		if _, err := os.Stat(configPath); err == nil {
			return configPath, preferredFormat, nil
		}
		// If preferred format not found, continue with auto-detection
		fmt.Printf("Warning: Preferred config format '%s' not found, auto-detecting...\n", preferredFormat)
	}

	// Define all possible config file candidates
	candidates := []struct {
		filename string
		format   ConfigFormat
	}{
		{"config.json", FormatJSON},
		{"config.yaml", FormatYAML},
		{"config.yml", FormatYML},
	}

	// Find all existing config files
	var foundCandidates []ConfigCandidate
	for _, candidate := range candidates {
		configPath := filepath.Join(configDir, candidate.filename)
		if _, err := os.Stat(configPath); err == nil {
			foundCandidates = append(foundCandidates, ConfigCandidate{
				Path:     configPath,
				Filename: candidate.filename,
				Format:   candidate.format,
			})
		}
	}

	// Handle different scenarios
	switch len(foundCandidates) {
	case 0:
		return "", "", fmt.Errorf("no configuration file found in %s (tried: config.json, config.yaml, config.yml)", configDir)

	case 1:
		// Only one config file found, use it
		candidate := foundCandidates[0]
		return candidate.Path, candidate.Format, nil

	default:
		// Multiple config files found, ask user to choose
		return promptForConfigChoice(foundCandidates)
	}
}

// promptForConfigChoice asks the user to choose between multiple config files
func promptForConfigChoice(candidates []ConfigCandidate) (string, ConfigFormat, error) {
	fmt.Printf("\nMultiple configuration files found:\n")
	for i, candidate := range candidates {
		fmt.Printf("  %d) %s\n", i+1, candidate.Filename)
	}

	input, err := utils.Prompt(fmt.Sprintf("\nPlease choose which config file to use (1-%d): ", len(candidates)))
	if err != nil {
		return "", "", fmt.Errorf("failed to read user input: %w", err)
	}

	choice, err := strconv.Atoi(input)
	if err != nil {
		return "", "", fmt.Errorf("invalid input '%s': please enter a number", input)
	}

	if choice < 1 || choice > len(candidates) {
		return "", "", fmt.Errorf("invalid choice %d: please choose between 1 and %d", choice, len(candidates))
	}

	selected := candidates[choice-1]
	fmt.Printf("Selected: %s\n", selected.Filename)

	return selected.Path, selected.Format, nil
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

var generateCmd = &cobra.Command{
	Use:   "generate",
	Short: "Generates the manifest given a config file and at least one template",
	Long: `The generate command renders Kubernetes manifests by combining your project's templates with values provided in a configuration file.

It scans the 'templates/<namespace>/' directory of your Maniplacer project, applies the values from the configuration file, and writes the rendered manifests into 'manifests/<namespace>/<timestamp>/'.
Each run is timestamped, ensuring outputs from previous runs are preserved instead of being overwritten.

You can customize the input config format with the --format (or -f) flag, select a template namespace with the --namespace (or -n) flag, and specify the target repository with the --repo (or -r) flag.

Supported config formats: JSON (.json), YAML (.yaml, .yml)

Typical workflow:
1. Define your application values in a config file (config.json, config.yaml, or config.yml).
2. Create or edit Kubernetes resource templates under 'templates/<namespace>/'.
3. Run 'maniplacer generate' to render manifests into a dedicated timestamped output folder.

Example usage:
  maniplacer generate -r myrepo
  maniplacer generate -n staging -r myrepo
  maniplacer generate -f yaml -n production -r myrepo
  maniplacer generate -c /path/to/custom-config.json -r myrepo
  maniplacer generate -c custom.yaml -f yaml -r myrepo
  maniplacer generate --dry-run -r myrepo
  maniplacer generate --strict=false -r myrepo

Notes:
- The current directory must be a valid Maniplacer project (contain a '.maniplacer' file).
- The specified namespace must exist under the 'templates' directory.
- Templates see the namespace being generated as {{ .namespace }}. An explicit --namespace overrides the config's 'namespace' value; without the flag, a config that names a different namespace is an error.
- Each run writes to a new timestamped output folder, published only once every template has rendered. A failed run leaves the previous version as the latest.
- Use --dry-run to validate without writing files.
- Generation is strict by default: a template referencing a key that is absent from the config is an error, every rendered YAML document must be valid, and no resource may set a namespace other than the one being generated. Pass --strict=false to fall back to the lenient behaviour.`,
	Args: cobra.MaximumNArgs(0),
	RunE: func(cmd *cobra.Command, args []string) error {
		logger := utils.LoggerFromContext(cmd.Context())

		target, err := resolveTarget(cmd)
		if err != nil {
			return err
		}

		formatFlag, err := cmd.Flags().GetString("format")
		if err != nil {
			logger.Debug("could not parse format flag, using auto-detection", "error", err)
			formatFlag = ""
		}

		customConfigPath, err := cmd.Flags().GetString("config")
		if err != nil {
			logger.Debug("could not parse config flag", "error", err)
			customConfigPath = ""
		}

		dryRun, err := cmd.Flags().GetBool("dry-run")
		if err != nil {
			logger.Debug("could not parse dry-run flag", "error", err)
			dryRun = false
		}

		strict, err := cmd.Flags().GetBool("strict")
		if err != nil {
			logger.Debug("could not parse strict flag, defaulting to strict", "error", err)
			strict = true
		}

		templateDir := target.TemplatesDir()
		if _, err := os.Stat(templateDir); err != nil {
			return fmt.Errorf("template directory '%s' not found: %w", templateDir, err)
		}

		// Find and load configuration file
		var configPath string
		var detectedFormat ConfigFormat

		if customConfigPath != "" {
			// Use custom config file path
			if !filepath.IsAbs(customConfigPath) {
				customConfigPath = filepath.Join(target.RepoPath(), customConfigPath)
			}

			// Validate custom config path for path traversal
			if err := utils.ValidateSafePath(customConfigPath); err != nil {
				return err
			}

			if _, err := os.Stat(customConfigPath); err != nil {
				return fmt.Errorf("custom config file not found: %s", customConfigPath)
			}

			configPath = customConfigPath

			// Determine format for custom config file
			if formatFlag != "" {
				// Format explicitly specified
				detectedFormat = ConfigFormat(strings.ToLower(formatFlag))
				// Validate the format flag
				switch detectedFormat {
				case FormatJSON, FormatYAML, FormatYML:
					// Valid format
				default:
					return fmt.Errorf("unsupported format '%s'. Supported formats: json, yaml, yml", formatFlag)
				}
			} else {
				// Auto-detect format for custom file
				detectedFormat, err = AutoDetectConfigFormat(customConfigPath)
				if err != nil {
					return fmt.Errorf("could not detect format for custom config file: %w", err)
				}
			}
		} else {
			// Use standard config file detection
			var preferredFormat ConfigFormat
			if formatFlag != "" {
				preferredFormat = ConfigFormat(strings.ToLower(formatFlag))
				// Validate the format flag
				switch preferredFormat {
				case FormatJSON, FormatYAML, FormatYML:
					// Valid format
				default:
					return fmt.Errorf("unsupported format '%s'. Supported formats: json, yaml, yml", formatFlag)
				}
			}

			configPath, detectedFormat, err = FindConfigFile(target.Root, target.Repo, preferredFormat)
			if err != nil {
				return err
			}
		}

		fmt.Printf("Using %s config file: %s\n", strings.ToUpper(string(detectedFormat)), configPath)

		loader := &ConfigLoader{
			FilePath: configPath,
			Format:   detectedFormat,
		}

		config, err := loader.LoadConfig()
		if err != nil {
			return fmt.Errorf("failed to load config: %w", err)
		}

		if err := ValidateConfig(config); err != nil {
			return fmt.Errorf("configuration validation failed: %w", err)
		}

		fmt.Printf("Successfully loaded configuration with %d top-level keys\n", len(config))

		explicitNamespace := cmd.Flags().Changed("namespace")
		data, err := templateData(config, target.Namespace, explicitNamespace)
		if err != nil {
			return err
		}
		if configured, ok := config["namespace"].(string); ok && configured != "" && configured != target.Namespace {
			fmt.Printf("Using namespace '%s' from --namespace instead of '%s' from the config\n", target.Namespace, configured)
		}

		if dryRun {
			fmt.Printf("Dry-run mode: no files will be written\n")
		}

		_, err = generateManifests(cmd.Context(), generateOptions{
			TemplateDir: templateDir,
			OutputDir:   target.ManifestsDir(),
			StagingRoot: filepath.Join(target.RepoPath(), "manifests", stagingDirName),
			Namespace:   target.Namespace,
			Data:        data,
			Strict:      strict,
			DryRun:      dryRun,
			Now:         time.Now,
			Out:         cmd.OutOrStdout(),
		})
		return err
	},
}

// stagingDirName is the directory under <repo>/manifests where versions are
// assembled before they are published. Its leading dot can't occur in a valid
// namespace, so it never collides with manifests/<namespace>.
const stagingDirName = ".staging"

// templateData returns the values templates render with: the config, with
// "namespace" set to the namespace being generated, so rendered resources land
// where --namespace says and where apply will look for them. An explicit
// --namespace overrides the config's value; without one, a config naming a
// different namespace is rejected rather than silently rewritten.
func templateData(config map[string]any, namespace string, explicit bool) (map[string]any, error) {
	if value, ok := config["namespace"]; ok && value != nil && value != "" && !explicit {
		configured, isString := value.(string)
		if !isString {
			return nil, fmt.Errorf("config value 'namespace' must be a string, got %v", value)
		}
		if configured != namespace {
			return nil, fmt.Errorf("the config sets namespace '%s', but --namespace defaults to '%s'; pass --namespace %s to generate for %s, or --namespace %s to override the config",
				configured, namespace, configured, configured, namespace)
		}
	}

	data := make(map[string]any, len(config)+1)
	maps.Copy(data, config)
	data["namespace"] = namespace

	return data, nil
}

// generateOptions describes one generate run.
type generateOptions struct {
	TemplateDir string
	// OutputDir receives each published version: manifests/<namespace>.
	OutputDir string
	// StagingRoot is where a version is assembled before it is published. It
	// must be outside OutputDir and on the same filesystem.
	StagingRoot string
	Namespace   string
	Data        map[string]any
	Strict      bool
	DryRun      bool
	Now         func() time.Time
	Out         io.Writer
}

// generateManifests renders every template and, unless this is a dry run,
// publishes the results together as one new version, returning its directory.
// If any template fails, nothing is published and the previous version stays
// the latest.
func generateManifests(ctx context.Context, opts generateOptions) (string, error) {
	entries, err := os.ReadDir(opts.TemplateDir)
	if err != nil {
		return "", fmt.Errorf("could not read template directory: %w", err)
	}

	type manifest struct {
		name string
		data []byte
	}
	var manifests []manifest
	failed := 0

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return "", err
		}

		data, err := renderTemplate(filepath.Join(opts.TemplateDir, entry.Name()), entry.Name(), opts.Data, opts.Strict, opts.Namespace)
		if err != nil {
			fmt.Fprintf(opts.Out, "Warning: Failed to process template '%s': %s\n", entry.Name(), err)
			failed++
			continue
		}
		manifests = append(manifests, manifest{name: entry.Name(), data: data})
	}

	if failed > 0 {
		fmt.Fprintf(opts.Out, "\nGeneration failed: %d successful, %d errors. No manifests were written.\n", len(manifests), failed)
		return "", fmt.Errorf("generation failed with %d errors", failed)
	}
	if len(manifests) == 0 {
		return "", fmt.Errorf("template namespace '%s' is empty", opts.Namespace)
	}

	if opts.DryRun {
		for _, m := range manifests {
			fmt.Fprintf(opts.Out, "Would generate: %s\n", m.name)
		}
		fmt.Fprintf(opts.Out, "\nGeneration complete: %d successful, 0 errors\n", len(manifests))
		return "", nil
	}

	if err := os.MkdirAll(opts.StagingRoot, utils.DirPermission); err != nil {
		return "", fmt.Errorf("could not create staging directory: %w", err)
	}
	stagingDir, err := os.MkdirTemp(opts.StagingRoot, opts.Namespace+"-")
	if err != nil {
		return "", fmt.Errorf("could not create staging directory: %w", err)
	}

	published := false
	defer func() {
		if !published {
			os.RemoveAll(stagingDir)
		}
	}()

	for _, m := range manifests {
		if err := os.WriteFile(filepath.Join(stagingDir, m.name), m.data, utils.FilePermission); err != nil {
			return "", fmt.Errorf("could not write %s: %w", m.name, err)
		}
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}

	versionDir, err := publishVersion(stagingDir, opts.OutputDir, opts.Now)
	if err != nil {
		return "", err
	}
	published = true

	fmt.Fprintf(opts.Out, "Output directory: %s\n", versionDir)
	for _, m := range manifests {
		fmt.Fprintf(opts.Out, "Generated: %s\n", filepath.Join(versionDir, m.name))
	}
	fmt.Fprintf(opts.Out, "\nGeneration complete: %d successful, 0 errors\n", len(manifests))

	return versionDir, nil
}

// renderTemplate renders a single template into memory.
//
// In strict mode a template that references a key missing from the config is an
// error instead of silently rendering "<no value>", every YAML document in the
// output must parse, and no document may set a namespace other than namespace.
func renderTemplate(templatePath, filename string, data map[string]any, strict bool, namespace string) ([]byte, error) {
	content, err := os.ReadFile(templatePath)
	if err != nil {
		return nil, fmt.Errorf("could not read template file: %w", err)
	}

	templ := template.New(filename).Funcs(templates.ManiplacerFuncs)
	if strict {
		templ = templ.Option("missingkey=error")
	}

	templ, err = templ.Parse(string(content))
	if err != nil {
		return nil, fmt.Errorf("could not parse template: %w", err)
	}

	var rendered bytes.Buffer
	if err := templ.Execute(&rendered, data); err != nil {
		return nil, fmt.Errorf("could not execute template: %w", err)
	}

	if strict {
		docs, err := decodeYAMLDocuments(rendered.Bytes())
		if err != nil {
			return nil, fmt.Errorf("rendered output is not valid YAML: %w", err)
		}
		for _, doc := range docs {
			if err := checkNamespace(doc, namespace); err != nil {
				return nil, fmt.Errorf("%w; use {{ .namespace }} so it follows --namespace", err)
			}
		}
	}

	return rendered.Bytes(), nil
}

func init() {
	rootCmd.AddCommand(generateCmd)
	addRepoNamespaceFlags(generateCmd, "Namespace for template to be generated")
	generateCmd.Flags().StringP("format", "f", "", "Config file format (json, yaml, yml). If not specified, auto-detects from available files.")
	generateCmd.Flags().StringP("config", "c", "", "Custom path to config file (overrides default config file detection)")
	generateCmd.Flags().Bool("dry-run", false, "Validate generation without writing files")
	generateCmd.Flags().Bool("strict", true, "Fail on config keys missing from the config file, on output that is not valid YAML, and on resources set to another namespace")
}
