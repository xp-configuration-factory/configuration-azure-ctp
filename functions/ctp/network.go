package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	azurev1alpha1 "dev.upbound.io/models/io/upbound/platform/azure/v1alpha1"
)

// network is the resource group, and the virtual network with its subnet in it.
type network struct{ noValidate }

func (network) Build(in *input) (built, error) {
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyNetwork: &azurev1alpha1.Network{Spec: &azurev1alpha1.NetworkSpec{Parameters: &azurev1alpha1.NetworkSpecParameters{
			ID:                 ptr.To(in.id),
			Region:             ptr.To(in.location),
			AddressRange:       ptr.To(in.addressRange),
			GeneralSubnetRange: ptr.To(in.subnetRange),
			ProviderConfigName: ptr.To(in.providerConfigName),
			ManagementPolicies: policyItems[azurev1alpha1.NetworkSpecParametersManagementPoliciesItem](in.managementPolicies()),
		}}},
	})
	return built{resources: resources}, err
}
