package main

import (
	"maps"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
	kubernetesv1alpha1 "dev.upbound.io/models/io/crossplane/m/kubernetes/v1alpha1"
	authorizationv1beta1 "dev.upbound.io/models/io/upbound/m/azure/authorization/v1beta1"
	networkv1beta1 "dev.upbound.io/models/io/upbound/m/azure/network/v1beta1"
)

// The names that k8gb expects: its CoreDNS Service has to be k8gb-coredns in the
// namespace k8gb, so the Helm release has to be k8gb.
const (
	k8gbNamespace      = "k8gb"
	k8gbHelmRelease    = "k8gb"
	k8gbCoreDNSService = "k8gb-coredns"
)

// readK8gb reads the state of k8gb and of the other clusters that serve its zone.
func (in *input) readK8gb(xr *unstructured.Unstructured, controlPlanes []*unstructured.Unstructured) {
	if !in.k8gb.enabled {
		return
	}
	in.k8gbPeerGeoTags = strings.Join(k8gbPeerGeoTags(in.parameters, controlPlanes), ",")

	// What is before /providers/ in the id of the address is its resource group.
	resourceGroup, _, _ := strings.Cut(in.observedString(keyK8gbIP, "status.atProvider.id"), "/providers/")
	in.k8gbGrant = in.lastingGrant(keyK8gbIPRole, roleGrant{
		principalID: in.observedString(keyCluster, "status.aks.identityPrincipalId"),
		scope:       resourceGroup,
	})

	const ingress = "status.atProvider.manifest.status.loadBalancer.ingress[0]"
	in.coreDNSEndpoint = in.observedString(keyK8gbCoreDNS, ingress+".ip")
	if in.coreDNSEndpoint == "" {
		in.coreDNSEndpoint = in.observedString(keyK8gbCoreDNS, ingress+".hostname")
	}
	// What this function gave the parent zone before, see statusOf.
	in.k8gbGlueAddress = in.glueAddress(stringAt(xr.Object, "status.controlplane.k8gb.glueAddresses[0]"))
}

// glueAddress is the reserved address once CoreDNS is deployed and its load balancer
// has it. The published one stays after that, also while a release that failed or a
// status that is gone leaves open whether it is still served. Only another address,
// reserved or on the load balancer, says that it isn't.
func (in *input) glueAddress(published string) string {
	reserved := in.observedString(keyK8gbIP, "status.atProvider.ipAddress")
	if reserved != "" && in.coreDNSEndpoint == reserved && in.deployed[keyK8gbRelease] {
		return reserved
	}
	for _, address := range []string{reserved, in.coreDNSEndpoint} {
		if address != "" && address != published {
			return ""
		}
	}
	return published
}

// k8gbPeerGeoTags are the sorted geo tags of the other ControlPlanes that serve
// the same zone with k8gb. Peers in other clouds aren't visible here; the fleet's
// DNS layer adds them.
func k8gbPeerGeoTags(p *parameters, controlPlanes []*unstructured.Unstructured) []string {
	tags := map[string]bool{}
	for _, c := range controlPlanes {
		parameter := func(path string) string { return stringAt(c.Object, "spec.parameters."+path) }
		id := parameter("id")
		if id == "" || id == p.id || parameter("k8gb.enabled") != "yes" || parameter("k8gb.dnsZone") != p.k8gb.dnsZone {
			continue
		}
		if tag := k8gbGeoTag(parameter("k8gb.clusterGeoTag"), parameter("location"), id); tag != p.k8gb.geoTag {
			tags[tag] = true
		}
	}
	return slices.Sorted(maps.Keys(tags))
}

// k8gb is the global load balancer by DNS: its operator, and a CoreDNS that is
// exposed on port 53. It only serves its zone. The delegation in the parent zone
// is written by whoever reads the XR's status.
//
// CoreDNS needs port 53 for UDP and for TCP. The Azure Standard Load Balancer that
// AKS makes for a Service has a rule for each port and protocol, so one Service
// has both, and nothing else has to be installed for it.
type k8gb struct{ noValidate }

