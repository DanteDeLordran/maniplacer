package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/dantedelordran/maniplacer/internal/kube"
	"github.com/dantedelordran/maniplacer/internal/utils"
	"github.com/spf13/cobra"
	"k8s.io/apimachinery/pkg/api/meta"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/client-go/discovery/cached/memory"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/restmapper"
)

func newApplyCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "apply [repository]",
		Short: "Apply generated Kubernetes manifests for a repository",
		Long: `Apply the latest generated Kubernetes manifests for a repository.

The target cluster is the current context of the KUBECONFIG environment variable, falling back to ~/.kube/config.

` + manifestConfigHelp + `

Apply reads the latest version under manifests/<namespace>/. If there is no applicable
config, apply can still use existing manifests with -n or the default namespace.

Every YAML document is checked against the resolved namespace before contacting the
cluster. Apply checks that the cluster knows every kind and offers to create a missing
namespace before applying resources. Cluster-scoped resources are applied without a namespace.

Apply adds app.kubernetes.io/managed-by=maniplacer and maniplacer.io/repository=<repository>
to each resource and to the pod templates of Deployments, StatefulSets, DaemonSets, Jobs
and CronJobs. Reapply older workloads to label newly created pods.`,
		Example: `  maniplacer apply myapp -c config.production.yaml
  maniplacer apply myapp -n staging`,
		Args: cobra.ExactArgs(1),
		RunE: runApply,
	}
	cmd.Flags().StringP("namespace", "n", utils.DefaultNamespace, "Override the namespace inferred from the config")
	addConfigFlag(cmd)
	return cmd
}

func runApply(cmd *cobra.Command, args []string) error {
	target, err := resolveRepoTarget(cmd, args[0])
	if err != nil {
		return err
	}
	if _, err := target.loadManifestConfig(cmd, ""); err != nil {
		return err
	}

	versionDir, err := getLatestManifest(target.ManifestsDir())
	if err != nil {
		return err
	}

	// Check every document before contacting the cluster, so a broken or
	// misdirected manifest stops the run before anything changes.
	objects, err := loadManifestObjects(versionDir, target.Namespace)
	if err != nil {
		return fmt.Errorf("nothing was applied: %w", err)
	}

	clients, err := kube.NewClients()
	if err != nil {
		return fmt.Errorf("error initializing Kubernetes client: %w", err)
	}

	fmt.Printf("Applying %s\n", versionDir)

	a := applier{
		mapper:  restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(clients.Typed.Discovery())),
		clients: clients,
		confirm: utils.ConfirmMessage,
		out:     cmd.OutOrStdout(),
	}
	return a.apply(cmd.Context(), objects, target.Namespace, target.Repo)
}

func init() {
	rootCmd.AddCommand(newApplyCmd())
}

// getLatestManifest returns the most recent manifest version directory.
// ReadDir sorts by name and version names sort lexicographically in
// chronological order, so the last version entry is the newest one. Entries
// that are not versions are ignored.
func getLatestManifest(projectPath string) (string, error) {
	entries, err := os.ReadDir(projectPath)
	if err != nil {
		return "", fmt.Errorf("could not read manifests directory: %w", err)
	}

	latest := ""
	for _, entry := range entries {
		if entry.IsDir() && isVersionName(entry.Name()) {
			latest = entry.Name()
		}
	}

	if latest == "" {
		return "", fmt.Errorf("no manifest versions found in %s", projectPath)
	}

	return filepath.Join(projectPath, latest), nil
}

// manifestObject is one Kubernetes object read from a generated manifest file.
type manifestObject struct {
	File     string
	Document int
	Object   *unstructured.Unstructured
}

func (m manifestObject) String() string {
	return fmt.Sprintf("%s: %s %q", m.File, m.Object.GetKind(), m.Object.GetName())
}

