package main

import (
	"github.com/crossplane/crossplane-runtime/v2/pkg/fieldpath"
	"github.com/crossplane/function-sdk-go/errors"
	"github.com/crossplane/function-sdk-go/resource"
)

// managementPolicies is a decorator that gives every managed resource the
// policies of spec.parameters.managementMode, unless it has its own. So nothing
// is deleted with the XR in the modes that keep the control plane. A managed
// resource is one with spec.forProvider: the Network and the AKS get the
// policies as a parameter, and a Usage has none.
func managementPolicies(in *input, desired map[resource.Name]*resource.DesiredComposed, _ []usageEdge) error {
	for key, r := range desired {
		p := fieldpath.Pave(r.Resource.Object)
		if _, err := p.GetValue("spec.forProvider"); err != nil {
			continue
		}
		if _, err := p.GetValue("spec.managementPolicies"); err == nil {
			continue
		}
		if err := r.Resource.SetValue("spec.managementPolicies", in.managementPolicies()); err != nil {
			return errors.Wrapf(err, "cannot set the management policies of %s", key)
		}
	}
	return nil
}