func (k8gb) Build(in *input) (built, error) {
	if !in.k8gb.enabled {
		return built{}, nil
	}
	observer := object(in, map[string]any{
		"apiVersion": "v1",
		"kind":       "Service",
		"metadata":   map[string]any{"name": k8gbCoreDNSService, "namespace": k8gbNamespace},
	})
	observer.Spec.ManagementPolicies = policyItems[kubernetesv1alpha1.ObjectSpecManagementPoliciesItem]([]string{"Observe"})
	models := map[resource.Name]any{
		keyK8gbIP:      k8gbIP(in),
		keyK8gbIPRole:  k8gbIPRole(in),
		keyK8gbRelease: k8gbRelease(in),
		keyK8gbCoreDNS: observer,
	}
	messages := slices.Concat(
		gate(in, models, in.k8gbGrant.complete(), "aks reports the principal id of its identity and k8gb-ip its id", keyK8gbIPRole),
		replaceRole(in, models, keyK8gbIPRole, in.k8gbGrant),
	)
	// The one that is there can be ready for another identity than the cluster's.
	_, hasRole := models[keyK8gbIPRole]
	messages = append(messages,
		// A Service that is there before the cluster may use the address makes AKS fail
		// and wait for minutes before it tries again. CoreDNS crashes until k8gb sees
		// the address of the load balancer, and the installation runs out of time.
		gate(in, models, hasRole && in.ready[keyK8gbIPRole], "k8gb-ip-role is ready", keyK8gbRelease)...,
	)
	edges := []usageEdge{
		clusterOutlives("usage-k8gb-aks", keyK8gbRelease,
			"k8gb Release must finish uninstalling before the AKS cluster is deleted"),
		clusterOutlives("usage-k8gb-coredns-aks", keyK8gbCoreDNS,
			"k8gb CoreDNS observe Object must be removed before the AKS cluster is deleted"),
		{
			Key: "usage-k8gb-ip-release", Of: keyK8gbIP, By: keyK8gbRelease,
			Reason: "CoreDNS reserved Public IP must be released only after the k8gb Release (and its LB) is gone",
		},
	}

	if hasRole {
		// AKS lists the addresses also when it deletes a load balancer. The Usage goes with
		// a role that is replaced, or it would keep that one for as long as the release is
		// there.
		edges = append(edges, usageEdge{
			Key: "usage-k8gb-ip-role-release", Of: keyK8gbIPRole, By: keyK8gbRelease,
			Reason: "CoreDNS Public IP RoleAssignment must be released only after the k8gb Release (and its LB) is gone",
		})
	}
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages, edges: edges}, err
}

// k8gbIP is the fixed address of CoreDNS, so that the parent zone can name it in
// an A record.
func k8gbIP(in *input) *networkv1beta1.PublicIP {
	return &networkv1beta1.PublicIP{
		Spec: &networkv1beta1.PublicIPSpec{
			ProviderConfigRef: azureProviderConfig[networkv1beta1.PublicIPSpecProviderConfigRef](in),
			ForProvider: &networkv1beta1.PublicIPSpecForProvider{
				Location:         ptr.To(in.location),
				Sku:              ptr.To("Standard"),
				AllocationMethod: ptr.To("Static"),
				ResourceGroupNameSelector: &networkv1beta1.PublicIPSpecForProviderResourceGroupNameSelector{
					MatchLabels: inNetworkResourceGroup(in),
				},
			},
		},
	}
}

// k8gbIPRole lets the cluster's identity put the address on a load balancer. It is
// for the whole resource group, because AKS lists the addresses in it. The group
// has only what belongs to this control plane.
func k8gbIPRole(in *input) *authorizationv1beta1.RoleAssignment {
	r := roleAssignment(in, keyK8gbIPRole, "Network Contributor", in.k8gbGrant)
	r.Spec.ForProvider.PrincipalType = ptr.To("ServicePrincipal")
	r.Spec.ForProvider.SkipServicePrincipalAadCheck = ptr.To(true)
	return r
}

func k8gbRelease(in *input) *helmv1beta1.Release {
	annotations := map[string]string{externalNameAnnotation: k8gbHelmRelease}
	r := release(in, annotations, &helmv1beta1.ReleaseSpecForProvider{
		Chart:               chart("k8gb", "https://www.k8gb.io", k8gbVersion),
		Namespace:           ptr.To(k8gbNamespace),
		SkipCreateNamespace: ptr.To(false),
		Wait:                ptr.To(true),
		// Enough for the load balancer to get its address, and less than the 10
		// minutes after which provider-helm gives up on a reconcile.
		WaitTimeout: ptr.To("8m"),
		Values: &map[string]any{
			"k8gb": map[string]any{
				"deployCrds": true,
				"deployRbac": true,
				// The CRD of the group k8gb.absa.oss, for whoever still creates a Gslb of
				// it. The chart's default, but not left to it.
				"installLegacyCrds":      true,
				"clusterGeoTag":          in.k8gb.geoTag,
				"extGslbClustersGeoTags": in.k8gbPeerGeoTags,
				"dnsZones": []any{
					map[string]any{"loadBalancedZone": in.k8gb.dnsZone, "parentZone": in.k8gb.parentZone},
				},
				"edgeDNSServers": []any{"1.1.1.1"},
			},
			"extdns": map[string]any{"enabled": false},
			"coredns": map[string]any{
				"serviceType": "LoadBalancer",
				// The chart's own servers. use_tcp adds TCP to the Service.
				"servers": []any{
					map[string]any{
						"zones":       []any{map[string]any{"zone": ".", "use_tcp": true}},
						"port":        5353,
						"servicePort": 53,
						"plugins":     []any{map[string]any{"name": "prometheus", "parameters": "0.0.0.0:9153"}},
					},
				},
				"service": map[string]any{
					"annotations": map[string]any{
						"service.beta.kubernetes.io/azure-pip-name":                     in.objectName(keyK8gbIP),
						"service.beta.kubernetes.io/azure-load-balancer-resource-group": in.id + "-rg",
					},
				},
			},
		},
	})
	// Without a limit provider-helm leaves a failed installation as it is, such as
	// one that waited too long for the load balancer. With one it uninstalls and
	// tries again.
	r.Spec.RollbackLimit = ptr.To[int32](3)
	return r
}
