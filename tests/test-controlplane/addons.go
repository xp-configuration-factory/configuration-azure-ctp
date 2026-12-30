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

		// One of the two features, and the other isn't in the XR at all.
		{
			name:     "vpa-alone",
			xr:       xr(obj{"providerVerticalPodAutoscaling": obj{"enabled": "yes"}}),
			observed: list{deployedRelease("vpa")},
			expected: list{
				composes(smallest, []ref{release("vpa"), object("upbound-runtime-config")}),
				expect(object("upbound-runtime-config"), manifest(obj{"spec": obj{"capabilities": list{"ProviderVPA"}}})),
				expect(uxp, forProvider(obj{"values": obj{"upbound": obj{"manager": obj{
					"args": list{"--enable-provider-vpa"},
				}}}})),
			},
		},
	}
}
