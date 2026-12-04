package kube

import (
	"fmt"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

const (
	managedByLabel = "app.kubernetes.io/managed-by"
	manager        = "maniplacer"

	// RepositoryLabel names the Maniplacer repository that applied a resource or created a pod.
	RepositoryLabel = "maniplacer.io/repository"
)

// SetOwnership labels the applied object and the pod template of built-in workload
// controllers. Custom resources can reuse a built-in kind with a different schema.
func SetOwnership(obj *unstructured.Unstructured, repo string) error {
	if err := labelAt(obj.Object, repo, "metadata", "labels"); err != nil {
		return err
	}
	switch obj.GroupVersionKind().GroupKind() {
	case schema.GroupKind{Group: "apps", Kind: "Deployment"},
		schema.GroupKind{Group: "apps", Kind: "StatefulSet"},
		schema.GroupKind{Group: "apps", Kind: "DaemonSet"},
		schema.GroupKind{Group: "extensions", Kind: "Deployment"},
		schema.GroupKind{Group: "extensions", Kind: "DaemonSet"},
		schema.GroupKind{Group: "batch", Kind: "Job"}:
		return labelAt(obj.Object, repo, "spec", "template", "metadata", "labels")
	case schema.GroupKind{Group: "batch", Kind: "CronJob"}:
		return labelAt(obj.Object, repo, "spec", "jobTemplate", "spec", "template", "metadata", "labels")
	}
	return nil
}

func labelAt(object map[string]any, repo string, path ...string) error {
	for i, field := range path {
		if object[field] == nil {
			object[field] = map[string]any{}
		}
		child, ok := object[field].(map[string]any)
		if !ok {
			return fmt.Errorf("expected an object at %s", strings.Join(path[:i+1], "."))
		}
		object = child
	}
	object[managedByLabel] = manager
	object[RepositoryLabel] = repo
	return nil
}
