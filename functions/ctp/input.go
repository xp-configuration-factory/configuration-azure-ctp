package main

import (
	"cmp"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"

	"github.com/crossplane/crossplane-runtime/v2/pkg/fieldpath"
	"github.com/crossplane/function-sdk-go/errors"
	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/request"
	"github.com/crossplane/function-sdk-go/resource"

	azurev1alpha1 "dev.upbound.io/models/io/upbound/platform/azure/v1alpha1"
)

const defaultNamespace = "default"

// lookupControlPlanes is the name of the lookup for the ControlPlanes of the
// management cluster.
const lookupControlPlanes = "allControlPlanes"

// lookupResourceGroup is the name of the lookup for the resource group that the
// Network makes.
const lookupResourceGroup = "networkResourceGroup"

// input is everything a run needs, read once from the request and never
// changed.
type input struct {
	*parameters

	namespace string // the XR's
	created   string // the XR's creationTimestamp, empty while it has none
	observed  map[resource.Name]resource.ObservedComposed

	deployed map[resource.Name]bool // the Releases whose chart is deployed
	ready    map[resource.Name]bool // the resources with the condition Ready

	// What the AKS reports, each empty until it does.
	clusterName   string
	runningVMSize string

	// resourceGroupID is the ID in Azure of the resource group that the Network makes,
	// empty until the provider reports it. It is only read for a backup.
	resourceGroupID string

	// The next three become part of resources, which keep them: while nothing reports
	// one any more, it is what the observed resource has.

	// oidcIssuer is that of the tokens of the cluster's service accounts, empty until
	// the AKS reports it.
	oidcIssuer string
	// backupClientID is what the identity of the backups reports, empty until it
	// does.
	backupClientID string
	// backupGrant lets that identity use the storage account. It is complete once
	// both have reported their ids.
	backupGrant roleGrant
	// sourceGrant lets that identity read the storage account to restore from, when
	// that isn't the control plane's own. Its scope is empty while nothing says where
	// that account is.
	sourceGrant roleGrant

	// restorable is true once UXP's controller can read the backup to restore.
	restorable bool
	// restored is true once there is a Restore, whatever became of it.
	restored bool

	// Knative Serving can be installed once cert-manager and the operator, which
	// bring its CRDs, are deployed.
	knativeInstallable bool
	knativeServes      bool

	// licenseHolder is the other ControlPlane that has the requested license, as
	// namespace/name, or empty.
	licenseHolder string
	// installedLicense is the Secret to install the license from, or nil.
	installedLicense *secretRef
	// licensed is false while a requested license isn't applied: the features
	// that need one wait for it.
	licensed bool

	k8gbPeerGeoTags string // comma-separated
	// k8gbGrant lets the cluster's identity use the reserved IP address of k8gb's
	// CoreDNS. It is complete once both have reported their ids, and lasts like
	// backupGrant.
	k8gbGrant       roleGrant
	coreDNSEndpoint string
	// k8gbGlueAddress is the reserved address, empty until CoreDNS answers on it.
	// From then on it stays until something says that CoreDNS no longer does.
	k8gbGlueAddress string

	lookups map[string]*fnv1.ResourceSelector
}

