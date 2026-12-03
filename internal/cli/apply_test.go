package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/api/meta"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

const (
	appManifest = `apiVersion: v1
kind: Service
metadata:
  name: web
---
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: web-config
  namespace: staging
`
	rbacManifest = `apiVersion: rbac.authorization.k8s.io/v1
kind: ClusterRole
metadata:
  name: web-reader
  namespace: staging
`
)

// writeVersion writes manifest files into a new version directory.
func writeVersion(t *testing.T, files map[string]string) string {
	t.Helper()

	dir := t.TempDir()
	for name, content := range files {
		writeTemplate(t, dir, name, content)
	}
	return dir
}

func TestLoadManifestObjectsReadsEveryDocument(t *testing.T) {
	dir := writeVersion(t, map[string]string{"app.yaml": appManifest, "rbac.yaml": rbacManifest})

	objects, err := loadManifestObjects(dir, "staging")
	if err != nil {
		t.Fatalf("loadManifestObjects() error = %v", err)
	}

	var got []string
	for _, obj := range objects {
		got = append(got, fmt.Sprintf("%s#%d %s", obj.File, obj.Document, obj.Object.GetName()))
	}
	want := []string{"app.yaml#1 web", "app.yaml#3 web-config", "rbac.yaml#1 web-reader"}
	if !slices.Equal(got, want) {
		t.Errorf("loaded objects = %v, want %v", got, want)
	}
}

func TestLoadManifestObjectsReportsEveryProblem(t *testing.T) {
	dir := writeVersion(t, map[string]string{
		"app.yaml":       appManifest,
		"elsewhere.yaml": "apiVersion: v1\nkind: Secret\nmetadata: {name: s, namespace: production}\n",
		"broken.yaml":    "apiVersion: v1\nkind: Service\nmetadata: {name: a}\n---\nbroken: [\n",
		"list.yaml":      "- a\n- b\n",
		"unnamed.yaml":   "apiVersion: v1\nkind: Service\n",
	})

	objects, err := loadManifestObjects(dir, "staging")
	if err == nil {
		t.Fatalf("loadManifestObjects() = %d objects, want an error", len(objects))
	}
	for _, want := range []string{"elsewhere.yaml", `"production"`, "broken.yaml: document 2", "list.yaml", "unnamed.yaml"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("loadManifestObjects() error = %q, want it to mention %s", err, want)
		}
	}
	if strings.Contains(err.Error(), "app.yaml") {
		t.Errorf("loadManifestObjects() error = %q, want no complaint about the valid app.yaml", err)
	}
}

func TestLoadManifestObjectsRequiresAnObject(t *testing.T) {
	dir := writeVersion(t, map[string]string{"empty.yaml": "---\n# nothing here\n"})

	if _, err := loadManifestObjects(dir, "staging"); err == nil {
		t.Fatal("loadManifestObjects() error = nil, want an error for a version without objects")
	}
}

// fakeCluster records server-side apply requests made through a fake dynamic
// client and namespace checks made through ensureNamespace.
type fakeCluster struct {
	applied      []string
	patches      []string
	ensured      []string
	namespaceErr error
}

func (c *fakeCluster) applier(t *testing.T) applier {
	t.Helper()

	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(schema.GroupVersionKind{Version: "v1", Kind: "Service"}, meta.RESTScopeNamespace)
	mapper.Add(schema.GroupVersionKind{Version: "v1", Kind: "ConfigMap"}, meta.RESTScopeNamespace)
	mapper.Add(schema.GroupVersionKind{Group: "rbac.authorization.k8s.io", Version: "v1", Kind: "ClusterRole"}, meta.RESTScopeRoot)

	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	client.PrependReactor("patch", "*", func(action k8stesting.Action) (bool, runtime.Object, error) {
		patch := action.(k8stesting.PatchAction)
		c.applied = append(c.applied, fmt.Sprintf("%s/%s/%s", patch.GetResource().Resource, patch.GetNamespace(), patch.GetName()))
		c.patches = append(c.patches, string(patch.GetPatch()))
		return true, nil, nil
	})

	return applier{
		mapper: mapper,
		client: client,
		ensureNamespace: func(_ context.Context, namespace string) error {
			c.ensured = append(c.ensured, namespace)
			return c.namespaceErr
		},
		out: io.Discard,
	}
}

func loadObjects(t *testing.T, files map[string]string) []manifestObject {
	t.Helper()

	objects, err := loadManifestObjects(writeVersion(t, files), "staging")
	if err != nil {
		t.Fatalf("loadManifestObjects() error = %v", err)
	}
	return objects
}

func TestApplierAppliesEveryObject(t *testing.T) {
	cluster := &fakeCluster{}
	objects := loadObjects(t, map[string]string{"app.yaml": appManifest, "rbac.yaml": rbacManifest})

	if err := cluster.applier(t).apply(context.Background(), objects, "staging"); err != nil {
		t.Fatalf("apply() error = %v", err)
	}

	want := []string{"services/staging/web", "configmaps/staging/web-config", "clusterroles//web-reader"}
	if !slices.Equal(cluster.applied, want) {
		t.Errorf("applied = %v, want %v", cluster.applied, want)
	}
	if !slices.Equal(cluster.ensured, []string{"staging"}) {
		t.Errorf("ensureNamespace calls = %v, want one for staging", cluster.ensured)
	}
	if strings.Contains(cluster.patches[2], "namespace") {
		t.Errorf("cluster-scoped patch = %s, want no namespace", cluster.patches[2])
	}
}

func TestApplierClusterScopedOnlySkipsNamespaceCheck(t *testing.T) {
	cluster := &fakeCluster{}
	objects := loadObjects(t, map[string]string{"rbac.yaml": rbacManifest})

	if err := cluster.applier(t).apply(context.Background(), objects, "staging"); err != nil {
		t.Fatalf("apply() error = %v", err)
	}
	if len(cluster.ensured) != 0 {
		t.Errorf("ensureNamespace calls = %v, want none for cluster-scoped resources", cluster.ensured)
	}
}

func TestApplierUnknownKindAppliesNothing(t *testing.T) {
	cluster := &fakeCluster{}
	objects := loadObjects(t, map[string]string{
		"app.yaml":    appManifest,
		"widget.yaml": "apiVersion: example.com/v1\nkind: Widget\nmetadata: {name: w}\n",
	})

	err := cluster.applier(t).apply(context.Background(), objects, "staging")
	if err == nil || !strings.Contains(err.Error(), "widget.yaml") {
		t.Fatalf("apply() error = %v, want it to name widget.yaml", err)
	}
	if len(cluster.applied) != 0 || len(cluster.ensured) != 0 {
		t.Errorf("apply() changed the cluster: applied %v, ensured %v", cluster.applied, cluster.ensured)
	}
}

func TestApplierDeclinedNamespaceAppliesNothing(t *testing.T) {
	cluster := &fakeCluster{namespaceErr: errors.New("creation was declined")}
	objects := loadObjects(t, map[string]string{"app.yaml": appManifest, "rbac.yaml": rbacManifest})

	if err := cluster.applier(t).apply(context.Background(), objects, "staging"); err == nil {
		t.Fatal("apply() error = nil, want an error when the namespace is unavailable")
	}
	if len(cluster.applied) != 0 {
		t.Errorf("apply() applied %v after the namespace was declined", cluster.applied)
	}
}
