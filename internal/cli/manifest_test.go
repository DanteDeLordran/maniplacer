package cli

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestDecodeYAMLDocumentsReadsEveryDocument(t *testing.T) {
	docs, err := decodeYAMLDocuments([]byte("---\nkind: A\n---\n---\nkind: B\n---\n"))
	if err != nil {
		t.Fatalf("decodeYAMLDocuments() error = %v", err)
	}

	var got []string
	for _, doc := range docs {
		got = append(got, doc.Value.(map[string]any)["kind"].(string))
	}
	if want := []string{"A", "B"}; !slices.Equal(got, want) {
		t.Errorf("decoded kinds = %v, want %v", got, want)
	}
	if docs[0].Index != 1 || docs[1].Index != 3 {
		t.Errorf("document indexes = %d, %d; want 1, 3", docs[0].Index, docs[1].Index)
	}
}

func TestDecodeYAMLDocumentsReportsFailingDocument(t *testing.T) {
	_, err := decodeYAMLDocuments([]byte("kind: A\n---\nkind: B\n---\nbroken: [\n"))
	if err == nil || !strings.Contains(err.Error(), "document 3") {
		t.Fatalf("decodeYAMLDocuments() error = %v, want it to name document 3", err)
	}
}

func TestDecodeYAMLDocumentsAcceptsEmptyInput(t *testing.T) {
	for _, input := range []string{"", "# only a comment\n", "---\n"} {
		docs, err := decodeYAMLDocuments([]byte(input))
		if err != nil || len(docs) != 0 {
			t.Errorf("decodeYAMLDocuments(%q) = %v, %v; want no documents", input, docs, err)
		}
	}
}

func TestCheckNamespace(t *testing.T) {
	tests := []struct {
		name    string
		yaml    string
		wantErr bool
	}{
		{"no metadata", "kind: A\n", false},
		{"no namespace", "kind: A\nmetadata: {name: a}\n", false},
		{"empty namespace", "kind: A\nmetadata: {name: a, namespace: ''}\n", false},
		{"target namespace", "kind: A\nmetadata: {name: a, namespace: staging}\n", false},
		{"other namespace", "kind: A\nmetadata: {name: a, namespace: production}\n", true},
		{"not a mapping", "- a\n", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			docs, err := decodeYAMLDocuments([]byte(tt.yaml))
			if err != nil {
				t.Fatalf("decodeYAMLDocuments() error = %v", err)
			}

			err = checkNamespace(docs[0], "staging")
			if (err != nil) != tt.wantErr {
				t.Errorf("checkNamespace() error = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestIsVersionName(t *testing.T) {
	tests := map[string]bool{
		"2026-12-02_18-09-03":        true,
		"2026-12-02_18-09-03.123456": true,
		"2026-12-02_18-09-03.123":    false,
		"2026-12-02":                 false,
		".staging":                   false,
		"notes":                      false,
	}

	for name, want := range tests {
		if got := isVersionName(name); got != want {
			t.Errorf("isVersionName(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestVersionNamesSortChronologically(t *testing.T) {
	base := time.Date(2026, 12, 2, 18, 9, 3, 0, time.UTC)
	want := []string{
		base.Format("2006-01-02_15-04-05"), // written by earlier releases
		base.Format(versionLayout),
		base.Add(time.Microsecond).Format(versionLayout),
		base.Add(999 * time.Millisecond).Format(versionLayout),
		base.Add(time.Second).Format(versionLayout),
	}

	got := slices.Clone(want)
	slices.Reverse(got)
	sort.Strings(got)

	if !slices.Equal(got, want) {
		t.Errorf("sorted version names = %v, want %v", got, want)
	}
}

func TestGetLatestManifestIgnoresNonVersions(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"2026-12-02_18-09-03", "2026-12-02_18-09-03.000001", ".staging", "zz-notes"} {
		if err := os.Mkdir(filepath.Join(dir, name), 0755); err != nil {
			t.Fatalf("could not create %s: %v", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "2099-01-01_00-00-00"), nil, 0644); err != nil {
		t.Fatalf("could not create file: %v", err)
	}

	latest, err := getLatestManifest(dir)
	if err != nil {
		t.Fatalf("getLatestManifest() error = %v", err)
	}
	if want := filepath.Join(dir, "2026-12-02_18-09-03.000001"); latest != want {
		t.Errorf("getLatestManifest() = %q, want %q", latest, want)
	}
}

func TestGetLatestManifestRequiresAVersion(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "notes"), 0755); err != nil {
		t.Fatalf("could not create dir: %v", err)
	}

	if _, err := getLatestManifest(dir); err == nil {
		t.Fatal("getLatestManifest() error = nil, want an error when no version exists")
	}
}

// stagedDir creates a staging directory holding a single file with content.
func stagedDir(t *testing.T, root, content string) string {
	t.Helper()

	dir, err := os.MkdirTemp(root, "stage-")
	if err != nil {
		t.Fatalf("could not create staging dir: %v", err)
	}
	writeTemplate(t, dir, "manifest.yaml", content)
	return dir
}

func TestPublishVersionRetriesTakenName(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "manifests")
	instant := time.Date(2026, 12, 2, 18, 9, 3, 0, time.UTC)

	first, err := publishVersion(stagedDir(t, root, "first"), output, func() time.Time { return instant })
	if err != nil {
		t.Fatalf("first publishVersion() error = %v", err)
	}

	times := []time.Time{instant, instant.Add(time.Microsecond)}
	second, err := publishVersion(stagedDir(t, root, "second"), output, func() time.Time {
		next := times[0]
		times = times[1:]
		return next
	})
	if err != nil {
		t.Fatalf("second publishVersion() error = %v", err)
	}

	if first == second {
		t.Fatalf("both versions published to %s", first)
	}
	if got := readFile(t, filepath.Join(first, "manifest.yaml")); got != "first" {
		t.Errorf("first version holds %q, want %q", got, "first")
	}
	if got := readFile(t, filepath.Join(second, "manifest.yaml")); got != "second" {
		t.Errorf("second version holds %q, want %q", got, "second")
	}
}

func TestPublishVersionGivesUpWithoutReplacing(t *testing.T) {
	root := t.TempDir()
	output := filepath.Join(root, "manifests")
	instant := time.Date(2026, 12, 2, 18, 9, 3, 0, time.UTC)
	clock := func() time.Time { return instant }

	first, err := publishVersion(stagedDir(t, root, "first"), output, clock)
	if err != nil {
		t.Fatalf("first publishVersion() error = %v", err)
	}

	staged := stagedDir(t, root, "second")
	if _, err := publishVersion(staged, output, clock); err == nil {
		t.Fatal("publishVersion() error = nil, want an error when every name is taken")
	}

	if got := readFile(t, filepath.Join(first, "manifest.yaml")); got != "first" {
		t.Errorf("existing version holds %q, want %q", got, "first")
	}
	if _, err := os.Stat(staged); err != nil {
		t.Errorf("staged output was lost: %v", err)
	}
}