// loadManifestObjects reads every document of every manifest in dir and checks
// them without contacting the cluster: each must be a Kubernetes object with an
// apiVersion, kind and name, and none may set a namespace other than namespace.
// All problems are reported together so they can be fixed in one pass.
func loadManifestObjects(dir, namespace string) ([]manifestObject, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("could not read manifest directory: %w", err)
	}

	var objects []manifestObject
	var problems []string

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", entry.Name(), err))
			continue
		}

		docs, err := decodeYAMLDocuments(data)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", entry.Name(), err))
			continue
		}

		for _, doc := range docs {
			fields, ok := doc.Value.(map[string]any)
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: document %d is not a Kubernetes object", entry.Name(), doc.Index))
				continue
			}

			obj := &unstructured.Unstructured{Object: fields}
			if obj.GetAPIVersion() == "" || obj.GetKind() == "" || obj.GetName() == "" {
				problems = append(problems, fmt.Sprintf("%s: document %d needs apiVersion, kind and metadata.name", entry.Name(), doc.Index))
				continue
			}

			if err := checkNamespace(doc, namespace); err != nil {
				problems = append(problems, fmt.Sprintf("%s: %v", entry.Name(), err))
				continue
			}

			objects = append(objects, manifestObject{File: entry.Name(), Document: doc.Index, Object: obj})
		}
	}

	if len(problems) > 0 {
		return nil, fmt.Errorf("found problems in %s:\n  - %s", dir, strings.Join(problems, "\n  - "))
	}
	if len(objects) == 0 {
		return nil, fmt.Errorf("no Kubernetes objects found in %s", dir)
	}

	return objects, nil
}

// applier sends manifest objects to the cluster with server-side apply.
type applier struct {
	mapper  meta.RESTMapper
	clients kube.Clients
	confirm func(string) bool
	out     io.Writer
}

// apply resolves every object's resource before changing anything, so an
// unknown kind or a declined namespace leaves the cluster untouched. Namespaced
// objects go to namespace; cluster-scoped ones are applied without one.
func (a applier) apply(ctx context.Context, objects []manifestObject, namespace, repo string) error {
	type step struct {
		object   manifestObject
		resource dynamic.ResourceInterface
	}

	steps := make([]step, 0, len(objects))
	var problems []string
	namespaced := false

	for _, m := range objects {
		gvk := m.Object.GroupVersionKind()
		mapping, err := a.mapper.RESTMapping(gvk.GroupKind(), gvk.Version)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", m, err))
			continue
		}

		if err := kube.SetOwnership(m.Object, repo); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", m, err))
			continue
		}
		if mapping.Scope.Name() == meta.RESTScopeNameNamespace {
			m.Object.SetNamespace(namespace)
			steps = append(steps, step{object: m, resource: a.clients.Dynamic.Resource(mapping.Resource).Namespace(namespace)})
			namespaced = true
		} else {
			m.Object.SetNamespace("")
			steps = append(steps, step{object: m, resource: a.clients.Dynamic.Resource(mapping.Resource)})
		}
	}

	if len(problems) > 0 {
		return fmt.Errorf("nothing was applied:\n  - %s", strings.Join(problems, "\n  - "))
	}

	if namespaced {
		if err := a.clients.EnsureNamespace(ctx, namespace, a.confirm); err != nil {
			return fmt.Errorf("nothing was applied: %w", err)
		}
	}

	applyOpts := v1.ApplyOptions{FieldManager: "maniplacer"}
	applied, failed := 0, 0

	for _, s := range steps {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("apply interrupted after %d resources: %w", applied, err)
		}

		if _, err := s.resource.Apply(ctx, s.object.Object.GetName(), s.object.Object, applyOpts); err != nil {
			fmt.Fprintf(a.out, "Could not apply %s: %s\n", s.object, err)
			failed++
			continue
		}

		fmt.Fprintf(a.out, "%s - Applied!\n", s.object)
		applied++
	}

	fmt.Fprintf(a.out, "\nApply complete: %d applied, %d errors\n", applied, failed)

	if failed > 0 {
		return fmt.Errorf("apply completed with %d errors", failed)
	}

	return nil
}
