package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSelectControlPlanes(t *testing.T) {
	dir := controlPlanes(t, map[string]string{
		"README.md":          "managementMode: Provision",
		"b-provision.yaml":   withMode("b-provision", "managementMode: Provision"),
		"a-observe.yaml":     withMode("a-observe", "managementMode: ObserveOnly"),
		"d-deprovision.yaml": withMode("d-deprovision", "managementMode: Deprovision"),
		"c-deprovision.yaml": withMode("c-deprovision", `managementMode: "Deprovision" # quoted`),
		"full.yaml":          withMode("full", "managementMode: Full"),
		"lowercase.yaml":     withMode("lowercase", "managementMode: provision"),
		"no-mode.yaml":       withMode("no-mode", "location: westeurope"),
		"no-parameters.yaml": "metadata: {name: no-parameters}\nspec: {managementMode: Provision}\n",
		"no-spec.yaml":       "metadata: {name: no-spec}\n",
		// Files that neither run reads.
		"provision.tmpl.yaml":   withMode("template-provision", "managementMode: Provision"),
		"deprovision.tmpl.yaml": withMode("template-deprovision", "managementMode: Deprovision"),
		".provision.yaml":       withMode("hidden-provision", "managementMode: Provision"),
		".deprovision.yaml":     withMode("hidden-deprovision", "managementMode: Deprovision"),
		"provision.yml":         withMode("yml-provision", "managementMode: Provision"),
		"provision.yaml.bak":    withMode("bak-provision", "managementMode: Provision"),
	})
	for _, tc := range []struct {
		name         string
		decommission bool
		want         []string
	}{
		{"reconcile", false, []string{"a-observe", "b-provision"}},
		{"decommission", true, []string{"c-deprovision", "d-deprovision"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			selected, err := selectControlPlanes(dir, tc.decommission)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, controlPlane := range selected {
				got = append(got, controlPlane["metadata"].(map[string]any)["name"].(string))
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("selected %q, want %q", got, tc.want)
			}
		})
	}
}

// The control plane is applied as its file has it.
func TestSelectControlPlanesKeepsTheFile(t *testing.T) {
	dir := controlPlanes(t, map[string]string{"cp.yaml": `
apiVersion: azure.platform.upbound.io/v1alpha1
kind: ControlPlane
metadata: {name: cp, namespace: default}
spec:
  parameters:
    managementMode: Provision
    version: "1.34"
    nodes: {count: 2}
    backup: {enabled: "yes"}
`})
	want := map[string]any{
		"apiVersion": "azure.platform.upbound.io/v1alpha1",
		"kind":       "ControlPlane",
		"metadata":   map[string]any{"name": "cp", "namespace": "default"},
		"spec": map[string]any{"parameters": map[string]any{
			"managementMode": "Provision",
			"version":        "1.34",
			"nodes":          map[string]any{"count": 2.0},
			"backup":         map[string]any{"enabled": "yes"},
		}},
	}
	selected, err := selectControlPlanes(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(selected) != 1 || !reflect.DeepEqual(selected[0], want) {
		t.Errorf("selected %v, want only %v", selected, want)
	}
}

// A file that can't be read as one control plane stops the run, instead of being left out of it.
func TestSelectControlPlanesRejects(t *testing.T) {
	for name, tc := range map[string]struct{ content, want string }{
		"an empty file":   {"# nothing yet\n", "cp.yaml: the file is empty"},
		"invalid YAML":    {"spec: [", "cp.yaml: error converting YAML"},
		"a second object": {withMode("one", "managementMode: Full") + "---\n" + withMode("two", "managementMode: Provision"), "cp.yaml: more than one YAML document"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := controlPlanes(t, map[string]string{"cp.yaml": tc.content})
			selected, err := selectControlPlanes(dir, false)
			if err == nil {
				t.Fatalf("selected %v, want an error", selected)
			}
			if got := strings.TrimPrefix(err.Error(), dir+"/"); !strings.HasPrefix(got, tc.want) {
				t.Errorf("error %q, want %q", got, tc.want)
			}
		})
	}
}

func withMode(name, parameter string) string {
	return "metadata:\n  name: " + name + "\nspec:\n  parameters:\n    " + parameter + "\n"
}

func controlPlanes(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
