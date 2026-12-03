package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/dantedelordran/maniplacer/internal/utils"
	"gopkg.in/yaml.v3"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// yamlDocument is one non-empty document of a YAML stream.
type yamlDocument struct {
	// Index is the 1-based position of the document in the stream, counting
	// empty documents.
	Index int
	Value any
}

// decodeYAMLDocuments decodes every document of a YAML stream. Empty documents,
// such as those left by a leading or trailing '---', are skipped.
func decodeYAMLDocuments(data []byte) ([]yamlDocument, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))

	var docs []yamlDocument
	for index := 1; ; index++ {
		var value any
		err := decoder.Decode(&value)
		if errors.Is(err, io.EOF) {
			return docs, nil
		}
		if err != nil {
			return nil, fmt.Errorf("document %d: %w", index, err)
		}
		if value != nil {
			docs = append(docs, yamlDocument{Index: index, Value: value})
		}
	}
}

// checkNamespace returns an error if a document sets metadata.namespace to
// anything other than namespace. Documents without a namespace pass: apply
// gives namespaced resources the target namespace and leaves cluster-scoped
// ones without one.
func checkNamespace(doc yamlDocument, namespace string) error {
	fields, ok := doc.Value.(map[string]any)
	if !ok {
		return nil
	}

	value, found, err := unstructured.NestedFieldNoCopy(fields, "metadata", "namespace")
	if err != nil || !found || value == nil || value == "" || value == namespace {
		return nil
	}

	obj := unstructured.Unstructured{Object: fields}
	return fmt.Errorf("document %d (%s %q) sets namespace %q, but the target namespace is %q",
		doc.Index, obj.GetKind(), obj.GetName(), fmt.Sprint(value), namespace)
}

// versionLayout names manifest versions. Microseconds keep quick successive
// runs apart, and the names sort lexicographically in chronological order,
// after the second-precision names that earlier releases wrote.
const versionLayout = "2006-01-02_15-04-05.000000"

// versionNamePattern matches current version names and the second-precision
// names written by earlier releases.
var versionNamePattern = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2}(\.\d{6})?$`)

func isVersionName(name string) bool {
	return versionNamePattern.MatchString(name)
}

// publishVersion moves a fully written staging directory into outputDir as a
// new version. The rename is what makes the version visible, so apply never
// sees a partial one. If the name is taken, for example by a run in the same
// microsecond, it retries with a later timestamp instead of merging outputs.
func publishVersion(stagingDir, outputDir string, now func() time.Time) (string, error) {
	if err := os.MkdirAll(outputDir, utils.DirPermission); err != nil {
		return "", fmt.Errorf("could not create output directory '%s': %w", outputDir, err)
	}

	const attempts = 10
	for range attempts {
		dest := filepath.Join(outputDir, now().Format(versionLayout))

		// A rename can replace an existing empty directory, so check first. A
		// run that publishes this name in between makes the rename fail, since
		// published versions are never empty.
		if _, err := os.Lstat(dest); err == nil {
			time.Sleep(time.Millisecond)
			continue
		}

		err := os.Rename(stagingDir, dest)
		if err == nil {
			return dest, nil
		}
		if _, statErr := os.Lstat(dest); statErr != nil {
			return "", fmt.Errorf("could not publish manifests to '%s': %w", dest, err)
		}
		time.Sleep(time.Millisecond)
	}

	return "", fmt.Errorf("could not find an unused version name in '%s'", outputDir)
}
