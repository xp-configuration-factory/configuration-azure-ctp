// Package main generates one E2ETest from the control planes declared under controlplanes/. It is the same program in
// tests/provision/reconcile and tests/provision/decommission, which differ in the constant decommission only:
//
//   - reconcile takes the files whose managementMode is Provision or ObserveOnly. Their control planes are created,
//     imported or updated, and stay in Azure when the test deletes the XRs.
//   - decommission takes the files whose managementMode is Deprovision. Their control planes are imported and then
//     deleted, in Azure too, except the storage account of their backups. No other control plane is in that run, so it is over when no managed resource is left.
//
// .github/workflows/provision.yaml runs both, controlplanes/README.md describes them. They act on a real Azure subscription.
//
// The output holds the Azure credentials in a Secret. Run the program by hand only with a dummy value
// (UP_CLOUD_CREDENTIALS=ZHVtbXk= go run .), and never print or save the output with real ones.
package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"k8s.io/utils/ptr"
	"sigs.k8s.io/yaml"
	goyaml "sigs.k8s.io/yaml/goyaml.v2"

	metav1 "dev.upbound.io/models/io/k8s/meta/v1"
	metav1alpha1 "dev.upbound.io/models/io/upbound/dev/meta/v1alpha1"
)

// decommission selects the control planes to delete. Without it, it is those to reconcile.
const decommission = false

const (
	// A namespaced ProviderConfig reads its Secret from its own namespace, and default is there on every new cluster.
	namespace  = "default"
	secretName = "azure-creds"
	secretKey  = "credentials"
)

func main() {
	// The value is the JSON of a service principal in base64, as a Secret's data has it.
	creds := cmp.Or(os.Getenv("UP_CLOUD_CREDENTIALS"), os.Getenv("AZURE_CREDS"))
	if creds == "" {
		fail("no Azure credentials: neither UP_CLOUD_CREDENTIALS nor AZURE_CREDS is set")
	}
	dir, err := findControlPlanes()
	if err != nil {
		fail("%v", err)
	}
	manifests, err := selectControlPlanes(dir, decommission)
	if err != nil {
		fail("%v", err)
	}
	// The runner takes an empty set of tests for a success, so a run that provisions nothing would be green.
	if len(manifests) == 0 {
		fail("no file in %s has a managementMode that this run acts on", dir)
	}
	// The test runner expects an "items" array, one entry per test.
	out, err := yaml.Marshal(map[string]any{"items": []any{e2eTest(creds, manifests)}})
	if err != nil {
		fail("encoding YAML: %v", err)
	}
	fmt.Print(string(out))
}

func e2eTest(creds string, manifests []metav1alpha1.E2ETestSpecManifestsItem) metav1alpha1.E2ETest {
	name, cleanupTimeoutSeconds := "reconcile", 600
	if decommission {
		// The deletion in Azure takes about 15 minutes. A reconcile deletes nothing there.
		name, cleanupTimeoutSeconds = "decommission", 1800
	}
	return metav1alpha1.E2ETest{
		APIVersion: ptr.To(metav1alpha1.E2ETestAPIVersionmetaDevUpboundIoV1Alpha1),
		Kind:       ptr.To(metav1alpha1.E2ETestKindE2ETest),
		Metadata:   &metav1.ObjectMeta{Name: ptr.To(name)},
		Spec: &metav1alpha1.E2ETestSpec{
			Crossplane: &metav1alpha1.E2ETestSpecCrossplane{
				// Pinned to v2: the package has a ManagedResourceActivationPolicy, which Crossplane v1 doesn't know.
				// Where a channel resolves to v1, the package never gets healthy and the run ends with "failed to
				// install package: context deadline exceeded". Any v2 release works.
				AutoUpgrade: &metav1alpha1.E2ETestSpecCrossplaneAutoUpgrade{
					Channel: ptr.To(metav1alpha1.E2ETestSpecCrossplaneAutoUpgradeChannelNone),
				},
				State:   ptr.To(metav1alpha1.E2ETestSpecCrossplaneStateRunning),
				Version: ptr.To("2.5.0-up.2"),
			},
			DefaultConditions:     &[]string{"Ready"},
			Manifests:             &manifests,
			ExtraResources:        ptr.To(azureAccess(creds)),
			SkipDelete:            ptr.To(false),
			TimeoutSeconds:        ptr.To(5400),
			SetupTimeoutSeconds:   ptr.To(600),
			CleanupTimeoutSeconds: ptr.To(cleanupTimeoutSeconds),
		},
	}
}

// azureAccess is the Secret with the credentials and the ProviderConfig that the control planes use.
func azureAccess(creds string) []metav1alpha1.E2ETestSpecExtraResourcesItem {
	return []metav1alpha1.E2ETestSpecExtraResourcesItem{
		{
			"apiVersion": "v1",
			"kind":       "Secret",
			"metadata":   map[string]any{"name": secretName, "namespace": namespace},
			"type":       "Opaque",
			"data":       map[string]any{secretKey: creds},
		},
		{
			"apiVersion": "azure.m.upbound.io/v1beta1",
			"kind":       "ProviderConfig",
			"metadata":   map[string]any{"name": "default", "namespace": namespace},
			"spec": map[string]any{"credentials": map[string]any{
				"source":    "Secret",
				"secretRef": map[string]any{"namespace": namespace, "name": secretName, "key": secretKey},
			}},
		},
	}
}

// findControlPlanes looks for the repository's controlplanes/, from the working directory upwards.
func findControlPlanes() (string, error) {
	start, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for dir := start; ; dir = filepath.Dir(dir) {
		found := filepath.Join(dir, "controlplanes")
		if info, err := os.Stat(found); err == nil && info.IsDir() {
			return found, nil
		}
		if dir == filepath.Dir(dir) {
			return "", fmt.Errorf("no directory controlplanes in %s or above it", start)
		}
	}
}

// selectControlPlanes reads the control planes in dir that a run acts on, in the order of their file names. It takes
// the files that the workflow's shell loop takes: *.yaml without hidden files and without templates.
func selectControlPlanes(dir string, decommission bool) ([]metav1alpha1.E2ETestSpecManifestsItem, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var selected []metav1alpha1.E2ETestSpecManifestsItem
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".yaml") || strings.HasSuffix(name, ".tmpl.yaml") || strings.HasPrefix(name, ".") {
			continue
		}
		controlPlane, err := readControlPlane(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if isSelected(controlPlane, decommission) {
			selected = append(selected, controlPlane)
		}
	}
	return selected, nil
}

// isSelected goes by an explicit managementMode only. A file without one, or with Full, belongs to neither run.
func isSelected(controlPlane map[string]any, decommission bool) bool {
	spec, _ := controlPlane["spec"].(map[string]any)
	parameters, _ := spec["parameters"].(map[string]any)
	switch parameters["managementMode"] {
	case "Provision", "ObserveOnly":
		return !decommission
	case "Deprovision":
		return decommission
	default:
		return false
	}
}

func readControlPlane(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var controlPlane map[string]any
	if err := yaml.Unmarshal(raw, &controlPlane); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if controlPlane == nil {
		return nil, fmt.Errorf("%s: the file is empty", path)
	}
	// Unmarshal reads the first document and says nothing about others: a control plane there would be ignored.
	documents := goyaml.NewDecoder(bytes.NewReader(raw))
	if err := documents.Decode(new(any)); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if err := documents.Decode(new(any)); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%s: more than one YAML document, want one control plane per file", path)
	}
	return controlPlane, nil
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}
