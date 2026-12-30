// Package main generates the E2ETest of the ControlPlane: one real AKS cluster with the whole stack, applied, waited for
// until it is Ready, and deleted.
//
// The one ControlPlane covers UXP with its backup to a storage account through AKS Workload Identity, k8gb (the operator
// and CoreDNS behind an Azure load balancer) and Argo CD (its UI behind a Gateway, and the root Application). These bring
// in cert-manager and Envoy Gateway. The XR is Ready only when every composed resource is, so Ready covers all of them.
//
// It is an installation test. DNS failover isn't tested: nothing delegates the zone to k8gb. No backup is taken: the test
// sets no schedule. It has no UXP license, which none of this needs.
//
// An E2ETest waits for conditions and can't look at a status field. To check by hand while it runs:
// status.controlplane.k8gb.coreDNSEndpoint of the ControlPlane has the address of k8gb's CoreDNS.
//
// It needs Azure quota in eastus for two Standard_D2s_v3 nodes and the load balancers of the add-ons, and takes 40 to 70
// minutes. The ProviderConfig authenticates by workload identity federation: the output holds no secret.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"k8s.io/utils/ptr"
	"sigs.k8s.io/yaml"

	metav1 "dev.upbound.io/models/io/k8s/meta/v1"
	metav1alpha1 "dev.upbound.io/models/io/upbound/dev/meta/v1alpha1"
	azurev1beta1 "dev.upbound.io/models/io/upbound/m/azure/v1beta1"
	platformazurev1alpha1 "dev.upbound.io/models/io/upbound/platform/azure/v1alpha1"
)

const (
	// The test logs in to Azure as the app dare-oidc-provider, which accepts a token only if one of its federated
	// identity credentials has the token's subject. The subject has the test's name in it:
	//   mcp:solutions/configuration-azure-ctp-uptest-controlplane:provider:provider-azure
	// (issuer https://proidc.upbound.io, audience api://AzureADTokenExchange). The app has the 20 credentials that Azure
	// allows it, so keep this one test and its name. Another name, or a second test, needs a credential of its own first.
	testName = "controlplane"

	xrName    = "e2e-test-cp"
	namespace = "platform"

	// The resource group, the network, the cluster, k8gb's address and the identity of the backups are named after the
	// id: two runs at the same time in one subscription would fight over them, and leftovers of a run are found by it.
	id = "e2e-azure-ctp-test"
	// Names of storage accounts are unique across all of Azure: 3 to 24 lowercase letters and digits.
	backupStorageAccount = "e2eazurectptestbackup"
)

func main() {
	manifests := resourcesToItems[metav1alpha1.E2ETestSpecManifestsItem](
		controlPlane(),
	)
	extraResources := resourcesToItems[metav1alpha1.E2ETestSpecExtraResourcesItem](
		map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": namespace}},
		providerConfig(),
	)
	test := metav1alpha1.E2ETest{
		APIVersion: ptr.To(metav1alpha1.E2ETestAPIVersionmetaDevUpboundIoV1Alpha1),
		Kind:       ptr.To(metav1alpha1.E2ETestKindE2ETest),
		Metadata:   &metav1.ObjectMeta{Name: ptr.To(testName)},
		Spec: &metav1alpha1.E2ETestSpec{
			Crossplane: &metav1alpha1.E2ETestSpecCrossplane{
				// Pinned to v2: the package has a ManagedResourceActivationPolicy, which Crossplane v1 doesn't know,
				// and a channel can resolve to v1.
				AutoUpgrade: &metav1alpha1.E2ETestSpecCrossplaneAutoUpgrade{
					Channel: ptr.To(metav1alpha1.E2ETestSpecCrossplaneAutoUpgradeChannelNone),
				},
				Version: ptr.To("2.5.0-up.2"),
			},
			DefaultConditions:     &[]string{"Ready"},
			Manifests:             &manifests,
			ExtraResources:        &extraResources,
			SkipDelete:            ptr.To(false),
			TimeoutSeconds:        ptr.To(5400),
			CleanupTimeoutSeconds: ptr.To(1800),
		},
	}
	// The test runner expects an "items" array, one entry per test.
	out, err := yaml.Marshal(map[string]any{"items": []any{test}})
	if err != nil {
		fmt.Fprintf(os.Stderr, "encoding YAML: %v\n", err)
		os.Exit(1)
	}
	fmt.Print(string(out))
}

