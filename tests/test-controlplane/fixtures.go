package main

// What the cases share: the XR, the resources that are observed, and short forms for the expectations. A case spells
// out only what it is about.

import (
	"fmt"
	"maps"
	"strings"

	"github.com/google/uuid"
)

type (
	obj  = map[string]any
	list = []any
)

type resourceType struct{ apiVersion, kind string }

// ref names a composed resource.
type ref struct {
	resourceType
	name string
}

var (
	controlPlaneType = resourceType{"azure.platform.upbound.io/v1alpha1", "ControlPlane"}
	networkType      = resourceType{"azure.platform.upbound.io/v1alpha1", "Network"}
	aksType          = resourceType{"azure.platform.upbound.io/v1alpha1", "AKS"}

	releaseType = resourceType{"helm.m.crossplane.io/v1beta1", "Release"}
	objectType  = resourceType{"kubernetes.m.crossplane.io/v1alpha1", "Object"}
	usageType   = resourceType{"protection.crossplane.io/v1beta1", "Usage"}

	accountType        = resourceType{"storage.azure.m.upbound.io/v1beta1", "Account"}
	containerType      = resourceType{"storage.azure.m.upbound.io/v1beta1", "Container"}
	identityType       = resourceType{"managedidentity.azure.m.upbound.io/v1beta1", "UserAssignedIdentity"}
	federationType     = resourceType{"managedidentity.azure.m.upbound.io/v1beta1", "FederatedIdentityCredential"}
	roleAssignmentType = resourceType{"authorization.azure.m.upbound.io/v1beta1", "RoleAssignment"}
	publicIPType       = resourceType{"network.azure.m.upbound.io/v1beta1", "PublicIP"}
)

const (
	resourceName = "crossplane.io/composition-resource-name"
	externalName = "crossplane.io/external-name"
)

// merge is the union of objects. A key of a later one replaces the same key of an earlier one, as a whole.
func merge(objs ...obj) obj {
	out := obj{}
	for _, o := range objs {
		maps.Copy(out, o)
	}
	return out
}

// set returns a copy of m with the field at path, "a.b", set. Every parent has to be there.
func set(m obj, path string, value any) obj {
	first, rest, nested := strings.Cut(path, ".")
	if nested {
		value = set(m[first].(obj), rest, value)
	}
	return merge(m, obj{first: value})
}

// less returns a copy of m without the field at path, "a.b". It has to be there.
func less(m obj, path string) obj {
	first, rest, nested := strings.Cut(path, ".")
	if nested {
		return merge(m, obj{first: less(m[first].(obj), rest)})
	}
	if _, ok := m[first]; !ok {
		panic("no field " + first)
	}
	out := merge(m)
	delete(out, first)
	return out
}

// --- The XR ---

// controlPlane is the XR of a case, or a peer among its extra resources.
func controlPlane(metadata, parameters obj) obj {
	return obj{
		"apiVersion": controlPlaneType.apiVersion,
		"kind":       controlPlaneType.kind,
		"metadata":   metadata,
		"spec":       obj{"parameters": parameters},
	}
}

// xr is the smallest XR, which leaves every default to the XRD, with the given parameters on top. Its name is never its
// id. It has no namespace, so it is in "default".
func xr(parameters obj) obj { return xrAs(obj{"name": "test-xr"}, parameters) }

func xrAs(metadata, parameters obj) obj {
	return controlPlane(metadata, merge(obj{
		"id":       "test-cp",
		"location": "eastus",
		"nodes":    obj{"count": 2},
	}, parameters))
}

// --- What the smallest XR composes ---

var (
	network     = ref{networkType, "test-cp"}
	aks         = ref{aksType, "test-cp"}
	uxp         = release("uxp")
	certManager = release("certmanager")

	smallest = append([]ref{network, aks, uxp, certManager}, usages("release-aks", "aks-network")...)

	// envoyGateway comes with Argo CD and with k8gb.
	envoyGateway = append([]ref{release("envoy-gateway")},
		usages("envoy-gateway-aks", "envoy-proxy-config-aks", "gateway-class-aks", "envoy-gateway-gateway-class")...)
)

func release(name string) ref { return ref{releaseType, "test-cp-" + name} }
func object(name string) ref  { return ref{objectType, "test-cp-" + name} }

func objects(names ...string) []ref { return refs(objectType, "test-cp-", names) }
func usages(names ...string) []ref  { return refs(usageType, "test-cp-usage-", names) }

func refs(t resourceType, prefix string, names []string) []ref {
	out := make([]ref, 0, len(names))
	for _, name := range names {
		out = append(out, ref{t, prefix + name})
	}
	return out
}

// --- What is observed ---

// observed is a composed resource as Crossplane reads it back, found by its composition resource name key.
func observed(key string, r ref, status obj) obj { return observedIn("default", key, r, status) }

// observedIn is observed in the namespace of the XR. Without it, or without its name, the resource would be ignored.
func observedIn(namespace, key string, r ref, status obj) obj {
	return obj{
		"apiVersion": r.apiVersion,
		"kind":       r.kind,
		"metadata":   obj{"name": r.name, "namespace": namespace, "annotations": obj{resourceName: key}},
		"status":     status,
	}
}