func newInput(req *fnv1.RunFunctionRequest) (*input, error) {
	oxr, err := request.GetObservedCompositeResource(req)
	if err != nil {
		return nil, errors.Wrap(err, "cannot get observed composite resource")
	}
	p, err := readParameters(oxr)
	if err != nil {
		return nil, err
	}
	observed, err := request.GetObservedComposedResources(req)
	if err != nil {
		return nil, errors.Wrap(err, "cannot get observed composed resources")
	}
	required, err := request.GetRequiredResources(req)
	if err != nil {
		return nil, errors.Wrap(err, "cannot get required resources")
	}

	in := &input{
		parameters: p,
		namespace:  cmp.Or(oxr.Resource.GetNamespace(), defaultNamespace),
		created:    stringAt(oxr.Resource.Object, "metadata.creationTimestamp"),
		observed:   observed,
		deployed:   map[resource.Name]bool{},
		ready:      map[resource.Name]bool{},
	}
	for name, o := range observed {
		in.deployed[name] = in.observedString(name, "status.atProvider.state") == "deployed"
		in.ready[name] = hasTrueCondition(o.Resource.Object, "status.conditions", "Ready")
	}
	in.clusterName = in.observedString(keyCluster, "status.aks.clusterName")
	in.runningVMSize = in.observedString(keyCluster, "status.aks.nodes.vmSize")
	in.oidcIssuer = cmp.Or(in.observedString(keyCluster, "status.aks.oidcUrl"),
		in.observedString(keyBackupFederation, "spec.forProvider.issuer"))
	// backup-sa comes before the release, which gets a new id later.
	in.backupClientID = cmp.Or(in.observedString(keyBackupIdentity, "status.atProvider.clientId"),
		in.observedString(keyBackupServiceAccount, "spec.forProvider.manifest."+clientIDAnnotation),
		in.releasedClientID())
	in.backupGrant = in.lastingGrant(keyBackupRole, roleGrant{
		principalID: in.observedString(keyBackupIdentity, "status.atProvider.principalId"),
		scope:       in.observedString(keyBackupStorageAccount, "status.atProvider.id"),
	})
	in.knativeInstallable = in.deployed[keyCertManagerRelease] && in.deployed[keyKnativeOperatorRelease]
	in.knativeServes = in.knativeInstallable && in.exists(keyKnativeServing) &&
		hasTrueCondition(observed[keyKnativeServing].Resource.Object, "status.atProvider.manifest.status.conditions", "Ready")

	in.lookups = map[string]*fnv1.ResourceSelector{}
	if p.license != nil || p.k8gb.enabled {
		// Every ControlPlane in every namespace. The empty set of labels is
		// explicit: a selector without any criterion is invalid.
		in.lookups[lookupControlPlanes] = &fnv1.ResourceSelector{
			ApiVersion: oxr.Resource.GetAPIVersion(),
			Kind:       oxr.Resource.GetKind(),
			Match:      &fnv1.ResourceSelector_MatchLabels{MatchLabels: &fnv1.MatchLabels{}},
		}
	}
	if p.backup.enabled {
		in.lookups[lookupResourceGroup] = &fnv1.ResourceSelector{
			ApiVersion: "azure.m.upbound.io/v1beta1",
			Kind:       "ResourceGroup",
			Namespace:  ptr.To(in.namespace),
			Match:      &fnv1.ResourceSelector_MatchLabels{MatchLabels: &fnv1.MatchLabels{Labels: p.networkLabels()}},
		}
	}
	for _, r := range required[lookupResourceGroup] {
		in.resourceGroupID = cmp.Or(in.resourceGroupID, stringAt(r.Resource.Object, "status.atProvider.id"))
	}
	var controlPlanes []*unstructured.Unstructured
	for _, r := range required[lookupControlPlanes] {
		controlPlanes = append(controlPlanes, r.Resource)
	}
	in.readLicense(&oxr.Resource.Unstructured, controlPlanes)
	in.readK8gb(&oxr.Resource.Unstructured, controlPlanes)
	in.readStorage()
	in.readRestore()
	return in, nil
}

func readParameters(oxr *resource.Composite) (*parameters, error) {
	var xr struct {
		Spec struct {
			Parameters azurev1alpha1.ControlPlaneSpecParameters `json:"parameters"`
		} `json:"spec"`
	}
	if err := convertViaJSON(&xr, oxr.Resource); err != nil {
		return nil, errors.Wrap(err, "cannot convert composite resource")
	}
	return parseParameters(&xr.Spec.Parameters), nil
}

func (in *input) exists(name resource.Name) bool {
	_, ok := in.observed[name]
	return ok
}

// observedString is empty when the resource or the field isn't there.
func (in *input) observedString(name resource.Name, path string) string {
	if !in.exists(name) {
		return ""
	}
	return stringAt(in.observed[name].Resource.Object, path)
}

// observedStrings is nil when the resource or the list isn't there.
func (in *input) observedStrings(name resource.Name, path string) []string {
	if !in.exists(name) {
		return nil
	}
	list, _ := fieldpath.Pave(in.observed[name].Resource.Object).GetStringArray(path)
	return list
}

// observedObject is nil when the resource or the field isn't there.
func (in *input) observedObject(name resource.Name, path string) map[string]any {
	if !in.exists(name) {
		return nil
	}
	v, _ := fieldpath.Pave(in.observed[name].Resource.Object).GetValue(path)
	m, _ := v.(map[string]any)
	return m
}

// readyAsSpecified reports whether the resource is ready with the spec that it has.
// The condition can still be that of the spec before. Only a provider that sets the
// condition's observedGeneration tells, as provider-helm does.
func (in *input) readyAsSpecified(name resource.Name) bool {
	if !in.ready[name] {
		return false
	}
	object := in.observed[name].Resource.Object
	generation, err := fieldpath.Pave(object).GetValue("metadata.generation")
	return err == nil && trueCondition(object, "status.conditions", "Ready")["observedGeneration"] == generation
}

// stringAt is empty when the field isn't there.
func stringAt(object map[string]any, path string) string {
	s, _ := fieldpath.Pave(object).GetString(path)
	return s
}

func hasTrueCondition(object map[string]any, path, conditionType string) bool {
	return trueCondition(object, path, conditionType) != nil
}

// trueCondition is nil when there is no such condition, or it isn't true.
func trueCondition(object map[string]any, path, conditionType string) map[string]any {
	v, _ := fieldpath.Pave(object).GetValue(path)
	conditions, _ := v.([]any)
	for _, c := range conditions {
		if m, _ := c.(map[string]any); m["type"] == conditionType && m["status"] == "True" {
			return m
		}
	}
	return nil
}
