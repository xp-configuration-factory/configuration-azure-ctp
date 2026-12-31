package main

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"k8s.io/utils/ptr"

	azurev1alpha1 "dev.upbound.io/models/io/upbound/platform/azure/v1alpha1"
)

// The values of spec.parameters.managementMode that a rule looks at.
const (
	modeProvision   = "Provision"
	modeObserveOnly = "ObserveOnly"
	modeDeprovision = "Deprovision"
	modeFull        = "Full"
)

// modePolicies are the management policies of a managementMode. Provision and
// ObserveOnly never include Delete, so the control plane stays when its XR is
// removed. Deprovision is the signal to tear it down: it imports and deletes,
// but has no Update and no LateInitialize, because a drifted or broken cluster
// must not have changes pushed to it on the way out.
var modePolicies = map[string][]string{
	modeProvision:   {"Observe", "Create", "Update", "LateInitialize"},
	modeObserveOnly: {"Observe"},
	modeFull:        {"*"},
	modeDeprovision: {"Create", "Delete", "Observe"},
}

// parameters are the XR's spec.parameters, defaulted.
type parameters struct {
	id                 string
	location           string // a region
	providerConfigName string // of the Azure resources
	managementMode     string

	addressRange, subnetRange string

	kubernetesVersion string
	nodeCount         int
	vmSize            *string
	availabilityZones []string

	uxpVersion string
	backup     backupParameters
	license    *secretRef // nil: no license is asked for
	vpa        autoscalingParameters
	knative    feature
	k8gb       k8gbParameters
	argoCD     argoCDParameters
}

// feature is an add-on. The status reports one that is mentioned, also when it
// is off.
type feature struct{ mentioned, enabled bool }

// autoscalingParameters are the autoscaling of UXP's providers. The bounds are
// quantities by resource name, "cpu" and "memory", without those that aren't set.
type autoscalingParameters struct {
	feature
	minAllowed, maxAllowed map[string]any
}

type backupParameters struct {
	enabled bool
	// location is where the backups go: that of the XR, unless another container is in
	// use already (readStorage). located is whether the XR has one, which is optional,
	// and refused is the XR's where it isn't the one in use. The other two can be empty.
	location blobContainer
	located  bool
	refused  blobContainer
	// accountObject is the metadata.name of the Account that is there, or empty.
	accountObject string
	// region may differ from the cluster's, so that the backups survive the loss
	// of that one.
	region   string
	schedule string

	// Both are empty when nothing is to be restored.
	restoreFrom blobContainer
	restoreName string
	// restoreAccountID is the resource ID of the storage account in restoreFrom, as
	// the XR has it.
	restoreAccountID string
}

// restores reports whether the control plane starts from an earlier backup.
func (b backupParameters) restores() bool {
	return b.enabled && b.restoreFrom != (blobContainer{}) && b.restoreName != ""
}

// foreignContainer reports whether that is in another container than the control
// plane's own, and foreignAccount whether it is in another storage account.
func (b backupParameters) foreignContainer() bool {
	return b.restores() && b.restoreFrom != b.location
}

func (b backupParameters) foreignAccount() bool {
	return b.restores() && b.restoreFrom.account != b.location.account
}

// blobContainer is a container in a storage account.
type blobContainer struct{ account, container string }

func (c blobContainer) String() string { return c.account + "/" + c.container }

// named reports whether both can be names in Azure.
func (c blobContainer) named() bool { return blobLocation.MatchString(c.String()) }

// accountOf is the name of the storage account that has this resource ID.
func accountOf(resourceID string) string { return lastSegment(resourceID) }

func lastSegment(path string) string { return path[strings.LastIndex(path, "/")+1:] }

type k8gbParameters struct {
	feature
	dnsZone, parentZone string
	// geoTag is unique per control plane.
	geoTag string
}

type argoCDParameters struct {
	enabled       bool
	hostname, url string
}

// secretRef names a Secret of the management cluster.
type secretRef struct{ name, namespace string }

