package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	azurev1alpha1 "dev.upbound.io/models/io/upbound/platform/azure/v1alpha1"
)

// cluster is the AKS cluster, with the ProviderConfigs for what is installed in
// it.
type cluster struct{ noValidate }

func (cluster) Build(in *input) (built, error) {
	nodes := &azurev1alpha1.AKSSpecParametersNodes{
		Count:        ptr.To(in.nodeCount),
		InstanceType: ptr.To(ptr.Deref(in.vmSize, "Standard_D2s_v3")),
	}
	// Azure can't change the zones of a node pool, so they are only there when the
	// XR asks for some.
	if len(in.availabilityZones) > 0 {
		nodes.AvailabilityZones = ptr.To(in.availabilityZones)
	}
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyCluster: &azurev1alpha1.AKS{Spec: &azurev1alpha1.AKSSpec{Parameters: &azurev1alpha1.AKSSpecParameters{
			ID:                 ptr.To(in.id),
			Region:             ptr.To(in.location),
			ProviderConfigName: ptr.To(in.providerConfigName),
			ManagementPolicies: policyItems[azurev1alpha1.AKSSpecParametersManagementPoliciesItem](in.managementPolicies()),
			Version:            ptr.To(azurev1alpha1.AKSSpecParametersVersion(in.kubernetesVersion)),
			Nodes:              nodes,
		}}},
	})
	return built{
		resources: resources,
		edges: []usageEdge{{
			Key: "usage-aks-network", Of: keyNetwork, By: keyCluster,
			Reason: "AKS cluster must be fully deleted before the network is removed",
		}},
	}, err
}
