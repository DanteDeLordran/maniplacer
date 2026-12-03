package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dantedelordran/maniplacer/internal/utils"
)

// chdir makes dir the working directory for the duration of the test.
func chdir(t *testing.T, dir string) {
	t.Helper()

	original, err := os.Getwd()
	if err != nil {
		t.Fatalf("could not get working directory: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(original); err != nil {
			t.Fatalf("could not restore working directory: %v", err)
		}
	})

	if err := os.Chdir(dir); err != nil {
		t.Fatalf("could not change working directory: %v", err)
	}
}

// runInit runs init with args, answering its prompts from answers.
func runInit(t *testing.T, answers string, args ...string) error {
	t.Helper()

	restore := utils.SetInput(strings.NewReader(answers))
	defer restore()

	return initCmd.RunE(initCmd, args)
}

func TestInitReadsPipedAnswers(t *testing.T) {
	chdir(t, t.TempDir())

	if err := runInit(t, "y\napi\n", "proj"); err != nil {
		t.Fatalf("init error = %v", err)
	}

	for _, path := range []string{".maniplacer", "api/config.json", "api/templates", "api/manifests"} {
		if _, err := os.Stat(filepath.Join("proj", path)); err != nil {
			t.Errorf("init did not create proj/%s: %v", path, err)
		}
	}
}

func TestInitRefusesExistingProject(t *testing.T) {
	chdir(t, t.TempDir())

	if err := runInit(t, "y\napi\n", "proj"); err != nil {
		t.Fatalf("first init error = %v", err)
	}

	marker := filepath.Join("proj", utils.ManiplacerMarker)
	config := filepath.Join("proj", "api", "config.json")
	writeTemplate(t, "proj", utils.ManiplacerMarker, `{"version":"1.0.0","author":"Real Author","description":"edited"}`)
	writeTemplate(t, filepath.Join("proj", "api"), "config.json", `{"name":"custom-app"}`)

	err := runInit(t, "y\napi\n", "proj")
	if err == nil || !strings.Contains(err.Error(), "already a Maniplacer project") {
		t.Fatalf("second init error = %v, want it to refuse the existing project", err)
	}

	if got := readFile(t, marker); !strings.Contains(got, "Real Author") {
		t.Errorf("project marker was overwritten: %s", got)
	}
	if got := readFile(t, config); got != `{"name":"custom-app"}` {
		t.Errorf("repo config was overwritten: %s", got)
	}
}

func TestInitRefusesExistingRepo(t *testing.T) {
	chdir(t, t.TempDir())

	if err := os.MkdirAll(filepath.Join("proj", "api"), 0755); err != nil {
		t.Fatalf("could not create existing repo: %v", err)
	}
	writeTemplate(t, filepath.Join("proj", "api"), "config.json", `{"name":"custom-app"}`)

	err := runInit(t, "y\napi\n", "proj")
	if err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("init error = %v, want it to refuse the existing repo", err)
	}
	if got := readFile(t, filepath.Join("proj", "api", "config.json")); got != `{"name":"custom-app"}` {
		t.Errorf("repo config was overwritten: %s", got)
	}
}

func TestInitWithoutAnswerCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	chdir(t, dir)

	if err := runInit(t, ""); err != nil {
		t.Fatalf("init error = %v, want nil when the prompt gets no answer", err)
	}
	if _, err := os.Stat(filepath.Join(dir, utils.ManiplacerMarker)); !os.IsNotExist(err) {
		t.Error("init created a project without confirmation")
	}
}

func TestCreateRepositoryRefusesExistingDirectory(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "api")

	if err := createRepository(repo); err != nil {
		t.Fatalf("createRepository() error = %v", err)
	}
	writeTemplate(t, repo, "config.json", "edited")

	if err := createRepository(repo); err == nil {
		t.Fatal("createRepository() error = nil, want an error for an existing repo")
	}
	if got := readFile(t, filepath.Join(repo, "config.json")); got != "edited" {
		t.Errorf("config.json = %q, want the edited content kept", got)
	}
}
