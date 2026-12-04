package kube

import (
	"maps"
	"reflect"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestOwnershipLabels(t *testing.T) {
	template := []string{"spec", "template"}
	cronTemplate := []string{"spec", "jobTemplate", "spec", "template"}
	for _, tc := range []struct {
		apiVersion, kind string
		templatePath     []string
	}{
		{"apps/v1", "Deployment", template}, {"apps/v1", "StatefulSet", template},
		{"apps/v1", "DaemonSet", template}, {"batch/v1", "Job", template},
		{"batch/v1", "CronJob", cronTemplate}, {"v1", "Pod", nil},
		{"v1", "Service", nil}, {"rbac.authorization.k8s.io/v1", "ClusterRole", nil},
		{"example.test/v1", "Deployment", nil}, {"example.test/v1", "CronJob", nil},
	} {
		t.Run(tc.apiVersion+"/"+tc.kind, func(t *testing.T) {
			obj := &unstructured.Unstructured{Object: map[string]any{
				"apiVersion": tc.apiVersion, "kind": tc.kind,
				"spec": map[string]any{"selector": map[string]any{"matchLabels": map[string]any{"app": "web"}}},
			}}
			obj.SetLabels(map[string]string{"owner": "infra", "app.kubernetes.io/managed-by": "old"})
			want := obj.DeepCopy()
			want.SetLabels(map[string]string{"owner": "infra", "app.kubernetes.io/managed-by": "maniplacer", "maniplacer.io/repository": "web-repo"})
			if tc.templatePath != nil {
				path := append(tc.templatePath, "metadata", "labels")
				podLabels := map[string]string{"app": "web", "maniplacer.io/repository": "old"}
				if err := unstructured.SetNestedStringMap(obj.Object, podLabels, path...); err != nil {
					t.Fatal(err)
				}
				maps.Copy(podLabels, map[string]string{"app.kubernetes.io/managed-by": "maniplacer", "maniplacer.io/repository": "web-repo"})
				if err := unstructured.SetNestedStringMap(want.Object, podLabels, path...); err != nil {
					t.Fatal(err)
				}
			}
			if err := SetOwnership(obj, "web-repo"); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(obj.Object, want.Object) {
				t.Errorf("ownership changes:\ngot  %v\nwant %v", obj.Object, want.Object)
			}
		})
	}
}

func TestOwnershipCreatesMissingPodLabels(t *testing.T) {
	obj := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "batch/v1", "kind": "Job",
		"spec": map[string]any{"template": map[string]any{"metadata": nil}},
	}}
	if err := SetOwnership(obj, "tasks"); err != nil {
		t.Fatal(err)
	}
	podLabels, _, err := unstructured.NestedStringMap(obj.Object, "spec", "template", "metadata", "labels")
	if err != nil || !maps.Equal(podLabels, map[string]string{"app.kubernetes.io/managed-by": "maniplacer", "maniplacer.io/repository": "tasks"}) {
		t.Fatalf("pod labels = %v, %v", podLabels, err)
	}
}
