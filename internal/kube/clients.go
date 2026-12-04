// Package kube provides Kubernetes clients and operations shared by cluster commands.
package kube

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

type Clients struct {
	Typed   kubernetes.Interface
	Dynamic dynamic.Interface
}

// NewClients uses the current context from KUBECONFIG or ~/.kube/config.
func NewClients() (Clients, error) {
	config, err := clientcmd.NewNonInteractiveDeferredLoadingClientConfig(
		clientcmd.NewDefaultClientConfigLoadingRules(), &clientcmd.ConfigOverrides{},
	).ClientConfig()
	if err != nil {
		return Clients{}, fmt.Errorf("could not build kubeconfig: %w", err)
	}
	typed, err := kubernetes.NewForConfig(config)
	if err != nil {
		return Clients{}, fmt.Errorf("could not create kubernetes client: %w", err)
	}
	dyn, err := dynamic.NewForConfig(config)
	if err != nil {
		return Clients{}, fmt.Errorf("could not create dynamic client: %w", err)
	}
	return Clients{Typed: typed, Dynamic: dyn}, nil
}

// EnsureNamespace offers to create a missing namespace before applying its resources.
func (c Clients) EnsureNamespace(ctx context.Context, namespace string, confirm func(string) bool) error {
	namespaces := c.Typed.CoreV1().Namespaces()
	_, err := namespaces.Get(ctx, namespace, metav1.GetOptions{})
	if err == nil {
		return nil
	}
	if !apierrors.IsNotFound(err) {
		return fmt.Errorf("could not check namespace %q: %w", namespace, err)
	}
	if !confirm(fmt.Sprintf("The namespace '%s' does not exist, do you want to create it?", namespace)) {
		return fmt.Errorf("namespace %q does not exist and creation was declined", namespace)
	}
	ns := &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{
		Name:   namespace,
		Labels: map[string]string{"applier": "maniplacer"},
	}}
	_, err = namespaces.Create(ctx, ns, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("could not create namespace %q: %w", namespace, err)
	}
	return nil
}

// ListManagedPods lists all managed pods in scope, optionally restricted to one repository.
func (c Clients) ListManagedPods(ctx context.Context, namespace, repo string) (*corev1.PodList, error) {
	match := labels.Set{managedByLabel: manager}
	if repo != "" {
		match[repositoryLabel] = repo
	}
	selector, err := match.AsValidatedSelector()
	if err != nil {
		return nil, fmt.Errorf("invalid pod label selector: %w", err)
	}
	return c.Typed.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
}
