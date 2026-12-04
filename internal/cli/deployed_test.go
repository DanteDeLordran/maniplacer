package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dantedelordran/maniplacer/internal/kube"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kubefake "k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

// managedPod returns a running pod with one ready container, labeled as if
// Maniplacer applied it for repo.
func managedPod(namespace, name, repo string) *corev1.Pod {
	return &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Namespace:         namespace,
			Name:              name,
			CreationTimestamp: metav1.NewTime(time.Now().Add(-12 * time.Minute)),
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "maniplacer",
				"maniplacer.io/repository":     repo,
			},
		},
		Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}},
		Status: corev1.PodStatus{
			Phase:             corev1.PodRunning,
			ContainerStatuses: []corev1.ContainerStatus{{Name: "app", Ready: true}},
		},
	}
}

// deployedCluster holds the pods used by most deployed tests: managed pods of
// two repositories in two namespaces, and pods that only look related.
func deployedCluster() *kubefake.Clientset {
	unlabeled := managedPod("prod", "unlabeled", "web")
	unlabeled.Labels = map[string]string{"app": "web"}
	otherManager := managedPod("prod", "helm-web", "web")
	otherManager.Labels["app.kubernetes.io/managed-by"] = "helm"

	return kubefake.NewClientset(
		managedPod("prod", "web-1", "web"),
		managedPod("prod", "tasks-1", "tasks"),
		managedPod("dev", "web-2", "web"),
		unlabeled,
		otherManager,
	)
}

type deployedResult struct {
	stdout, stderr string
	err            error
	connected      bool
}

func runDeployed(t *testing.T, ctx context.Context, typed *kubefake.Clientset, args ...string) deployedResult {
	t.Helper()

	var result deployedResult
	cmd := newDeployedCmd(func() (kube.Clients, error) {
		result.connected = true
		return kube.Clients{Typed: typed}, nil
	})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	var stdout, stderr bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&stderr)
	cmd.SetArgs(args)

	result.err = cmd.ExecuteContext(ctx)
	result.stdout, result.stderr = stdout.String(), stderr.String()
	return result
}

// podNames decodes JSON output into namespace/name pairs.
func podNames(t *testing.T, stdout string) []string {
	t.Helper()

	var output struct {
		Pods []deployedPod `json:"pods"`
	}
	if err := json.Unmarshal([]byte(stdout), &output); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	names := []string{}
	for _, pod := range output.Pods {
		names = append(names, pod.Namespace+"/"+pod.Name)
	}
	return names
}

func TestDeployedSelectsManagedPodsOnTheServer(t *testing.T) {
	tests := []struct {
		name          string
		args          []string
		wantNamespace string
		wantSelector  string
		want          []string
	}{
		{
			name:          "repository in namespace",
			args:          []string{"-r", "web", "-n", "prod"},
			wantNamespace: "prod",
			wantSelector:  "app.kubernetes.io/managed-by=maniplacer,maniplacer.io/repository=web",
			want:          []string{"prod/web-1"},
		},
		{
			name:          "every repository in namespace",
			args:          []string{"-n", "prod"},
			wantNamespace: "prod",
			wantSelector:  "app.kubernetes.io/managed-by=maniplacer",
			want:          []string{"prod/tasks-1", "prod/web-1"},
		},
		{
			name:          "default namespace",
			args:          []string{"-r", "web"},
			wantNamespace: "default",
			wantSelector:  "app.kubernetes.io/managed-by=maniplacer,maniplacer.io/repository=web",
			want:          []string{},
		},
		{
			name:          "repository in all namespaces",
			args:          []string{"-A", "-r", "web"},
			wantNamespace: "",
			wantSelector:  "app.kubernetes.io/managed-by=maniplacer,maniplacer.io/repository=web",
			want:          []string{"dev/web-2", "prod/web-1"},
		},
		{
			name:          "everything managed",
			args:          []string{"--all-namespaces"},
			wantNamespace: "",
			wantSelector:  "app.kubernetes.io/managed-by=maniplacer",
			want:          []string{"dev/web-2", "prod/tasks-1", "prod/web-1"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			typed := deployedCluster()
			result := runDeployed(t, t.Context(), typed, append(tt.args, "-o", "json")...)
			if result.err != nil {
				t.Fatalf("deployed error = %v", result.err)
			}

			if got := podNames(t, result.stdout); !slices.Equal(got, tt.want) {
				t.Errorf("pods = %v, want %v", got, tt.want)
			}

			actions := typed.Actions()
			if len(actions) != 1 {
				t.Fatalf("cluster requests = %v, want one pod list", actions)
			}
			list, ok := actions[0].(k8stesting.ListAction)
			if !ok || !list.Matches("list", "pods") {
				t.Fatalf("cluster request = %v, want a pod list", actions[0])
			}
			if list.GetNamespace() != tt.wantNamespace {
				t.Errorf("listed namespace = %q, want %q", list.GetNamespace(), tt.wantNamespace)
			}
			if got := list.GetListRestrictions().Labels.String(); got != tt.wantSelector {
				t.Errorf("label selector = %q, want %q", got, tt.wantSelector)
			}
		})
	}
}

