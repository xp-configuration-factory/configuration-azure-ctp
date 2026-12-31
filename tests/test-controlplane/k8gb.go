package main

import "slices"

// k8gbPeer is a ControlPlane with k8gb on for the zone of the XR, as the function finds it among all ControlPlanes. k8gb
// has what differs.
func k8gbPeer(name, id, location string, k8gb obj) obj {
	return controlPlane(obj{"name": name, "namespace": "default"}, obj{
		"id":       id,
		"location": location,
		"k8gb":     merge(obj{"enabled": "yes", "dnsZone": "gslb.example.com"}, k8gb),
	})
}

func k8gbCases() []testCase {
	var (
		k8gbOn = obj{"k8gb": obj{"enabled": "yes", "dnsZone": "gslb.example.com", "parentZone": "example.com"}}

		publicIP = ref{publicIPType, "test-cp-k8gb-ip"}
		ipRole   = ref{roleAssignmentType, "test-cp-k8gb-ip-role"}
		// Without the release, which waits for the role.
		k8gb = slices.Concat(
			envoyGateway,
			[]ref{publicIP, object("k8gb-coredns")},
			usages("k8gb-aks", "k8gb-coredns-aks", "k8gb-ip-release"),
		)

		resourceGroup = "/subscriptions/x/resourceGroups/test-cp-rg"
		address       = obj{"atProvider": obj{
			"ipAddress": "20.1.2.3",
			"id":        resourceGroup + "/providers/Microsoft.Network/publicIPAddresses/test-cp-k8gb-ip",
		}}
		// replacedCluster runs k8gb, and has another identity than it had.
		replacedCluster = list{
			observed("aks", aks, obj{"aks": obj{"identityPrincipalId": "principal-2"}}),
			observed("k8gb-ip", publicIP, address),
			deployedRelease("k8gb"),
		}

		// There is no glue in it.
		noDelegation = obj{"k8gb": exact(obj{
			"enabled": "yes",
			"nsName":  "gslb-ns-azure-eastus-test-cp-gslb.example.com",
		})}
	)
	return []testCase{
		// k8gb's release waits until the cluster's identity has its role on the address: the role is there, but not in
		// effect.
		{
			name: "k8gb-role-not-ready",
			xr:   xr(k8gbOn),
			observed: list{
				observed("aks", aks, obj{"aks": obj{"identityPrincipalId": "principal"}}),
				observed("k8gb-ip", publicIP, address),
				observed("k8gb-ip-role", ipRole, conditions(notReady, isSynced)),
			},
			expected: list{
				withStatus(composes(smallest, k8gb, []ref{ipRole}, usages("k8gb-ip-role-release")), noDelegation),
			},
		},

		// The cluster has another identity than the role. Azure can't change the role, so it goes, and its Usage with it,
		// which would keep it for as long as the release is there. The release stays. Once the role is gone, one for the new
		// identity is composed.
		{
			name: "k8gb-role-for-replaced-identity",
			xr:   xr(k8gbOn),
			observed: append(replacedCluster,
				observed("k8gb-ip-role", ipRole, merge(roleOn("principal-1", resourceGroup), conditions(isReady, isSynced)))),
			expected: list{composes(smallest, k8gb, []ref{release("k8gb")})},
		},
		{
			name:     "k8gb-role-gone",
			xr:       xr(k8gbOn),
			observed: replacedCluster,
			expected: list{
				identifiedAs(expect(ipRole, forProvider(exact(obj{
					"name":                         roleName(resourceGroup, "Network Contributor", "principal-2"),
					"principalId":                  "principal-2",
					"principalType":                "ServicePrincipal",
					"roleDefinitionName":           "Network Contributor",
					"scope":                        resourceGroup,
					"skipServicePrincipalAadCheck": true,
				}).(obj))), roleID(resourceGroup, roleName(resourceGroup, "Network Contributor", "principal-2"))),
				composes(smallest, k8gb, []ref{release("k8gb"), ipRole}, usages("k8gb-ip-role-release")),
			},
		},

		// A new management cluster is to adopt the role that an earlier one made, which the provider finds by its ID in
		// Azure only. One that is there keeps the ID that it has.
		{
			name: "k8gb-provision-again",
			xr:   xr(merge(k8gbOn, obj{"managementMode": "Provision"})),
			observed: list{
				observed("aks", aks, obj{"aks": obj{"identityPrincipalId": "principal-1"}}),
				observed("k8gb-ip", publicIP, address),
			},
			expected: list{
				identifiedAs(expect(ipRole, merge(
					obj{"managementPolicies": policies[provision]},
					forProvider(obj{"name": roleName(resourceGroup, "Network Contributor", "principal-1")}),
				)), roleID(resourceGroup, roleName(resourceGroup, "Network Contributor", "principal-1"))),
				composes(smallest, k8gb, []ref{ipRole}, usages("k8gb-ip-role-release")),
			},
		},
		{
			name: "k8gb-external-name-kept",
			xr:   xr(k8gbOn),
			observed: append(slices.Clone(replacedCluster), identifiedAs(
				observed("k8gb-ip-role", ipRole, merge(roleOn("principal-2", resourceGroup), conditions(isReady, isSynced))),
				roleID(resourceGroup, "earlier"))),
			expected: list{
				identifiedAs(expect(ipRole, forProvider(obj{"name": "earlier"})), roleID(resourceGroup, "earlier")),
			},
		},

		// Peers on the same dnsZone come from all ControlPlanes. A peer's geo tag derives from its id (not its XR name)
		// unless it names one. The XR itself is never its own peer, nor is one with its id or its tag. The tags are sorted,
		// each once. Neither the address nor the load balancer is there yet, so no glue is published.
		{
			name: "k8gb-peers",
			xr:   xr(k8gbOn),
			extra: list{
				k8gbPeer("test-xr", "test-cp", "eastus", nil),
				k8gbPeer("peer-xr", "peer-cp", "westeurope", nil),
				k8gbPeer("tagged-xr", "tagged-cp", "eastasia", obj{"clusterGeoTag": "asia-one"}),
				k8gbPeer("same-tag-as-that-xr", "same-tag-as-that-cp", "eastasia", obj{"clusterGeoTag": "asia-one"}),
				k8gbPeer("same-tag-xr", "same-tag-cp", "westeurope", obj{"clusterGeoTag": "azure-eastus-test-cp"}),
				k8gbPeer("same-id-xr", "test-cp", "westeurope", nil),
				k8gbPeer("other-zone-xr", "other-zone-cp", "westeurope", obj{"dnsZone": "other.example.com"}),
				k8gbPeer("switched-off-xr", "switched-off-cp", "westeurope", obj{"enabled": "no"}),
			},
			observed: list{deployedRelease("k8gb")},
			expected: list{
				withStatus(composes(smallest, k8gb, []ref{release("k8gb")}), noDelegation),
				expect(release("k8gb"), forProvider(obj{"values": obj{"k8gb": obj{
					"clusterGeoTag":          "azure-eastus-test-cp",
					"extGslbClustersGeoTags": "asia-one,azure-westeurope-peer-cp",
				}}})),
			},
		},
	}
}
