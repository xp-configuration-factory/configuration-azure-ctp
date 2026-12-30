package main

import (
	"slices"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
)

// The namespace in the new cluster that UXP runs in, and its controller there.
// The controller's service account is the one that writes the backups.
const (
	uxpNamespace  = "crossplane-system"
	uxpController = "upbound-controller-manager"
)

// uxp is Upbound Crossplane in the cluster.
type uxp struct{ noValidate }

func (uxp) Build(in *input) (built, error) {
	manager := map[string]any{
		"metering": map[string]any{
			"podSecurityContext": map[string]any{
				"fsGroup":             65532,
				"fsGroupChangePolicy": "OnRootMismatch",
			},
		},
	}
	if args := featureArgs(in); len(args) > 0 {
		manager["args"] = args
	}
	if id := controllerClientID(in); id != "" {
		// The chart sets these on the controller's service account and on its pod
		// template, so the upgrade that adds the id also replaces the pod.
		manager["customAnnotations"] = map[string]any{workloadIdentityClientID: id}
	}
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyUXPRelease: release(in, readyOnceDeployed(in, keyUXPRelease), &helmv1beta1.ReleaseSpecForProvider{
			Chart:               chart("crossplane", "oci://xpkg.upbound.io/upbound", in.uxpVersion),
			Namespace:           ptr.To(uxpNamespace),
			SkipCreateNamespace: ptr.To(false),
			Wait:                ptr.To(true),
			WaitTimeout:         ptr.To("20m"),
			Values:              &map[string]any{"upbound": map[string]any{"manager": manager}},
		}),
	})
	return built{
		resources: resources,
		edges: []usageEdge{clusterOutlives("usage-release-aks", keyUXPRelease,
			"UXP Helm Release must finish uninstalling before the AKS cluster is deleted")},
	}, err
}

// controllerClientID is the client id that the chart gives UXP's controller for
// the backups. Whenever it changes, the controller restarts.
//
// While the service account has another id, the release stays as it is. Helm's
// server-side apply doesn't take over the field from backup-sa, so the upgrade
// would fail, and provider-helm doesn't try a failed one again.
func controllerClientID(in *input) string {
	if !in.backup.enabled {
		return ""
	}
	current := in.observedString(keyBackupServiceAccount, "status.atProvider.manifest."+clientIDAnnotation)
	if current != "" && current != in.backupClientID {
		return in.releasedClientID()
	}
	return in.backupClientID
}

// controllerHasIdentity reports whether UXP's controller runs with the identity of
// the backups. The upgrade that gives it the client id takes minutes, in which the
// release has the id in its spec and is still ready from before.
func controllerHasIdentity(in *input) bool {
	id := in.releasedClientID()
	return id != "" && id == in.backupClientID && in.readyAsSpecified(keyUXPRelease)
}

// releasedClientID is the client id that uxp-release has, empty while it has none.
func (in *input) releasedClientID() string {
	return in.observedString(keyUXPRelease, "spec.forProvider.values.upbound.manager.customAnnotations["+workloadIdentityClientID+"]")
}

// featureArgs turn on the features of UXP once they are installed and licensed.
// One that is on stays on until the user switches it off.
func featureArgs(in *input) []string {
	on := in.observedStrings(keyUXPRelease, "spec.forProvider.values.upbound.manager.args")
	var args []string
	add := func(arg string, enabled, installed bool) {
		if enabled && (installed && in.licensed || slices.Contains(on, arg)) {
			args = append(args, arg)
		}
	}
	add("--enable-provider-vpa", in.vpa.enabled, in.deployed[keyVPARelease])
	add("--enable-knative-runtime", in.knative.enabled, in.knativeServes)
	return args
}