func TestDeployedTableShowsReadinessRestartsAndAge(t *testing.T) {
	crashing := managedPod("prod", "web-b", "web")
	crashing.Spec.Containers = append(crashing.Spec.Containers, corev1.Container{Name: "sidecar"})
	crashing.Status.InitContainerStatuses = []corev1.ContainerStatus{{Name: "migrate", RestartCount: 1}}
	crashing.Status.ContainerStatuses = []corev1.ContainerStatus{
		{Name: "app", Ready: true, RestartCount: 2},
		{Name: "sidecar", RestartCount: 4},
	}
	pending := managedPod("dev", "web-c", "web")
	pending.Status = corev1.PodStatus{Phase: corev1.PodPending}

	// Created out of order to check that output is sorted.
	typed := kubefake.NewClientset(managedPod("prod", "web-a", "web"), crashing, pending)

	result := runDeployed(t, t.Context(), typed, "-A")
	if result.err != nil {
		t.Fatalf("deployed error = %v", result.err)
	}
	if result.stderr != "" {
		t.Errorf("stderr = %q, want nothing", result.stderr)
	}

	want := strings.Join([]string{
		"NAMESPACE   REPOSITORY   NAME    READY   PHASE     RESTARTS   AGE",
		"dev         web          web-c   0/1     Pending   0          12m",
		"prod        web          web-a   1/1     Running   0          12m",
		"prod        web          web-b   1/2     Running   7          12m",
		"",
	}, "\n")
	if result.stdout != want {
		t.Errorf("table =\n%s\nwant\n%s", result.stdout, want)
	}
}

func TestSummarizePodHandlesMissingStatus(t *testing.T) {
	pod := &corev1.Pod{
		ObjectMeta: metav1.ObjectMeta{Name: "new"},
		Spec:       corev1.PodSpec{Containers: []corev1.Container{{Name: "app"}}},
	}
	summary := summarizePod(pod)

	if summary.Phase != "Unknown" || summary.ReadyContainers != 0 || summary.Containers != 1 {
		t.Errorf("summary = %+v, want Unknown phase and 0/1 ready", summary)
	}

	var out bytes.Buffer
	if err := writeDeployedTable(&out, []deployedPod{summary}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "<unknown>") {
		t.Errorf("table = %q, want an unknown age for a pod without a creation time", out.String())
	}
}

