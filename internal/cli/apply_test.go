package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/dantedelordran/maniplacer/internal/kube"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	kubefake "k8s.io/client-go/kubernetes/fake"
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
	applied          []string
	patches          []string
	typed            *kubefake.Clientset
	missingNamespace bool
}

func (c *fakeCluster) applier(t *testing.T) applier {
	t.Helper()

	c.typed = kubefake.NewClientset()
	if !c.missingNamespace {
		if err := c.typed.Tracker().Add(&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "staging"}}); err != nil {
			t.Fatal(err)
		}
	}
	mapper := meta.NewDefaultRESTMapper(nil)
	mapper.Add(schema.GroupVersionKind{Group: "apps", Version: "v1", Kind: "Deployment"}, meta.RESTScopeNamespace)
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
		mapper:  mapper,
		clients: kube.Clients{Typed: c.typed, Dynamic: client},
		confirm: func(string) bool { return false },
		out:     io.Discard,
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

	if err := cluster.applier(t).apply(context.Background(), objects, "staging", "my-app"); err != nil {
		t.Fatalf("apply() error = %v", err)
	}

	want := []string{"services/staging/web", "configmaps/staging/web-config", "clusterroles//web-reader"}
	if !slices.Equal(cluster.applied, want) {
		t.Errorf("applied = %v, want %v", cluster.applied, want)
	}
	if actions := cluster.typed.Actions(); len(actions) != 1 || !actions[0].Matches("get", "namespaces") || actions[0].(k8stesting.GetAction).GetName() != "staging" {
		t.Errorf("namespace actions = %v, want one GET for staging", actions)
	}
	if strings.Contains(cluster.patches[2], "namespace") {
		t.Errorf("cluster-scoped patch = %s, want no namespace", cluster.patches[2])
	}
}

func TestApplierClusterScopedOnlySkipsNamespaceCheck(t *testing.T) {
	cluster := &fakeCluster{}
	objects := loadObjects(t, map[string]string{"rbac.yaml": rbacManifest})

	if err := cluster.applier(t).apply(context.Background(), objects, "staging", "my-app"); err != nil {
		t.Fatalf("apply() error = %v", err)
	}
	if len(cluster.typed.Actions()) != 0 {
		t.Errorf("ensureNamespace calls = %v, want none for cluster-scoped resources", cluster.typed.Actions())
	}
}

func TestApplierUnknownKindAppliesNothing(t *testing.T) {
	cluster := &fakeCluster{}
	objects := loadObjects(t, map[string]string{
		"app.yaml":    appManifest,
		"widget.yaml": "apiVersion: example.com/v1\nkind: Widget\nmetadata: {name: w}\n",
	})

	err := cluster.applier(t).apply(context.Background(), objects, "staging", "my-app")
	if err == nil || !strings.Contains(err.Error(), "widget.yaml") {
		t.Fatalf("apply() error = %v, want it to name widget.yaml", err)
	}
	if len(cluster.applied) != 0 || len(cluster.typed.Actions()) != 0 {
		t.Errorf("apply() changed the cluster: applied %v, ensured %v", cluster.applied, cluster.typed.Actions())
	}
}

func TestApplierDeclinedNamespaceAppliesNothing(t *testing.T) {
	cluster := &fakeCluster{missingNamespace: true}
	objects := loadObjects(t, map[string]string{"app.yaml": appManifest, "rbac.yaml": rbacManifest})

	if err := cluster.applier(t).apply(context.Background(), objects, "staging", "my-app"); err == nil {
		t.Fatal("apply() error = nil, want an error when the namespace is unavailable")
	}
	if len(cluster.applied) != 0 {
		t.Errorf("apply() applied %v after the namespace was declined", cluster.applied)
	}
}

func TestApplyPatchContainsOwnership(t *testing.T) {
	cluster := &fakeCluster{}
	objects := loadObjects(t, map[string]string{"deployment.yaml": `apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  replicas: 2
  selector: {matchLabels: {app: web}}
  template:
    metadata: {labels: {app: web}}
    spec: {containers: [{name: web, image: example/web}]}
`})
	if err := cluster.applier(t).apply(t.Context(), objects, "staging", "my-app"); err != nil {
		t.Fatal(err)
	}
	var patch unstructured.Unstructured
	if err := json.Unmarshal([]byte(cluster.patches[0]), &patch); err != nil {
		t.Fatal(err)
	}
	labels, _, err := unstructured.NestedStringMap(patch.Object, "spec", "template", "metadata", "labels")
	if err != nil || labels["app"] != "web" || labels["maniplacer.io/repository"] != "my-app" || labels["app.kubernetes.io/managed-by"] != "maniplacer" || patch.GetLabels()["maniplacer.io/repository"] != "my-app" {
		t.Fatalf("unexpected labels in apply patch %s: %v", cluster.patches[0], err)
	}
}

func TestMalformedPodLabelsPreventAllWrites(t *testing.T) {
	cluster := &fakeCluster{}
	objects := loadObjects(t, map[string]string{
		"app.yaml":    appManifest,
		"broken.yaml": "apiVersion: apps/v1\nkind: Deployment\nmetadata: {name: web}\nspec: {template: {metadata: {labels: invalid}}}\n",
	})
	err := cluster.applier(t).apply(t.Context(), objects, "staging", "my-app")
	if err == nil || !strings.Contains(err.Error(), "broken.yaml") || !strings.Contains(err.Error(), "spec.template.metadata.labels") {
		t.Fatalf("expected a diagnostic for the malformed pod labels, got %v", err)
	}
	if len(cluster.applied) != 0 || len(cluster.typed.Actions()) != 0 {
		t.Fatal("apply sent resource or namespace requests after a preflight error")
	}
}