// controlPlane is the ControlPlane under test, with the backup and every add-on that needs no license.
func controlPlane() platformazurev1alpha1.ControlPlane {
	return platformazurev1alpha1.ControlPlane{
		APIVersion: ptr.To(platformazurev1alpha1.ControlPlaneAPIVersionazurePlatformUpboundIoV1Alpha1),
		Kind:       ptr.To(platformazurev1alpha1.ControlPlaneKindControlPlane),
		Metadata:   &metav1.ObjectMeta{Name: ptr.To(xrName), Namespace: ptr.To(namespace)},
		Spec: &platformazurev1alpha1.ControlPlaneSpec{
			Parameters: &platformazurev1alpha1.ControlPlaneSpecParameters{
				ID:       ptr.To(id),
				Location: ptr.To("eastus"),
				Version:  ptr.To(platformazurev1alpha1.ControlPlaneSpecParametersVersion134),
				// Everything the test makes in Azure goes with its control plane, the storage account too.
				ManagementMode: ptr.To(platformazurev1alpha1.ControlPlaneSpecParametersManagementModeFull),
				Nodes: &platformazurev1alpha1.ControlPlaneSpecParametersNodes{
					Count:  ptr.To(2),
					VMSize: ptr.To("Standard_D2s_v3"),
				},
				Backup: &platformazurev1alpha1.ControlPlaneSpecParametersBackup{
					Enabled:  ptr.To(platformazurev1alpha1.ControlPlaneSpecParametersBackupEnabledyes),
					Location: ptr.To(backupStorageAccount + "/uxp-backups"),
				},
				K8Gb: &platformazurev1alpha1.ControlPlaneSpecParametersK8Gb{
					Enabled:    ptr.To(platformazurev1alpha1.ControlPlaneSpecParametersK8GbEnabledyes),
					DNSZone:    ptr.To("gslb.example.com"),
					ParentZone: ptr.To("example.com"),
					Strategy:   ptr.To(platformazurev1alpha1.ControlPlaneSpecParametersK8GbStrategyfailover),
				},
				Argocd: &platformazurev1alpha1.ControlPlaneSpecParametersArgocd{
					Enabled:  ptr.To(platformazurev1alpha1.ControlPlaneSpecParametersArgocdEnabledyes),
					Hostname: ptr.To("argocd.example.com"),
					URL:      ptr.To("https://github.com/argoproj/argocd-example-apps"),
				},
			},
		},
	}
}

// providerConfig authenticates the Azure providers with the e2e identity, by workload identity federation.
func providerConfig() azurev1beta1.ProviderConfig {
	return azurev1beta1.ProviderConfig{
		APIVersion: ptr.To(azurev1beta1.ProviderConfigAPIVersionazureMUpboundIoV1Beta1),
		Kind:       ptr.To(azurev1beta1.ProviderConfigKindProviderConfig),
		Metadata:   &metav1.ObjectMeta{Name: ptr.To("default"), Namespace: ptr.To(namespace)},
		Spec: &azurev1beta1.ProviderConfigSpec{
			Credentials: &azurev1beta1.ProviderConfigSpecCredentials{
				Source: ptr.To(azurev1beta1.ProviderConfigSpecCredentialsSourceUpbound),
			},
			ClientID:       ptr.To("bcf40abd-283c-494b-b186-03d6c864be51"),
			TenantID:       ptr.To("b9925bc4-8383-4c37-b9d2-fa456d1bb1c7"),
			SubscriptionID: ptr.To("038f2b7c-3265-43b8-8624-c9ad5da610a8"),
		},
	}
}

// resourcesToItems converts typed resources and plain maps into the item type of a test field.
func resourcesToItems[T any](resources ...any) []T {
	items := make([]T, 0, len(resources))
	for _, r := range resources {
		var item T
		bs, err := json.Marshal(r)
		if err == nil {
			err = json.Unmarshal(bs, &item)
		}
		if err != nil {
			panic(fmt.Sprintf("converting item: %v", err))
		}
		items = append(items, item)
	}
	return items
}
