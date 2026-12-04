package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"text/tabwriter"
	"time"

	"github.com/dantedelordran/maniplacer/internal/kube"
	"github.com/dantedelordran/maniplacer/internal/utils"
	"github.com/spf13/cobra"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/duration"
)

const (
	outputTable = "table"
	outputJSON  = "json"
)

func newDeployedCmd(newClients func() (kube.Clients, error)) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "deployed",
		Short: "List the pods of workloads applied with Maniplacer",
		Long: `List the pods that carry the ownership labels Maniplacer adds when it applies manifests.

The target cluster is the current context of the KUBECONFIG environment variable, falling back to ~/.kube/config.

Pods are selected on the server with app.kubernetes.io/managed-by=maniplacer, plus
maniplacer.io/repository=<repository> when --repo is given, so unrelated pods are never listed.
Without --repo, pods of every Maniplacer repository in scope are listed.

Apply sets these labels on Pods and on the pod templates of Deployments, StatefulSets,
DaemonSets, Jobs and CronJobs. Workloads applied before ownership labels were added
must be reapplied; their pods appear once the controller creates labeled pods.`,
		Example: `  maniplacer deployed -r myapp -n production
  maniplacer deployed --all-namespaces
  maniplacer deployed -r myapp -o json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			query, err := deployedQueryFromFlags(cmd)
			if err != nil {
				return err
			}

			clients, err := newClients()
			if err != nil {
				return fmt.Errorf("error initializing Kubernetes client: %w", err)
			}

			return query.run(cmd.Context(), clients, cmd.OutOrStdout(), cmd.ErrOrStderr(), time.Now())
		},
	}

	addRepoNamespaceFlags(cmd, "Namespace to list pods from")
	cmd.Flags().Lookup("repo").Usage = "Only list pods of this repository"
	cmd.Flags().BoolP("all-namespaces", "A", false, "List pods from every namespace")
	cmd.Flags().StringP("output", "o", outputTable, "Output format: table or json")
	_ = cmd.RegisterFlagCompletionFunc("output", cobra.FixedCompletions([]string{outputTable, outputJSON}, cobra.ShellCompDirectiveNoFileComp))

	return cmd
}

func init() {
	rootCmd.AddCommand(newDeployedCmd(kube.NewClients))
}

// deployedQuery selects managed pods. An empty namespace means every namespace
// and an empty repo means every repository.
type deployedQuery struct {
	namespace string
	repo      string
	output    string
}

func deployedQueryFromFlags(cmd *cobra.Command) (deployedQuery, error) {
	flags := cmd.Flags()

	namespace, err := flags.GetString("namespace")
	if err != nil {
		return deployedQuery{}, err
	}
	allNamespaces, err := flags.GetBool("all-namespaces")
	if err != nil {
		return deployedQuery{}, err
	}
	repo, err := flags.GetString("repo")
	if err != nil {
		return deployedQuery{}, err
	}
	output, err := flags.GetString("output")
	if err != nil {
		return deployedQuery{}, err
	}

	if allNamespaces {
		if flags.Changed("namespace") {
			return deployedQuery{}, fmt.Errorf("--namespace and --all-namespaces cannot be used together")
		}
		namespace = ""
	} else if err := utils.ValidateNamespace(namespace); err != nil {
		return deployedQuery{}, fmt.Errorf("invalid namespace: %w", err)
	}

	if repo != "" {
		if err := utils.ValidateRepoName(repo); err != nil {
			return deployedQuery{}, fmt.Errorf("invalid repository name: %w", err)
		}
	}

	if output != outputTable && output != outputJSON {
		return deployedQuery{}, fmt.Errorf("unsupported output format %q: use %s or %s", output, outputTable, outputJSON)
	}

	return deployedQuery{namespace: namespace, repo: repo, output: output}, nil
}

// scope describes where the query looks, for messages.
func (q deployedQuery) scope() string {
	where := "in any namespace"
	if q.namespace != "" {
		where = fmt.Sprintf("in namespace %q", q.namespace)
	}
	if q.repo != "" {
		return fmt.Sprintf("for repository %q %s", q.repo, where)
	}
	return where
}

// run lists the managed pods and writes them to out. Diagnostics go to errOut,
// so JSON on out stays parseable.
func (q deployedQuery) run(ctx context.Context, clients kube.Clients, out, errOut io.Writer, now time.Time) error {
	list, err := clients.ListManagedPods(ctx, q.namespace, q.repo)
	if err != nil {
		return q.explainListError(ctx, err)
	}

	pods := make([]deployedPod, 0, len(list.Items))
	for i := range list.Items {
		pods = append(pods, summarizePod(&list.Items[i]))
	}
	slices.SortFunc(pods, func(a, b deployedPod) int {
		return cmp.Or(cmp.Compare(a.Namespace, b.Namespace), cmp.Compare(a.Name, b.Name))
	})

	if q.output == outputJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(struct {
			Pods []deployedPod `json:"pods"`
		}{pods})
	}

	if len(pods) == 0 {
		fmt.Fprintf(errOut, "No Maniplacer-managed pods found %s.\n", q.scope())
		if q.namespace != "" {
			fmt.Fprintln(errOut, "Use -n to choose another namespace or -A to search all namespaces.")
		}
		fmt.Fprintln(errOut, "Workloads applied before Maniplacer added ownership labels must be reapplied before their pods are listed.")
		return nil
	}

	return writeDeployedTable(out, pods, now)
}

// explainListError turns the common cluster failures into actionable messages.
func (q deployedQuery) explainListError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("listing pods was interrupted: %w", ctxErr)
	}

	switch {
	case apierrors.IsForbidden(err):
		return fmt.Errorf("not allowed to list pods %s; the current kubeconfig user needs list access to pods there: %w", q.scope(), err)
	case apierrors.IsUnauthorized(err):
		return fmt.Errorf("the cluster rejected the credentials of the current kubeconfig context; log in again or switch context: %w", err)
	}

	// client-go reports transport failures, such as a refused connection or an
	// unknown host, as *url.Error.
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("could not reach the Kubernetes API server; check that the cluster is running and that the current kubeconfig context points to it: %w", err)
	}

	return fmt.Errorf("could not list pods %s: %w", q.scope(), err)
}

// deployedPod is one row of deployed output, and the JSON shape scripts rely on.
type deployedPod struct {
	Namespace       string      `json:"namespace"`
	Name            string      `json:"name"`
	Repository      string      `json:"repository"`
	Phase           string      `json:"phase"`
	ReadyContainers int         `json:"readyContainers"`
	Containers      int         `json:"containers"`
	Restarts        int         `json:"restarts"`
	CreatedAt       metav1.Time `json:"createdAt"`
}

func summarizePod(pod *corev1.Pod) deployedPod {
	summary := deployedPod{
		Namespace:  pod.Namespace,
		Name:       pod.Name,
		Repository: pod.Labels[kube.RepositoryLabel],
		Phase:      string(pod.Status.Phase),
		Containers: len(pod.Spec.Containers),
		CreatedAt:  pod.CreationTimestamp,
	}
	if summary.Phase == "" {
		summary.Phase = string(corev1.PodUnknown)
	}

	for _, status := range pod.Status.InitContainerStatuses {
		summary.Restarts += int(status.RestartCount)
	}
	for _, status := range pod.Status.ContainerStatuses {
		summary.Restarts += int(status.RestartCount)
		if status.Ready {
			summary.ReadyContainers++
		}
	}

	return summary
}

func writeDeployedTable(out io.Writer, pods []deployedPod, now time.Time) error {
	w := tabwriter.NewWriter(out, 0, 8, 3, ' ', 0)
	fmt.Fprintln(w, "NAMESPACE\tREPOSITORY\tNAME\tREADY\tPHASE\tRESTARTS\tAGE")
	for _, pod := range pods {
		age := "<unknown>"
		if !pod.CreatedAt.IsZero() {
			age = duration.HumanDuration(now.Sub(pod.CreatedAt.Time))
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%d/%d\t%s\t%d\t%s\n",
			pod.Namespace, pod.Repository, pod.Name,
			pod.ReadyContainers, pod.Containers, pod.Phase, pod.Restarts, age)
	}
	return w.Flush()
}
