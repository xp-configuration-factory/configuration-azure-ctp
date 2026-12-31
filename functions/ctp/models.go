package main

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
	kubernetesv1alpha1 "dev.upbound.io/models/io/crossplane/m/kubernetes/v1alpha1"
	metav1 "dev.upbound.io/models/io/k8s/meta/v1"
	authorizationv1beta1 "dev.upbound.io/models/io/upbound/m/azure/authorization/v1beta1"
)

const externalNameAnnotation = "crossplane.io/external-name"

// annotated is metadata with these annotations. toComposedResources adds the
// name and the namespace.
func annotated(annotations map[string]string) *metav1.ObjectMeta {
	if len(annotations) == 0 {
		return nil
	}
	return &metav1.ObjectMeta{Annotations: &annotations}
}

// named is metadata with this external name, or none while that is unknown.
func named(external string) *metav1.ObjectMeta {
	if external == "" {
		return nil
	}
	return annotated(map[string]string{externalNameAnnotation: external})
}

// azureID is the external name of a resource that the provider finds only by its ID in
// Azure, not by its name. Without one the provider takes the resource for missing, and
// Azure refuses to create it a second time. So a new management cluster finds what an
// earlier one made only by an ID that the function derives.
//
// A resource that is there keeps the ID that it has, which can be another one: the
// provider made up the names of the role assignments of earlier versions of the package.
// The provider reports the ID, but doesn't always write it into the external name.
//
// An external name alone doesn't say that Azure has the resource: this function may have
// derived it. For a role assignment that makes a difference, see roleAssignmentName.
func (in *input) azureID(key resource.Name, derived string) string {
	return cmp.Or(
		in.observedString(key, "metadata.annotations["+externalNameAnnotation+"]"),
		in.observedString(key, "status.atProvider.id"),
		derived,
	)
}

// release is a Helm release in the control plane's cluster. function-auto-ready
// takes it as ready once provider-helm sets its Ready condition to True. Being
// deployed isn't enough: a release stays deployed when an upgrade fails early,
// for example because the chart can't be pulled.
func release(in *input, annotations map[string]string, forProvider *helmv1beta1.ReleaseSpecForProvider) *helmv1beta1.Release {
	return &helmv1beta1.Release{
		Metadata: annotated(annotations),
		Spec: &helmv1beta1.ReleaseSpec{
			ForProvider:       forProvider,
			ProviderConfigRef: inClusterProviderConfig[helmv1beta1.ReleaseSpecProviderConfigRef](in),
		},
	}
}

func chart(name, repository, version string) *helmv1beta1.ReleaseSpecForProviderChart {
	return &helmv1beta1.ReleaseSpecForProviderChart{Name: &name, Repository: &repository, Version: &version}
}

// object is a Kubernetes object in the control plane's cluster.
func object(in *input, manifest map[string]any) *kubernetesv1alpha1.Object {
	return &kubernetesv1alpha1.Object{
		Spec: &kubernetesv1alpha1.ObjectSpec{
			ForProvider:       &kubernetesv1alpha1.ObjectSpecForProvider{Manifest: &manifest},
			ProviderConfigRef: inClusterProviderConfig[kubernetesv1alpha1.ObjectSpecProviderConfigRef](in),
		},
	}
}

// patched is an object that a Helm release installed, of which the manifest has
// only what is added. Its Object never deletes it.
func patched(in *input, manifest map[string]any) *kubernetesv1alpha1.Object {
	return objectWithPolicies(in, in.policiesWithoutDelete(), manifest)
}

// objectWithPolicies is an object whose Object has management policies of its own.
func objectWithPolicies(in *input, policies []string, manifest map[string]any) *kubernetesv1alpha1.Object {
	o := object(in, manifest)
	o.Spec.ManagementPolicies = policyItems[kubernetesv1alpha1.ObjectSpecManagementPoliciesItem](policies)
	return o
}

// A configRef is the providerConfigRef of a model.
type configRef interface {
	~struct {
		Kind *string `json:"kind,omitempty"`
		Name *string `json:"name,omitempty"`
	}
}

// inClusterProviderConfig is the Helm or Kubernetes ProviderConfig of the
// control plane's cluster. The AKS makes both, named after the id.
func inClusterProviderConfig[T configRef](in *input) *T {
	return &T{Kind: ptr.To("ProviderConfig"), Name: ptr.To(in.id)}
}

func azureProviderConfig[T configRef](in *input) *T {
	return &T{Kind: ptr.To("ProviderConfig"), Name: ptr.To(in.providerConfigName)}
}

// inNetworkResourceGroup are the labels that select the resource group which the
// Network makes. What this function creates in Azure goes into it too.
func inNetworkResourceGroup(in *input) *map[string]string {
	return ptr.To(in.networkLabels())
}

