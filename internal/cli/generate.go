package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"time"

	"github.com/dantedelordran/maniplacer/internal/templates"
	"github.com/dantedelordran/maniplacer/internal/utils"
	"github.com/spf13/cobra"
)

func newGenerateCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "generate",
		Short: "Generates the manifest given a config file and at least one template",
		Long: `Render Kubernetes manifests from the selected config and templates/<namespace>/.
Templates receive the resolved namespace as {{ .namespace }}. Each successful run
publishes a new timestamped version under manifests/<namespace>/.

` + manifestConfigHelp + `

Use --format to prefer json, yaml or yml within the selected environment, or to
set the parser for an explicit --config file. Use --dry-run to validate without
writing files. Strict rendering checks for missing keys, invalid YAML and resources
in another namespace. Use --strict=false for lenient rendering.`,
		Example: `  maniplacer generate -r myapp -c config.production.yaml
  maniplacer generate -r myapp -n staging --dry-run`,
		Args: cobra.MaximumNArgs(0),
		RunE: runGenerate,
	}
	addRepoNamespaceFlags(cmd, "Override the namespace inferred from the config")
	cmd.Flags().StringP("format", "f", "", "Config file format (json, yaml, yml). If not specified, auto-detects from available files.")
	addConfigFlag(cmd)
	cmd.Flags().Bool("dry-run", false, "Validate generation without writing files")
	cmd.Flags().Bool("strict", true, "Fail on config keys missing from the config file, on output that is not valid YAML, and on resources set to another namespace")
	return cmd
}

func runGenerate(cmd *cobra.Command, args []string) error {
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

	data, err := target.loadManifestConfig(cmd, ConfigFormat(strings.ToLower(formatFlag)))
	if err != nil {
		return err
	}
	if data == nil {
		return fmt.Errorf("no configuration file found for namespace %q in %s; select one with --config", target.Namespace, target.RepoPath())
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

	if dryRun {
		fmt.Printf("Dry-run mode: no files will be written\n")
	}

	_, err = generateManifests(cmd.Context(), generateOptions{
		TemplateDir: target.TemplatesDir(),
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
}

// stagingDirName is the directory under <repo>/manifests where versions are
// assembled before they are published. Its leading dot can't occur in a valid
// namespace, so it never collides with manifests/<namespace>.
const stagingDirName = ".staging"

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
	rootCmd.AddCommand(newGenerateCmd())
}
