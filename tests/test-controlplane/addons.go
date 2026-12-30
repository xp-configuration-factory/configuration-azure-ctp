package main

// The features of UXP: provider autoscaling and Knative.
func addonCases() []testCase {
	return []testCase{
		// They need no license where the XR names none. The first install, so both names are the function's, and UXP doesn't
		// use them yet.
		{
			name: "features-without-license",
			xr: xr(obj{
				"providerVerticalPodAutoscaling": obj{"enabled": "yes"},
				"knative":                        obj{"enabled": "yes"},
			}),
			expected: list{composes(smallest, []ref{release("vpa"), release("knative-operator")})},
		},

		// One of the two features, and the other isn't in the XR at all. Without bounds there is no template for the
		// autoscalers.
		{
			name:     "vpa-alone",
			xr:       xr(obj{"providerVerticalPodAutoscaling": obj{"enabled": "yes"}}),
			observed: list{deployedRelease("vpa")},
			expected: list{
				composes(smallest, []ref{release("vpa"), object("upbound-runtime-config")}),
				expect(object("upbound-runtime-config"), manifest(obj{"spec": exact(obj{"capabilities": list{"ProviderVPA"}})})),
				expect(uxp, forProvider(obj{"values": obj{"upbound": obj{"manager": obj{
					"args": list{"--enable-provider-vpa"},
				}}}})),
			},
		},

		// Only the bound that is set. The XR in full.go has all four.
		{
			name:     "vpa-one-bound",
			xr:       xr(obj{"providerVerticalPodAutoscaling": obj{"enabled": "yes", "maxMemory": "3Gi"}}),
			observed: list{deployedRelease("vpa")},
			expected: list{
				expect(object("upbound-runtime-config"), manifest(obj{"spec": exact(obj{
					"capabilities":                  list{"ProviderVPA"},
					"verticalPodAutoscalerTemplate": autoscalerTemplate(obj{"maxAllowed": obj{"memory": "3Gi"}}),
				})})),
			},
		},

		// The bounds are left in the XR, but nothing scales the providers.
		{
			name: "vpa-off-with-bounds",
			xr: xr(obj{
				"providerVerticalPodAutoscaling": obj{"enabled": "no", "minCpu": "250m", "maxMemory": "3Gi"},
				"knative":                        obj{"enabled": "yes"},
			}),
			observed: list{
				deployedRelease("certmanager"),
				deployedRelease("knative-operator"),
				observed("knative-serving-cr", object("knative-serving-cr"), inTheCluster(conditions(isReady))),
			},
			expected: list{
				expect(object("upbound-runtime-config"), manifest(obj{
					"spec": exact(obj{"capabilities": list{"FunctionKnativeRuntime"}}),
				})),
			},
		},
	}
}

// autoscalerTemplate is what UXP makes the VerticalPodAutoscaler of every provider from, with these bounds for each
// container. The target is a placeholder: the CRD requires one.
func autoscalerTemplate(bounds obj) obj {
	return obj{"spec": obj{
		"targetRef": obj{"apiVersion": "apps/v1", "kind": "Deployment", "name": "provider"},
		"resourcePolicy": obj{
			"containerPolicies": list{merge(obj{"containerName": "*"}, bounds)},
		},
	}}
}
