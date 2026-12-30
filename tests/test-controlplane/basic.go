package main

// The status of the smallest XR before anything is observed. It has no created, as the XR has no creationTimestamp.
var firstStatus = obj{
	"uxp":        obj{"version": "2.2.1-up.1", "ready": false},
	"resources":  obj{"total": 0, "synced": 0, "ready": 0, "syncedAndReady": 0},
	"nodes":      obj{"vmSize": "Standard_D2s_v3"},
	"conditions": list{waiting(0, 0)},
}

// The smallest XR, and the cluster.
func basicCases() []testCase {
	inCluster := obj{"kind": "ProviderConfig", "name": "test-cp"}
	wholeNetwork := whole("network", network, parameters(obj{
		"id":                 "test-cp",
		"region":             "eastus",
		"addressRange":       "10.224.0.0/16",
		"generalSubnetRange": "10.224.0.0/24",
		"managementPolicies": list{"*"},
		"providerConfigName": "default",
	}))
	wholeUXP := whole("uxp-release", uxp, obj{
		"providerConfigRef":  inCluster,
		"managementPolicies": list{"*"},
		"forProvider": obj{
			"namespace": "crossplane-system",
			"chart": obj{
				"name":       "crossplane",
				"repository": "oci://xpkg.upbound.io/upbound",
				"version":    "2.2.1-up.1",
			},
			"skipCreateNamespace": false,
			"wait":                true,
			"waitTimeout":         "20m",
			"values":              obj{"upbound": obj{"manager": obj{"metering": uxpMetering}}},
		},
	})

	return []testCase{
		// The smallest XR: what it composes, whole, with every default.
		{
			name: "basic",
			xr:   xr(nil),
			expected: list{
				withStatus(composes(smallest), exact(firstStatus)),
				wholeNetwork,
				whole("aks", aks, parameters(obj{
					"id":                 "test-cp",
					"region":             "eastus",
					"version":            "1.34",
					"nodes":              obj{"count": 2, "instanceType": "Standard_D2s_v3"},
					"managementPolicies": list{"*"},
					"providerConfigName": "default",
				})),
				wholeUXP,
				whole("certmanager-release", certManager, obj{
					"providerConfigRef":  inCluster,
					"managementPolicies": list{"*"},
					"forProvider": obj{
						"namespace": "cert-manager",
						"chart": obj{
							"name":       "cert-manager",
							"repository": "https://charts.jetstack.io",
							"version":    anyValue{},
						},
						"skipCreateNamespace": false,
						"wait":                true,
						"set":                 list{obj{"name": "crds.enabled", "value": "true"}},
					},
				}),
				whole("usage-release-aks", ref{usageType, "test-cp-usage-release-aks"}, obj{
					"of": obj{
						"apiVersion":  aksType.apiVersion,
						"kind":        aksType.kind,
						"resourceRef": obj{"name": "test-cp", "namespace": "default"},
					},
					"by": obj{
						"apiVersion":  releaseType.apiVersion,
						"kind":        releaseType.kind,
						"resourceRef": obj{"name": "test-cp-uxp"},
					},
					"reason":         "UXP Helm Release must finish uninstalling before the AKS cluster is deleted",
					"replayDeletion": true,
				}),
				whole("usage-aks-network", ref{usageType, "test-cp-usage-aks-network"}, obj{
					"of": obj{
						"apiVersion":  networkType.apiVersion,
						"kind":        networkType.kind,
						"resourceRef": obj{"name": "test-cp", "namespace": "default"},
					},
					"by": obj{
						"apiVersion":  aksType.apiVersion,
						"kind":        aksType.kind,
						"resourceRef": obj{"name": "test-cp"},
					},
					"reason":         "AKS cluster must be fully deleted before the network is removed",
					"replayDeletion": true,
				}),
			},
		},

		// The node pool runs another VM size than the XR asks for: the AKS keeps what the XR says, the status reports it.
		// "no" is the default of every add-on, and one that still runs when it is switched off is gone from the render,
		// also from UXP's arguments. An empty network or uxp has the defaults too.
		{
			name: "node-pool-vm-size-immutable",
			xr: xr(obj{
				"nodes":                          obj{"count": 2, "vmSize": "Standard_D4s_v3"},
				"network":                        obj{},
				"uxp":                            obj{},
				"backup":                         obj{},
				"providerVerticalPodAutoscaling": obj{},
				"knative":                        obj{},
				"k8gb":                           obj{},
				"argocd":                         obj{},
			}),
			observed: list{
				observed("aks", aks, merge(
					obj{"aks": obj{"nodes": obj{"vmSize": "Standard_D2s_v3"}}},
					conditions(isReady, notSynced),
				)),
				deployedRelease("certmanager"),
				deployedRelease("vpa"),
				deployedRelease("knative-operator"),
				observed("knative-serving-cr", object("knative-serving-cr"), inTheCluster(conditions(isReady))),
			},
			expected: list{
				withStatus(composes(smallest), exact(merge(firstStatus, obj{
					"resources":                      obj{"total": 5, "synced": 0, "ready": 1, "syncedAndReady": 0},
					"nodes":                          obj{"vmSize": "Standard_D4s_v3", "currentVmSize": "Standard_D2s_v3"},
					"providerVerticalPodAutoscaling": obj{"enabled": "no"},
					"knative":                        obj{"enabled": "no"},
					"k8gb":                           obj{"enabled": "no"},
					"conditions": list{
						waiting(0, 5),
						obj{
							"type":   "NodePoolVmSizeImmutable",
							"status": "True",
							"reason": "ImmutableField",
							"message": "AKS default node pool vmSize is immutable. Current: Standard_D2s_v3, " +
								"Desired: Standard_D4s_v3. To change VM size, provision a new ControlPlane with " +
								"backup.installFrom pointing to this control plane's backup.",
						},
					},
				}))),
				expect(aks, parameters(obj{"nodes": obj{"count": 2, "instanceType": "Standard_D4s_v3"}})),
				wholeNetwork,
				wholeUXP,
			},
		},
	}
}
