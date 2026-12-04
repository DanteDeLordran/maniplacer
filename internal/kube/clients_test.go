package kube

import (
	"slices"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

func TestListManagedPods(t *testing.T) {
	pod := func(ns, name, repo, manager string) *corev1.Pod {
		return &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name, Labels: map[string]string{
			"maniplacer.io/repository": repo, "app.kubernetes.io/managed-by": manager,
		}}}
	}
	typed := fake.NewClientset(pod("prod", "web", "web", "maniplacer"), pod("prod", "tasks", "tasks", "maniplacer"), pod("dev", "web", "web", "maniplacer"), pod("prod", "unrelated", "web", "other"))
	clients := Clients{Typed: typed}
	for _, tc := range []struct {
		ns, repo, selector string
		want               []string
	}{
		{"prod", "web", "app.kubernetes.io/managed-by=maniplacer,maniplacer.io/repository=web", []string{"prod/web"}},
		{"prod", "", "app.kubernetes.io/managed-by=maniplacer", []string{"prod/tasks", "prod/web"}},
		{"", "web", "app.kubernetes.io/managed-by=maniplacer,maniplacer.io/repository=web", []string{"dev/web", "prod/web"}},
	} {
		typed.ClearActions()
		pods, err := clients.ListManagedPods(t.Context(), tc.ns, tc.repo)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, p := range pods.Items {
			names = append(names, p.Namespace+"/"+p.Name)
		}
		slices.Sort(names)
		if !slices.Equal(names, tc.want) {
			t.Errorf("pods = %v, want %v", names, tc.want)
		}
		action := typed.Actions()[0].(k8stesting.ListAction)
		if action.GetNamespace() != tc.ns || action.GetListRestrictions().Labels.String() != tc.selector {
			t.Errorf("unexpected namespace or label selector in list request: %v", action)
		}
	}
	typed.ClearActions()
	if _, err := clients.ListManagedPods(t.Context(), "prod", "web,other"); err == nil || len(typed.Actions()) != 0 {
		t.Fatalf("invalid repository filter reached the client: error %v, actions %v", err, typed.Actions())
	}
}
