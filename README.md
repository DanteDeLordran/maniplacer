# Maniplacer

A Kubernetes manifest templating tool for creating repeatable manifests from Go templates and configuration files.

## Overview

Maniplacer helps you manage Kubernetes manifests efficiently by:
- **Scaffolding** new component templates with sensible defaults
- **Templating** manifests using Go's template engine with custom functions
- **Generating** validated YAML manifests from configuration files
- **Organizing** resources by namespace and repository structure

## Project Status

- **Latest release**: see [GitHub Releases](https://github.com/DanteDeLordran/maniplacer/releases); the version comes from the release tag
- **Runtime and tooling**: Go `1.25`, Cobra CLI, Kubernetes `client-go`
- **Implemented commands**: `init`, `new`, `add`, `remove`, `generate`, `list`, `prune`, `docs`, `update`, `version`, `completion`, `apply`, and `deployed`

### Known Limitations

- **Target cluster**: `apply` and `deployed` use the current kubeconfig context. `apply` does not confirm it and has no dry-run, so check `kubectl config current-context` first.
- **Automated cluster coverage**: The Go suite uses fake Kubernetes clients. Cluster integration in CI is planned.

## Features

- **Project Management**: Initialize projects and create repositories with `init` and `new`
- **Template Management**: Add and remove component templates
- **Smart Generation**: Generate manifests with intelligent config detection
- **Cluster Apply**: Apply the latest generated manifests to a Kubernetes cluster
- **Deployed Pods**: List the pods of applied workloads by repository and namespace
- **Multi-format Support**: Works with JSON and YAML configuration files
- **Built-in Documentation**: Local documentation server with examples
- **Timestamped Outputs**: Each successful generation publishes a new timestamped folder; a failed run leaves the previous one as the latest
- **Cleanup Tools**: Prune manifests and remove templates easily
- **Self-updating**: Update to latest version from GitHub releases
- **Input Validation**: Repository, namespace, component, and rendered YAML validation
- **Test Coverage**: Unit tests for configuration, rendering, templates, updates, and documentation
- **Shell Completion**: Auto-completion for bash, zsh, fish, powershell
- **Dry-Run Mode**: Validate generation without writing files

## Installation

### Installer

Download the installer so you can inspect it before running it:

```bash
curl -fsSLo /tmp/maniplacer-installer.sh \
  https://raw.githubusercontent.com/dantedelordran/maniplacer/main/installer.sh
bash /tmp/maniplacer-installer.sh
```

The installer supports Linux and macOS on AMD64/ARM64, plus Windows AMD64 from
Git Bash. It verifies the release asset's SHA-256 digest and installs to
`~/.local/bin` by default. Set `INSTALL_DIR` to choose another destination or
`MANIPLACER_NO_MODIFY_PATH=1` to leave shell startup files unchanged.

It requires `curl`, a SHA-256 tool (`sha256sum`, `shasum`, or `openssl`), and one
JSON parser (`jq`, `python3`, or Perl with `JSON::PP`).

### Via Source
```bash
git clone https://github.com/dantedelordran/maniplacer.git
cd maniplacer
make build
make install
```

### Build with Specific Version
```bash
VERSION=1.4.0 make build
# or
go build -ldflags "-X github.com/dantedelordran/maniplacer/internal/utils.Version=1.4.0" -o dist/maniplacer ./cmd
```

### Docker
```bash
docker build --build-arg VERSION=1.4.0 -t maniplacer:latest .
docker run --rm -v $(pwd):/workspace maniplacer:latest version
```

## Quick Start

This flow uses the generated `config.json`; it does not create a second config
file or trigger an interactive format choice.

### 1. Initialize a Project

```bash
maniplacer init my-k8s-project
cd my-k8s-project
```

When prompted to create a repository during `init`, answer `n`; the next step
creates it explicitly.

### 2. Create a Repository

```bash
# Create a new repository within your project
maniplacer new myapp
```

### 3. Add Component Templates

```bash
# Add templates for common Kubernetes resources
maniplacer add deployment service configmap -n production -r myapp

# Available components:
# - deployment    (workloads with containers and replicas)
# - service       (network-accessible services)
# - httproute     (HTTP routing rules)
# - secret        (secure storage for sensitive data)
# - configmap     (configuration key-value pairs)
# - hpa           (Horizontal Pod Autoscaler)
# - hcpolicy      (Health Check Policy)
```

### 4. Edit Configuration

`maniplacer new` creates `myapp/config.json` with the values used by the bundled
templates. Update the application-specific values before generating:

```json
{
  "name": "myapp",
  "namespace": "production",
  "image": "ghcr.io/example/myapp:1.2.3",
  "replicas": 3,
  "containerPort": 8080,
  "servicePort": 80,
  "configValue": "production"
}
```

Keep the other generated keys when adding `hpa`, `httproute`, or `hcpolicy`.

### 5. Generate Manifests

```bash
# Generate manifests from templates
maniplacer generate -n production -r myapp

# Use custom config file
maniplacer generate -c custom-config.json -n production -r myapp

# Validate without writing files
maniplacer generate --dry-run -n production -r myapp
```

### 6. Apply Latest Generated Manifests

```bash
# Apply latest generated manifests to the current context of KUBECONFIG or ~/.kube/config
maniplacer apply myapp -n production

# List the pods created from the applied workloads
maniplacer deployed -r myapp -n production
```

### 7. List Generated Manifests

```bash
# List generated versions in a namespace
maniplacer list -n production -r myapp

# List manifests in default namespace
maniplacer list -r myapp
```

## Project Structure

```
my-k8s-project/
├── .maniplacer              # Project marker file
├── myapp/                   # Repository directory
│   ├── config.json          # Configuration values
│   ├── templates/           # Template definitions
│   │   └── production/      # Namespace-specific templates
│   │       ├── deployment.yaml
│   │       ├── service.yaml
│   │       └── configmap.yaml
│   └── manifests/           # Generated outputs
│       └── production/      # Namespace-specific manifests
│           └── 2024-01-15_14-30-45.123456/  # Timestamped generation
│               ├── deployment.yaml
│               ├── service.yaml
│               └── configmap.yaml
```

## Template Engine

Maniplacer uses Go's powerful template engine with custom functions:

### Basic Templating
```yaml
apiVersion: v1
kind: ConfigMap
metadata:
  name: {{ .name | Quote }}
  namespace: {{ .namespace | Quote }}
data:
  APP_ENV: {{ .configValue | Quote }}
```

### Built-in Functions
- **`Base64`** - Encode strings to Base64
- **`ToUpper`** - Convert to uppercase
- **`ToLower`** - Convert to lowercase
- **`Quote`** - Wrap in quotes

`Base64` is encoding, not encryption. Do not commit credentials in configuration
files or generated Secret manifests; use uncommitted input or an external secret
manager.

### Example Usage
```yaml
# Template
env:
- name: DATABASE_URL
  value: {{ .db_url | Quote }}
- name: APP_ENV
  value: {{ .environment | ToUpper | Quote }}
```

## Commands

### `maniplacer init`
Bootstrap a new Maniplacer project with the required folder structure.

```bash
# Initialize in current directory (with confirmation)
maniplacer init

# Create new project with specific name
maniplacer init my-k8s-project

# Arguments:
# [project-name]    Optional project directory name
```

During initialization:
- Creates project root and marks it as a valid Maniplacer project
- Optionally creates a repository with templates/, manifests/, and config.json

`init` refuses a directory that is already a Maniplacer project or a repository
that already exists, so it never overwrites your edits. Prompt answers can be
piped in for scripts, one per line:

```bash
printf 'y\nmyapp\n' | maniplacer init my-k8s-project
```

A prompt that receives no answer takes its default (no).

### `maniplacer new`
Create a new repository within an existing Maniplacer project.

```bash
# Create a new repository
maniplacer new frontend
maniplacer new backend-api

# Each repository gets:
# - templates/ directory for resource templates
# - manifests/ directory for generated files
# - config.json configuration file
```

### `maniplacer add`
Scaffold new Kubernetes component templates.

```bash
# Add single component
maniplacer add deployment -n staging -r myrepo

# Add multiple components
maniplacer add deployment service secret -n production -r myapp

# Available options:
# -n, --namespace   Target namespace (default: "default")
# -r, --repo        Repository name (required)
```

### `maniplacer generate`
Generate manifests from templates and configuration.

```bash
# Basic generation
maniplacer generate -r myrepo

# Specify namespace and format
maniplacer generate -n production -f yaml -r myrepo

# Use custom config file
maniplacer generate -c /path/to/config.json -r myrepo

# Validate without writing files
maniplacer generate --dry-run -r myrepo

# Allow templates to reference keys that are absent from the config
maniplacer generate --strict=false -r myrepo

# Available options:
# -n, --namespace   Override the namespace inferred from the config
# -f, --format      Config format: json, yaml, yml (auto-detected if not specified)
# -r, --repo        Repository name (required)
# -c, --config      Custom path to config file (overrides default config file detection)
# --dry-run         Validate generation without writing files
# --strict          Fail on missing config keys, invalid YAML output, and resources set to another namespace (default: true)
```

**Namespace.** Templates receive the resolved namespace as `{{ .namespace }}`.
For example, `-c config.production.yaml` selects `templates/production/` and
publishes under `manifests/production/`. See [Config selection and namespace](#config-selection-and-namespace)
for precedence and migration examples.

**Versions.** Every template is rendered and validated before anything is
written. The manifests are then published together as one new version folder,
so a failed run leaves the previous version as the latest, and two quick runs
never share a folder.

By default generation is **strict**: a template that references a key missing from
the config file is an error, every rendered YAML document must parse, and no
resource may set a namespace other than the one being generated. This prevents the
literal string `<no value>` from being written into a manifest and later applied to
a cluster. Pass `--strict=false` for the previous lenient behaviour; `apply` still
checks namespaces.

### `maniplacer apply`
Apply the latest generated manifest version for a repository to the current context of `KUBECONFIG`, falling back to `~/.kube/config`.

```bash
# Apply the latest version for the inferred namespace
maniplacer apply myrepo

# Apply latest generated manifests in a specific namespace
maniplacer apply myrepo -n production

# Available options:
# -n, --namespace   Override the namespace inferred from the config
# -c, --config      Use this file to select the generated namespace
```

The command reads from `<repo>/manifests/<namespace>/<latest-timestamp>/`, prompts before creating a missing namespace, and uses server-side apply with field manager `maniplacer`.

Every YAML document in every manifest is applied. Before anything is sent, `apply`
checks that each document is a Kubernetes object, that none sets a namespace other
than the resolved namespace, and that the cluster knows every kind. Any problem stops the run
before a resource changes. Namespaced resources go to the resolved namespace. Cluster-scoped
resources are applied without one.

#### Find pods by repository

At apply time, Maniplacer sets `app.kubernetes.io/managed-by=maniplacer` and
`maniplacer.io/repository=<repo>` on every manifest resource. For Deployments,
StatefulSets, DaemonSets, Jobs, and CronJobs, it also sets those labels on the
pod template. This works with bundled and custom manifests. Your existing
application labels and selectors continue to identify the workload.

```bash
maniplacer deployed -r myapp -n production

# Equivalent kubectl query
kubectl get pods -n production -l 'app.kubernetes.io/managed-by=maniplacer,maniplacer.io/repository=myapp'
```

Reapply existing workloads to add the labels. Controller-created pods appear in
this query as their workload rolls out or creates new pods. For a Job whose pod
template is already immutable, use a new Job name for its next execution.
Updating a CronJob labels pods from subsequent Jobs.

### `maniplacer deployed`
List the pods of workloads applied with Maniplacer, from the current context of `KUBECONFIG`, falling back to `~/.kube/config`.

```bash
# Pods of one repository in a namespace
maniplacer deployed -r myapp -n production

# Pods of every Maniplacer repository in every namespace
maniplacer deployed --all-namespaces

# Machine-readable output
maniplacer deployed -r myapp -o json

# Available options:
# -r, --repo             Only list pods of this repository (default: every repository)
# -n, --namespace        Namespace to list pods from (default: "default")
# -A, --all-namespaces   List pods from every namespace; cannot be combined with -n
# -o, --output           Output format: table (default) or json
```

```text
NAMESPACE    REPOSITORY   NAME                   READY   PHASE     RESTARTS   AGE
production   myapp        myapp-7c845f9-x2abc    1/1     Running   0          12m
```

Pods are selected by the Kubernetes API with `app.kubernetes.io/managed-by=maniplacer`,
plus `maniplacer.io/repository=<repo>` when `-r` is given, so unrelated pods never
appear. Rows are sorted by namespace and name. `READY` counts ready containers,
`RESTARTS` includes init containers, and `PHASE` is the pod phase.

With `-o json`, standard output holds only a `{"pods": [...]}` document. Each pod has
`namespace`, `name`, `repository`, `phase`, `readyContainers`, `containers`,
`restarts`, and `createdAt` (RFC 3339). When nothing matches, the table output prints
a hint to standard error and JSON output prints an empty list.

Only pods that carry the ownership labels are listed. Reapply workloads that were
applied before Maniplacer added those labels; see [Find pods by repository](#find-pods-by-repository).

### `maniplacer list`
Display generated manifest versions in a specific namespace and repository.

```bash
# List manifests in default namespace
maniplacer list -r myrepo

# List manifests in specific namespace
maniplacer list -n production -r backend-service

# Available options:
# -n, --namespace   Target namespace (default: "default")
# -r, --repo        Repository name (required)
```

### `maniplacer remove`
Remove component templates from the templates directory.

```bash
# Remove single component
maniplacer remove service -n production -r myrepo

# Remove multiple components
maniplacer remove deployment service configmap -n staging -r myapp

# Available options:
# -n, --namespace   Target namespace (default: "default")
# -r, --repo        Repository name (required)
```

### `maniplacer prune`
Delete all generated manifests in a specific namespace (with confirmation).

```bash
# Prune manifests in default namespace
maniplacer prune -r myrepo

# Prune manifests in specific namespace
maniplacer prune -n staging -r myapp

# Available options:
# -n, --namespace   Target namespace (default: "default")
# -r, --repo        Repository name (required)
```

### `maniplacer update`
Update Maniplacer to the latest version from GitHub releases.

```bash
# Check for updates and update with confirmation
maniplacer update

# Force update without confirmation
maniplacer update --force

# Available options:
# -f, --force       Skip confirmation prompt
```

The update process fetches the latest release, compares semantic versions,
verifies the selected binary's GitHub-published SHA-256 digest, checks its
embedded version, and atomically replaces the executable. Self-update supports
Linux and macOS; Windows users should rerun the installer.

### `maniplacer docs`
Launch local documentation server with examples and function reference.

```bash
# Start docs server (default port 8000)
maniplacer docs

# Use custom port
maniplacer docs -p 9000

# Available options:
# -p, --port        Server port (default: "8000")
```

Access documentation at: `http://127.0.0.1:8000/docs/`

### `maniplacer version`
Display the current version of Maniplacer.

```bash
maniplacer version
```

### `maniplacer completion`
Generate shell completion scripts for bash, zsh, fish, or powershell.

```bash
# Bash
maniplacer completion bash > /etc/bash_completion.d/maniplacer

# Zsh
maniplacer completion zsh > "${fpath[1]}/_maniplacer"

# Fish
maniplacer completion fish > ~/.config/fish/completions/maniplacer.fish

# PowerShell
maniplacer completion powershell > $PROFILE
```

## Configuration Formats

### JSON Configuration
```json
{
  "name": "myapp",
  "namespace": "production",
  "replicas": 3,
  "image": "myapp:v1.2.3",
  "containerPort": 8080,
  "servicePort": 80,
  "configValue": "production"
}
```

### YAML Configuration
```yaml
name: myapp
namespace: production
replicas: 3
image: myapp:v1.2.3
containerPort: 8080
servicePort: 80
configValue: production
```

## Config selection and namespace

`generate` and `apply` use the same rules to choose one config in the repository.

1. `--config` (`-c`) selects an exact file. Relative paths start at the repository directory. Absolute paths and custom filenames also work.
2. With an explicit `--namespace` (`-n`), look for `config.<namespace>.json`, `.yaml`, or `.yml` first. If none matches, use a generic `config.json`, `config.yaml`, or `config.yml`.
3. Without either flag, use a generic config when present. If there are only environment configs, use the sole environment. When several environments exist, choose one with `-n` or `-c`.
4. If several formats qualify for the selected environment or generic config, choose a file at the prompt. On `generate`, `--format` (`-f`) prefers that extension when available. With `-c`, it selects the parser. Use `-c` on both commands to pin the file in scripts.

The namespace comes from the first available source in this order.

1. An explicit `-n`, including `-n default`.
2. The namespace in a `config.<namespace>.<extension>` filename.
3. The config's top-level `namespace` field.
4. `default`.

When the filename and field disagree, align them or pass `-n` to override both.
The resolved namespace selects the template directory, the rendered `{{ .namespace }}`,
the generated version directory, and the apply target.

```bash
maniplacer generate -r myapp -c config.production.yaml
maniplacer apply myapp -c config.production.yaml

# Render the production config with staging templates and apply the staging version
maniplacer generate -r myapp -c config.production.yaml -n staging
maniplacer apply myapp -c config.production.yaml -n staging
```

**Migrating existing projects.** Keep your generic config and timestamped manifests.
If your generic config contains `namespace: production`, commands without `-n` now
target `production`. Pass `-n default` to target existing default history explicitly.
If the config is unavailable, `apply myapp -n production` can still use the generated
production history. Apply checks each manifest's namespace before contacting the cluster.

## Advanced Usage

### Multiple Namespaces
Organize templates and manifests by environment:

```bash
# Development environment
maniplacer add deployment service -n development -r myapp
maniplacer generate -n development -r myapp

# Staging environment
maniplacer add deployment service -n staging -r myapp
maniplacer generate -n staging -r myapp

# Production environment
maniplacer add deployment service -n production -r myapp
maniplacer generate -n production -r myapp
```

### Complex Templates
Create sophisticated templates with loops and conditionals:

```yaml
apiVersion: apps/v1
kind: Deployment
metadata:
  name: {{ .name }}
  namespace: {{ .namespace }}
spec:
  replicas: {{ .replicas }}
  selector:
    matchLabels:
      app: {{ .name }}
  template:
    metadata:
      labels:
        app: {{ .name }}
    spec:
      containers:
      - name: {{ .name }}
        image: {{ .image }}
        ports:
        - containerPort: {{ .port }}
        env:
        {{- range $key, $value := .env }}
        - name: {{ $key | ToUpper }}
          value: {{ $value | Quote }}
        {{- end }}
        {{- if .secrets }}
        envFrom:
        - secretRef:
            name: {{ .name }}-secrets
        {{- end }}
```

### Workflow Examples

#### Complete Development Workflow
```bash
# 1. Initialize project
maniplacer init my-microservice
cd my-microservice

# 2. Create repositories for different services
maniplacer new frontend
maniplacer new backend
maniplacer new database

# 3. Add templates for each service
maniplacer add deployment service -n production -r frontend
maniplacer add deployment service configmap -n production -r backend
maniplacer add deployment service secret -n production -r database

# 4. Generate manifests
maniplacer generate -n production -r frontend
maniplacer generate -n production -r backend
maniplacer generate -n production -r database

# 5. List generated manifests
maniplacer list -n production -r frontend

# 6. Clean up when needed
maniplacer prune -n production -r frontend
```

### Debug Mode
Enable debug logging for troubleshooting:

```bash
MANIPLACER_DEBUG=true maniplacer generate -r myapp
```

## Development

### Build from Source

```bash
# Clone repository
git clone https://github.com/dantedelordran/maniplacer.git
cd maniplacer

# Build with automatic version from git
make build

# Build with specific version
VERSION=1.4.0 make build

# Build for all platforms
make build-all

# Create release archive
make release
```

### Publishing a Release

`main` is the only long-lived branch. CI runs only for releases: pushing a
version tag starts `.github/workflows/release.yml`, which first runs the tests
on Linux, macOS, and Windows and the static analysis in `ci.yml`. Only if they
pass does it build every supported binary with the tag as its version, verify
it, create checksums and provenance attestations, and publish the GitHub
release. Pull requests and pushes to `main` do not run CI, so run `make test`
and `make lint` before merging.

#### 1. Update local `main`

After merging your pull requests:

```bash
git switch main
git pull --ff-only origin main
git log --oneline -5
```

Confirm that the merged changes appear in the log before creating the tag.

#### 2. Create and push the version tag

Use semantic versioning and follow the repository's existing tag style without
a `v` prefix. The tag becomes the CLI version: `maniplacer --version` prints it,
and `maniplacer update` compares against it.

```bash
git tag -a 1.5.0 -m "Maniplacer 1.5.0"
git push origin 1.5.0
```

The tagged commit is what gets built, so always create the tag from the updated
`main` branch. If a CI job fails, nothing is published; fix the problem on
`main` and push a new tag.

#### 3. Monitor the release

```bash
gh run list --workflow=release.yml
gh run watch
gh release view 1.5.0
```

Do not run `gh release create` manually; the release workflow creates the
release and uploads its assets.

### Run Tests

```bash
# Run all tests
make test

# Run with coverage
go test ./... -cover

# Run specific package tests
go test ./internal/utils/...
go test ./internal/templates/...
go test ./internal/cli/...
```

### Run Linters

```bash
# Run all linters
make lint

# Or directly
go vet ./...

# Optional, if installed
staticcheck ./...
```

### Project Structure

```
maniplacer/
├── cmd/                      # Application entry point
│   └── main.go
├── internal/                 # Internal packages
│   ├── cli/                  # CLI commands
│   ├── templates/            # Template definitions and functions
│   └── utils/                # Utility functions and validation
├── dist/                     # Build artifacts
├── Makefile                  # Build automation
├── go.mod                    # Go module definition
└── README.md                 # This file
```

## Best Practices

1. **Use descriptive repository names** - Name repos based on service or component (e.g., `frontend`, `api`, `database`)
2. **Organize by namespaces** - Separate templates for different environments (`development`, `staging`, `production`)
3. **Protect secrets** - Never commit plaintext credentials or generated Secret manifests
4. **Test templates** - Generate manifests in development before deploying to production
5. **Leverage template helpers** - Use built-in functions for common transformations
6. **Clean regularly** - Use `prune` to remove old manifests and `remove` to clean up unused templates
7. **Use dry-run first** - Validate templates with `--dry-run` before generating files
8. **Validate names** - Repository and namespace names follow Kubernetes naming conventions

## Troubleshooting

### Common Issues

**"Current directory is not a valid Maniplacer project"**
- Ensure you're in a directory with a `.maniplacer` file
- Run `maniplacer init` if you haven't initialized the project

**"No configuration file found"**
- Create a `config.json` or `config.yaml` file in your repository directory
- Use the `-c` flag to specify a custom config file path

**"Template directory not found"**
- Add templates using `maniplacer add` before generating
- Verify the namespace and repository names are correct

**"Filename namespace conflicts with config namespace"**

- Align the environment in the filename with the config's `namespace` field, or pass `-n` to explicitly select the target.

**"Nothing was applied: ... sets namespace "default", but the target namespace is "staging""**
- The latest version was rendered for another namespace, often by an earlier release
- Regenerate with `maniplacer generate -n staging -r <repo>`, then apply again

**"Invalid repository name"**
- Repository names must follow Kubernetes naming conventions
- Use lowercase alphanumeric characters and hyphens only
- Must start and end with alphanumeric character
- Example: `my-app` (valid), `My_App` (invalid)

**"Invalid namespace"**
- Namespace names follow Kubernetes DNS-1123 label standards
- Cannot use reserved namespaces: `kube-system`, `kube-public`, `kube-node-lease`
- Example: `production` (valid), `KUBE-SYSTEM` (invalid)

### Enable Debug Logging

```bash
MANIPLACER_DEBUG=true maniplacer <command>
```

This shows detailed logs for troubleshooting.

## Contributing

Contributions are welcome! Please feel free to submit a Pull Request.

### Development Workflow

1. Fork the repository
2. Create a feature branch (`git checkout -b feature/amazing-feature`)
3. Make your changes
4. Run tests (`make test`)
5. Run linters (`make lint`)
6. Commit your changes (`git commit -m 'Add amazing feature'`)
7. Push to the branch (`git push origin feature/amazing-feature`)
8. Open a Pull Request

## License

This project is licensed under the MIT License - see the [LICENSE](LICENSE) file for details.

---

Built for Kubernetes developers who love clean, organized manifest management.