func parseParameters(in *azurev1alpha1.ControlPlaneSpecParameters) *parameters {
	nodes := ptr.Deref(in.Nodes, azurev1alpha1.ControlPlaneSpecParametersNodes{})
	network := ptr.Deref(in.Network, azurev1alpha1.ControlPlaneSpecParametersNetwork{})
	p := &parameters{
		id:                 ptr.Deref(in.ID, ""),
		location:           ptr.Deref(in.Location, ""),
		providerConfigName: ptr.Deref(in.ProviderConfigName, "default"),
		managementMode:     string(ptr.Deref(in.ManagementMode, modeFull)),
		addressRange:       ptr.Deref(network.AddressRange, "10.224.0.0/16"),
		subnetRange:        ptr.Deref(network.GeneralSubnetRange, "10.224.0.0/24"),
		kubernetesVersion:  string(ptr.Deref(in.Version, "1.34")),
		nodeCount:          ptr.Deref(nodes.Count, 2),
		vmSize:             nodes.VMSize,
		availabilityZones:  ptr.Deref(nodes.AvailabilityZones, nil),
		uxpVersion:         ptr.Deref(ptr.Deref(in.Uxp, azurev1alpha1.ControlPlaneSpecParametersUxp{}).Version, "2.2.1-up.1"),
	}

	b := ptr.Deref(in.Backup, azurev1alpha1.ControlPlaneSpecParametersBackup{})
	location := parseBlobContainer(ptr.Deref(b.Location, ""))
	p.backup = backupParameters{
		enabled:  isYes(b.Enabled),
		location: location,
		located:  location != (blobContainer{}),
		region:   cmp.Or(ptr.Deref(b.BucketRegion, ""), p.location),
		schedule: ptr.Deref(b.Schedule, ""),
	}
	if from := b.InstallFrom; from != nil {
		p.backup.restoreFrom = parseBlobContainer(ptr.Deref(from.Location, ""))
		p.backup.restoreName = ptr.Deref(from.Name, "")
		p.backup.restoreAccountID = ptr.Deref(from.StorageAccountID, "")
	}

	if in.License != nil && in.License.SecretRef != nil {
		p.license = &secretRef{
			name:      ptr.Deref(in.License.SecretRef.Name, ""),
			namespace: ptr.Deref(in.License.SecretRef.Namespace, defaultNamespace),
		}
	}
	if v := in.ProviderVerticalPodAutoscaling; isSet(v) {
		p.vpa = autoscalingParameters{
			feature:    feature{mentioned: true, enabled: isYes(v.Enabled)},
			minAllowed: quantities(v.MinCPU, v.MinMemory),
			maxAllowed: quantities(v.MaxCPU, v.MaxMemory),
		}
	}
	if k := in.Knative; isSet(k) {
		p.knative = feature{mentioned: true, enabled: isYes(k.Enabled)}
	}
	if k := in.K8Gb; isSet(k) {
		p.k8gb = k8gbParameters{
			feature:    feature{mentioned: true, enabled: isYes(k.Enabled)},
			dnsZone:    ptr.Deref(k.DNSZone, ""),
			parentZone: ptr.Deref(k.ParentZone, ""),
			geoTag:     k8gbGeoTag(ptr.Deref(k.ClusterGeoTag, ""), p.location, p.id),
		}
	}
	if a := in.Argocd; a != nil {
		p.argoCD = argoCDParameters{enabled: isYes(a.Enabled), hostname: ptr.Deref(a.Hostname, ""), url: ptr.Deref(a.URL, "")}
	}
	return p
}

// isSet reports whether an object has any field: an empty one says nothing.
func isSet[T comparable](v *T) bool {
	var empty T
	return v != nil && *v != empty
}

func isYes[T ~string](v *T) bool { return v != nil && *v == "yes" }

func yesOrNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// quantities are the ones that are set, by resource name.
func quantities(cpu, memory *string) map[string]any {
	out := map[string]any{}
	if q := ptr.Deref(cpu, ""); q != "" {
		out["cpu"] = q
	}
	if q := ptr.Deref(memory, ""); q != "" {
		out["memory"] = q
	}
	return out
}

var blobLocation = regexp.MustCompile(`^([a-z0-9]+)/([a-z0-9-]+)$`)

// parseBlobContainer reads <storage account>/<container>. It is empty when the
// location isn't that.
func parseBlobContainer(location string) blobContainer {
	if m := blobLocation.FindStringSubmatch(location); m != nil {
		return blobContainer{account: m[1], container: m[2]}
	}
	return blobContainer{}
}

// k8gbGeoTag defaults to the location and the id: the location alone would be
// the same for two control planes in it.
func k8gbGeoTag(explicit, location, id string) string {
	if explicit != "" {
		return explicit
	}
	return strings.Join([]string{"azure", location, id}, "-")
}

// networkLabels are the labels of what the Network makes.
func (p *parameters) networkLabels() map[string]string {
	return map[string]string{"azure.platform.upbound.io/network-id": p.id}
}

func (p *parameters) managementPolicies() []string {
	if policies, ok := modePolicies[p.managementMode]; ok {
		return policies
	}
	return modePolicies[modeFull]
}

// policiesWithoutDelete are those of the managementMode, but for Delete.
func (p *parameters) policiesWithoutDelete() []string {
	policies := p.managementPolicies()
	if slices.Contains(policies, "*") {
		return modePolicies[modeProvision]
	}
	return slices.DeleteFunc(slices.Clone(policies), func(action string) bool { return action == "Delete" })
}

// needsGateway reports whether an add-on that needs Envoy Gateway is on.
func (p *parameters) needsGateway() bool { return p.k8gb.enabled || p.argoCD.enabled }
