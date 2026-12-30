package main

func argoCDCases() []testCase {
	return []testCase{
		// Envoy Gateway comes with Argo CD, nothing of k8gb does. Without hostname and url the manifests have empty strings.
		{
			name: "argocd-alone",
			xr:   xr(obj{"argocd": obj{"enabled": "yes"}}),
			observed: list{
				deployedRelease("certmanager"),
				deployedRelease("envoy-gateway"),
				deployedRelease("argocd"),
			},
			expected: list{
				composes(
					smallest,
					envoyGateway,
					[]ref{release("argocd")},
					objects("envoy-proxy-config", "gateway-class", "argocd-gateway", "argocd-httproute", "argocd-issuer",
						"argocd-cert", "argocd-app"),
					usages("argocd-aks", "argocd-issuer-aks", "argocd-cert-aks", "argocd-gateway-aks",
						"argocd-httproute-aks", "argocd-app-aks", "envoy-gateway-argocd-gateway"),
				),
				expect(object("argocd-gateway"), manifest(obj{"spec": obj{"listeners": list{obj{"hostname": ""}}}})),
				expect(object("argocd-httproute"), manifest(obj{"spec": obj{"hostnames": list{""}}})),
				expect(object("argocd-cert"), manifest(obj{"spec": obj{"dnsNames": list{""}}})),
				expect(object("argocd-app"), manifest(obj{"spec": obj{"source": obj{"repoURL": ""}}})),
			},
		},
	}
}
