package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
)

// podAutoscaler is the Vertical Pod Autoscaler for UXP's providers. AKS brings
// the metrics-server that it needs. A second one can't be installed beside it:
// provider-helm refuses to take over what another installer made.
type podAutoscaler struct{ noValidate }

func (podAutoscaler) Build(in *input) (built, error) {
	if !in.vpa.enabled {
		return built{}, nil
	}
	if !in.licensed {
		return built{messages: []string{"vpa-release: " + waitsForLicense}}, nil
	}
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyVPARelease: release(in, nil, &helmv1beta1.ReleaseSpecForProvider{
			Chart:               chart("vpa", "https://charts.fairwinds.com/stable", vpaVersion),
			Namespace:           ptr.To("kube-system"),
			SkipCreateNamespace: ptr.To(false),
			Wait:                ptr.To(true),
		}),
	})
	return built{resources: resources}, err
}