// identifiedAs is an observed resource, or an expectation, with this external name.
func identifiedAs(r obj, external string) obj {
	metadata := r["metadata"].(obj)
	annotations, _ := metadata["annotations"].(obj)
	return merge(r, obj{"metadata": merge(metadata, obj{"annotations": merge(annotations, obj{externalName: external})})})
}

// networkGroup is the resource group that the Network of test-cp made, as the function finds it by its label.
var networkGroup = obj{
	"apiVersion": "azure.m.upbound.io/v1beta1",
	"kind":       "ResourceGroup",
	"metadata": obj{
		"name":      "test-cp-rg",
		"namespace": "default",
		"labels":    obj{"azure.platform.upbound.io/network-id": "test-cp"},
	},
	"status": obj{"atProvider": obj{"id": "/subscriptions/x/resourceGroups/test-cp-rg"}},
}

// roleID is the ID in Azure of the role assignment with this name.
func roleID(scope, name string) string {
	return scope + "/providers/Microsoft.Authorization/roleAssignments/" + name
}

// roleName is the name in Azure that the function gives a role assignment, so that a later run finds it: a UUID, version
// 5, in the namespace for URLs.
func roleName(scope, role, principal string) string {
	return uuid.NewSHA1(uuid.NameSpaceURL, []byte(strings.ToLower(scope+"|"+role+"|"+principal))).String()
}

// deployed is the status of a Helm release that is installed.
var deployed = obj{"atProvider": obj{"state": "deployed"}}

func deployedRelease(name string) obj { return observed(name+"-release", release(name), deployed) }

// inTheCluster is the status of an Object whose object in the cluster has this one.
func inTheCluster(status obj) obj {
	return obj{"atProvider": obj{"manifest": obj{"status": status}}}
}

// keyOf is the composition resource name of an observed resource.
func keyOf(r obj) string { return r["metadata"].(obj)["annotations"].(obj)[resourceName].(string) }

// roleOn is what the provider reports for a role that this principal has on this scope.
func roleOn(principal, scope string) obj {
	return obj{"atProvider": obj{"principalId": principal, "scope": scope}}
}

// configFor is what the provider reports for a BackupConfig of this container.
func configFor(account, container string) obj {
	return obj{"atProvider": obj{"manifest": obj{"spec": obj{"objectStorage": obj{
		"bucket": container, "config": obj{"storage_account": account},
	}}}}}
}

// containerIn is what the provider reports for a Container.
func containerIn(account, container string) obj {
	return obj{"atProvider": obj{
		"id": "https://" + account + ".blob.core.windows.net/" + container, "storageAccountName": account,
	}}
}

func conditions(c ...any) obj { return obj{"conditions": list(c)} }

var (
	isReady   = obj{"type": "Ready", "status": "True"}
	notReady  = obj{"type": "Ready", "status": "False"}
	isSynced  = obj{"type": "Synced", "status": "True"}
	notSynced = obj{"type": "Synced", "status": "False"}
)

// --- What is expected ---

// expect expects the resource with at least this spec.
func expect(r ref, spec obj) obj {
	return obj{"apiVersion": r.apiVersion, "kind": r.kind, "metadata": obj{"name": r.name}, "spec": spec}
}

// whole expects the resource with every key in it.
func whole(key string, r ref, spec obj) obj {
	return exactResource(r, "default", obj{resourceName: key}, spec)
}

func parameters(p obj) obj  { return obj{"parameters": p} }
func forProvider(p obj) obj { return obj{"forProvider": p} }
func manifest(m obj) obj    { return forProvider(obj{"manifest": m}) }

// uxpMetering is what every control plane sets for UXP's controller.
var uxpMetering = obj{"podSecurityContext": obj{"fsGroup": 65532, "fsGroupChangePolicy": "OnRootMismatch"}}

// uxpValues are the values of the UXP release with these for its controller.
func uxpValues(manager obj) obj {
	return forProvider(obj{"values": obj{"upbound": obj{"manager": manager}}})
}

// identityAnnotation makes AKS workload identity give a service account's pods this client id.
func identityAnnotation(clientID string) obj {
	return obj{"azure.workload.identity/client-id": clientID}
}

// composes expects the XR to compose exactly these resources.
func composes(refs ...[]ref) obj {
	var all []ref
	for _, r := range refs {
		all = append(all, r...)
	}
	return expect(ref{controlPlaneType, "test-xr"}, obj{"crossplane": obj{"resourceRefs": resourceRefs(all)}})
}

// withStatus adds status.controlplane to an XR. In an expectation it is pinned as given: exact() it, or leave keys out.
func withStatus(controlPlane obj, status any) obj {
	return merge(controlPlane, obj{"status": obj{"controlplane": status}})
}

// waiting is the ControlPlane's own Ready condition until everything observed is synced and ready.
func waiting(ready, total int) obj {
	return obj{
		"type":    "Ready",
		"status":  "False",
		"reason":  "Creating",
		"message": fmt.Sprintf("Waiting for resources: %d/%d ready", ready, total),
	}
}