func TestDeployedJSONKeepsDiagnosticsOffStdout(t *testing.T) {
	result := runDeployed(t, t.Context(), deployedCluster(), "-n", "prod", "-r", "web", "-o", "json")
	if result.err != nil {
		t.Fatalf("deployed error = %v", result.err)
	}
	if result.stderr != "" {
		t.Errorf("stderr = %q, want nothing", result.stderr)
	}

	var output struct {
		Pods []map[string]any `json:"pods"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &output); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, result.stdout)
	}
	if len(output.Pods) != 1 {
		t.Fatalf("pods = %v, want one", output.Pods)
	}
	pod := output.Pods[0]
	for key, want := range map[string]any{
		"namespace":       "prod",
		"name":            "web-1",
		"repository":      "web",
		"phase":           "Running",
		"readyContainers": 1.0,
		"containers":      1.0,
		"restarts":        0.0,
	} {
		if pod[key] != want {
			t.Errorf("%s = %v, want %v", key, pod[key], want)
		}
	}
	if created, ok := pod["createdAt"].(string); !ok {
		t.Errorf("createdAt = %v, want a timestamp", pod["createdAt"])
	} else if _, err := time.Parse(time.RFC3339, created); err != nil {
		t.Errorf("createdAt = %q, want RFC 3339: %v", created, err)
	}
}

func TestDeployedEmptyResult(t *testing.T) {
	t.Run("table", func(t *testing.T) {
		result := runDeployed(t, t.Context(), deployedCluster(), "-n", "staging", "-r", "web")
		if result.err != nil {
			t.Fatalf("deployed error = %v", result.err)
		}
		if result.stdout != "" {
			t.Errorf("stdout = %q, want nothing", result.stdout)
		}
		for _, want := range []string{`repository "web" in namespace "staging"`, "-A", "reapplied"} {
			if !strings.Contains(result.stderr, want) {
				t.Errorf("stderr = %q, want it to mention %q", result.stderr, want)
			}
		}
	})

	t.Run("json", func(t *testing.T) {
		result := runDeployed(t, t.Context(), deployedCluster(), "-n", "staging", "-o", "json")
		if result.err != nil {
			t.Fatalf("deployed error = %v", result.err)
		}
		if result.stdout != "{\n  \"pods\": []\n}\n" || result.stderr != "" {
			t.Errorf("stdout = %q, stderr = %q, want an empty JSON list only", result.stdout, result.stderr)
		}
	})
}

func TestDeployedRejectsInvalidFlags(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"namespace with all namespaces", []string{"-n", "prod", "-A"}, "cannot be used together"},
		{"explicit default with all namespaces", []string{"-n", "default", "--all-namespaces"}, "cannot be used together"},
		{"invalid namespace", []string{"-n", "Prod"}, "invalid namespace"},
		{"reserved namespace", []string{"-n", "kube-system"}, "invalid namespace"},
		{"invalid repository", []string{"-r", "web,other"}, "invalid repository name"},
		{"unsupported output", []string{"-o", "yaml"}, `unsupported output format "yaml"`},
		{"positional argument", []string{"web"}, "unknown command"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := runDeployed(t, t.Context(), deployedCluster(), tt.args...)
			if result.err == nil || !strings.Contains(result.err.Error(), tt.want) {
				t.Fatalf("deployed error = %v, want it to contain %q", result.err, tt.want)
			}
			if result.connected {
				t.Error("deployed connected to the cluster despite invalid flags")
			}
		})
	}
}

func TestDeployedExplainsClusterErrors(t *testing.T) {
	podsResource := schema.GroupResource{Resource: "pods"}
	dialErr := errors.New("connection refused")
	refused := &url.Error{Op: "Get", URL: "https://127.0.0.1:6443/api/v1/pods", Err: &net.OpError{Op: "dial", Net: "tcp", Err: dialErr}}

	tests := []struct {
		name  string
		err   error
		want  string
		match func(error) bool
	}{
		{
			name:  "RBAC denial",
			err:   apierrors.NewForbidden(podsResource, "", errors.New("cannot list pods")),
			want:  `not allowed to list pods in namespace "prod"`,
			match: apierrors.IsForbidden,
		},
		{
			name:  "rejected credentials",
			err:   apierrors.NewUnauthorized("token expired"),
			want:  "rejected the credentials",
			match: apierrors.IsUnauthorized,
		},
		{
			name:  "unreachable cluster",
			err:   refused,
			want:  "could not reach the Kubernetes API server",
			match: func(err error) bool { return errors.Is(err, dialErr) },
		},
		{
			name:  "other API error",
			err:   apierrors.NewInternalError(errors.New("etcd unavailable")),
			want:  `could not list pods in namespace "prod"`,
			match: apierrors.IsInternalError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			typed := deployedCluster()
			typed.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
				return true, nil, tt.err
			})

			result := runDeployed(t, t.Context(), typed, "-n", "prod")
			if result.err == nil || !strings.Contains(result.err.Error(), tt.want) {
				t.Fatalf("deployed error = %v, want it to contain %q", result.err, tt.want)
			}
			if !tt.match(result.err) {
				t.Errorf("deployed error = %v, want it to wrap the cluster error", result.err)
			}
			if result.stdout != "" {
				t.Errorf("stdout = %q, want nothing after an error", result.stdout)
			}
		})
	}
}

func TestDeployedStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	typed := deployedCluster()
	typed.PrependReactor("list", "pods", func(k8stesting.Action) (bool, runtime.Object, error) {
		cancel()
		return true, nil, &url.Error{Op: "Get", URL: "https://127.0.0.1:6443/api/v1/pods", Err: context.Canceled}
	})

	result := runDeployed(t, ctx, typed)
	if !errors.Is(result.err, context.Canceled) || !strings.Contains(result.err.Error(), "interrupted") {
		t.Fatalf("deployed error = %v, want an interruption", result.err)
	}
}

func TestDeployedReportsClientSetupFailure(t *testing.T) {
	cmd := newDeployedCmd(func() (kube.Clients, error) {
		return kube.Clients{}, errors.New("no configuration has been provided")
	})
	cmd.SilenceErrors = true
	cmd.SilenceUsage = true
	cmd.SetArgs(nil)

	err := cmd.ExecuteContext(t.Context())
	if err == nil || !strings.Contains(err.Error(), "error initializing Kubernetes client") {
		t.Fatalf("deployed error = %v, want a client initialization error", err)
	}
}