// A roleGrant is what a RoleAssignment needs from the status of other resources:
// it has no references that the provider would resolve.
type roleGrant struct{ principalID, scope string }

func (g roleGrant) complete() bool { return g.principalID != "" && g.scope != "" }

func (g roleGrant) String() string { return "principal " + g.principalID + " on " + g.scope }

// composedFor is what the RoleAssignment key was last composed for, whether Azure made it
// or not.
func (in *input) composedFor(key resource.Name) roleGrant {
	return roleGrant{
		principalID: in.observedString(key, "spec.forProvider.principalId"),
		scope:       in.observedString(key, "spec.forProvider.scope"),
	}
}

// lastingGrant fills in what is missing in reported from the RoleAssignment key, if
// that is there. With another principal or scope it would be another one.
func (in *input) lastingGrant(key resource.Name, reported roleGrant) roleGrant {
	before := in.composedFor(key)
	return roleGrant{
		principalID: cmp.Or(reported.principalID, before.principalID),
		scope:       cmp.Or(reported.scope, before.scope),
	}
}

// assigned is what the provider reports for the RoleAssignment key. The spec can name
// something else already: Azure can't change a role assignment.
func (in *input) assigned(key resource.Name) roleGrant {
	return roleGrant{
		principalID: in.observedString(key, "status.atProvider.principalId"),
		scope:       in.observedString(key, "status.atProvider.scope"),
	}
}

// same compares without regard to case, as Azure does.
func (g roleGrant) same(other roleGrant) bool {
	return strings.EqualFold(g.principalID, other.principalID) && strings.EqualFold(g.scope, other.scope)
}

// replaceRole takes the RoleAssignment key out of models while the one that is there is
// for another principal or scope than wanted. Azure can't change a role assignment, and
// the provider refuses to. So Crossplane deletes that one, and the next run composes the
// right one.
//
// It stays while one of the four values is unknown: it may be the right one. In mode
// ObserveOnly it stays too, because nothing would create another.
func replaceRole(in *input, models map[resource.Name]any, key resource.Name, wanted roleGrant) []string {
	there := in.assigned(key)
	if in.managementMode == modeObserveOnly || !there.complete() || !wanted.complete() || there.same(wanted) {
		return nil
	}
	delete(models, key)
	return []string{fmt.Sprintf("%s: composed for %s once the one for %s is deleted", key, wanted, there)}
}

// roleAssignmentID is the ID in Azure of the assignment of a role, empty while the
// grant isn't complete. Its name is a UUID that only the role and the grant decide, so
// it is another one for another principal or scope, as Azure demands. Any change to how
// it is made cuts off the control planes that are to be found in Azure by it.
func roleAssignmentID(role string, grant roleGrant) string {
	if !grant.complete() {
		return ""
	}
	// Azure doesn't tell cases apart.
	unique := strings.ToLower(strings.Join([]string{grant.scope, role, grant.principalID}, "|"))
	return grant.scope + "/providers/Microsoft.Authorization/roleAssignments/" + uuid.NewSHA1(uuid.NameSpaceURL, []byte(unique)).String()
}

// roleAssignmentName is the external name of the RoleAssignment key. While the provider
// has reported no ID, one that this function derived for an earlier grant gives way to
// that for this grant. Under the old one the provider would look for the role in the
// wrong scope, or make it under a name that no other management cluster derives.
func (in *input) roleAssignmentName(key resource.Name, role string, grant roleGrant) string {
	derived := roleAssignmentID(role, grant)
	reported := in.observedString(key, "status.atProvider.id")
	external := in.observedString(key, "metadata.annotations["+externalNameAnnotation+"]")
	if reported == "" && external == roleAssignmentID(role, in.composedFor(key)) {
		return derived
	}
	return in.azureID(key, derived)
}

func roleAssignment(in *input, key resource.Name, role string, grant roleGrant) *authorizationv1beta1.RoleAssignment {
	id := in.roleAssignmentName(key, role, grant)
	return &authorizationv1beta1.RoleAssignment{
		Metadata: named(id),
		Spec: &authorizationv1beta1.RoleAssignmentSpec{
			ProviderConfigRef: azureProviderConfig[authorizationv1beta1.RoleAssignmentSpecProviderConfigRef](in),
			ForProvider: &authorizationv1beta1.RoleAssignmentSpecForProvider{
				// Without it the provider makes up a name, whatever the external name is.
				Name:               known(lastSegment(id)),
				PrincipalID:        known(grant.principalID),
				RoleDefinitionName: ptr.To(role),
				Scope:              known(grant.scope),
			},
		},
	}
}

// known leaves a value out while it is empty.
func known(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

// policyItems converts management policies to a model's enum type.
func policyItems[T ~string](policies []string) *[]T {
	out := make([]T, len(policies))
	for i, p := range policies {
		out[i] = T(p)
	}
	return &out
}
