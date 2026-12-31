package main

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/testing/protocmp"
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/logging"
	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

type obj = map[string]any

const (
	secretName    = "uxp-license"
	resourceGroup = "/subscriptions/s/resourceGroups/my-ctp-rg"
	identityID    = resourceGroup + "/providers/Microsoft.ManagedIdentity/userAssignedIdentities/my-ctp-backup-identity"
	ownAccount    = resourceGroup + "/providers/Microsoft.Storage/storageAccounts/myctpbackups"
	sourceAccount = "/subscriptions/other/resourceGroups/old-ctp-rg/providers/Microsoft.Storage/storageAccounts/oldbackups"
)

// everything are parameters with every add-on on.
func everything() obj {
	return obj{
		"id": "my-ctp", "location": "westeurope", "providerConfigName": "azure",
		"nodes": obj{"count": 3, "vmSize": "Standard_D8s_v5"},
		"backup": obj{
			"enabled": "yes", "location": "myctpbackups/uxp", "schedule": "@daily",
			"installFrom": obj{"location": "oldbackups/uxp-old", "storageAccountId": sourceAccount, "name": "b1"},
		},
		"license":                        obj{"secretRef": obj{"name": secretName, "namespace": "licenses"}},
		"providerVerticalPodAutoscaling": obj{"enabled": "yes"},
		"knative":                        obj{"enabled": "yes"},
		"k8gb":                           obj{"enabled": "yes", "dnsZone": "gslb.example.org", "parentZone": "example.org"},
		"argocd":                         obj{"enabled": "yes", "hostname": "argocd.example.org", "url": "https://github.com/example/apps"},
	}
}

// with is parameters with some of them replaced; nil removes one.
func with(parameters obj, changes obj) obj {
	out := maps.Clone(parameters)
	for k, v := range changes {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

func controlPlane(namespace, name string, parameters obj) obj {
	return obj{
		"apiVersion": "azure.platform.upbound.io/v1alpha1",
		"kind":       "ControlPlane",
		"metadata":   obj{"name": name, "namespace": namespace},
		"spec":       obj{"parameters": parameters},
	}
}

func protoResource(t *testing.T, v any) *fnv1.Resource {
	t.Helper()
	bs, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return &fnv1.Resource{Resource: resource.MustStructJSON(string(bs))}
}

func condition(conditionType, status string) obj {
	return obj{"type": conditionType, "status": status}
}

// reports is what the function reads from an observed resource, in status.
func reports(key resource.Name) obj {
	manifest := func(m obj) obj { return obj{"atProvider": obj{"manifest": m}} }
	switch key {
	case keyCluster:
		return obj{"aks": obj{
			"clusterName": "my-xr-aks", "nodes": obj{"vmSize": "Standard_D8s_v5"},
			"oidcUrl": "https://issuer.example.org/", "identityPrincipalId": "cluster-principal",
		}}
	case keyBackupIdentity:
		return obj{"atProvider": obj{"clientId": "backup-client", "principalId": "backup-principal"}}
	case keyBackupStorageAccount:
		return obj{"atProvider": obj{"id": ownAccount}}
	case keyBackupContainer:
		return containerIn("myctpbackups", "uxp")
	case keyBackupRole:
		return roleOn(ownAccount)
	case keyBackupSourceRole:
		return roleOn(sourceAccount)
	case keyBackupConfig:
		return configFor("myctpbackups", "uxp")
	case keyBackupSourceConfig:
		return configFor("oldbackups", "uxp-old")
	case keyBackupRestore:
		return manifest(obj{"kind": "Restore", "status": obj{"phase": "Completed"}})
	case keyKnativeServing:
		return manifest(obj{"status": obj{"conditions": []any{condition("Ready", "True")}}})
	case keyK8gbIP:
		return obj{"atProvider": obj{
			"ipAddress": "203.0.113.7",
			"id":        resourceGroup + "/providers/Microsoft.Network/publicIPAddresses/my-ctp-k8gb-ip",
		}}
	case keyK8gbIPRole:
		return obj{"atProvider": obj{"principalId": "cluster-principal", "scope": resourceGroup}}
	case keyK8gbCoreDNS:
		return manifest(obj{"status": obj{"loadBalancer": obj{"ingress": []any{obj{"ip": "203.0.113.7"}}}}})
	}
	if identities[key].kind == "Release" {
		return obj{"atProvider": obj{"state": "deployed"}}
	}
	return obj{}
}

// roleOn is what the provider reports for a role of the backup's identity.
func roleOn(scope string) obj {
	return obj{"atProvider": obj{"principalId": "backup-principal", "scope": scope}}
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

type observations map[resource.Name]obj

// externalNames are the IDs that Azure gave the resources which the provider doesn't
// find by name. An earlier version of the package made the roles, so the provider
// chose their names.
var externalNames = map[resource.Name]string{
	keyBackupIdentity:   identityID,
	keyBackupRole:       ownAccount + "/providers/Microsoft.Authorization/roleAssignments/made-up-1",
	keyBackupSourceRole: sourceAccount + "/providers/Microsoft.Authorization/roleAssignments/made-up-2",
	keyK8gbIPRole:       resourceGroup + "/providers/Microsoft.Authorization/roleAssignments/made-up-3",
}

// settled is every resource that isn't a Usage, there and ready.
func settled() observations {
	p := &parameters{id: "my-ctp", backup: backupParameters{location: blobContainer{"myctpbackups", "uxp"}}}
	out := observations{}
	for _, key := range append(slices.Collect(maps.Keys(identities)), keyBackupStorageAccount) {
		id, _ := p.identityOf(key)
		status := reports(key)
		status["conditions"] = []any{condition("Synced", "True"), condition("Ready", "True")}
		metadata := obj{"name": id.name, "namespace": "platform"}
		if external, ok := externalNames[key]; ok {
			metadata["annotations"] = obj{externalNameAnnotation: external}
		}
		out[key] = obj{"apiVersion": id.apiVersion, "kind": id.kind, "metadata": metadata, "status": status}
	}
	return out
}

// but replaces the status of one resource; nil removes the resource.
func (o observations) but(key resource.Name, status obj) observations {
	out := maps.Clone(o)
	if status == nil {
		delete(out, key)
		return out
	}
	out[key] = maps.Clone(o[key])
	out[key]["status"] = status
	return out
}

type options struct {
	xr       obj // instead of one with the parameters
	observed observations
	peers    []obj
	// noResourceGroup is before the Network has made its resource group.
	noResourceGroup bool
}

func requestFor(t *testing.T, parameters obj, o options) *fnv1.RunFunctionRequest {
	t.Helper()
	if o.xr == nil {
		o.xr = controlPlane("platform", "my-xr", parameters)
	}
	req := &fnv1.RunFunctionRequest{Observed: &fnv1.State{Composite: protoResource(t, o.xr), Resources: map[string]*fnv1.Resource{}}}
	for key, r := range o.observed {
		req.Observed.Resources[string(key)] = protoResource(t, r)
	}
	req.RequiredResources = map[string]*fnv1.Resources{}
	if !o.noResourceGroup {
		req.RequiredResources[lookupResourceGroup] = &fnv1.Resources{Items: []*fnv1.Resource{protoResource(t, obj{
			"apiVersion": "azure.m.upbound.io/v1beta1", "kind": "ResourceGroup",
			"metadata": obj{"name": "my-ctp-rg", "namespace": "platform"},
			"status":   obj{"atProvider": obj{"id": resourceGroup}},
		})}}
	}
	if o.peers != nil {
		found := &fnv1.Resources{}
		for _, p := range o.peers {
			found.Items = append(found.Items, protoResource(t, p))
		}
		req.RequiredResources[lookupControlPlanes] = found
	}
	return req
}

func runRequest(t *testing.T, req *fnv1.RunFunctionRequest) *fnv1.RunFunctionResponse {
	t.Helper()
	f := &Function{log: logging.NewNopLogger()}
	rsp, err := f.RunFunction(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return rsp
}

func messages(rsp *fnv1.RunFunctionResponse, severity fnv1.Severity) []string {
	var out []string
	for _, r := range rsp.GetResults() {
		if r.GetSeverity() == severity {
			out = append(out, r.GetMessage())
		}
	}
	return out
}

// run fails on a Fatal result.
func run(t *testing.T, parameters obj, o options) *fnv1.RunFunctionResponse {
	t.Helper()
	rsp := runRequest(t, requestFor(t, parameters, o))
	if fatal := messages(rsp, fnv1.Severity_SEVERITY_FATAL); len(fatal) != 0 {
		t.Fatalf("fatal results: %q", fatal)
	}
	return rsp
}

func composedNames(rsp *fnv1.RunFunctionResponse) []string {
	return slices.Sorted(maps.Keys(rsp.GetDesired().GetResources()))
}

func isComposed(rsp *fnv1.RunFunctionResponse, key resource.Name) bool {
	return rsp.GetDesired().GetResources()[string(key)] != nil
}

// at reads a value of a composed resource, or nil.
func at(rsp *fnv1.RunFunctionResponse, key resource.Name, path ...string) any {
	return dig(rsp.GetDesired().GetResources()[string(key)].GetResource().AsMap(), path...)
}

func status(rsp *fnv1.RunFunctionResponse, path ...string) any {
	return dig(rsp.GetDesired().GetComposite().GetResource().AsMap(), append([]string{"status", "controlplane"}, path...)...)
}

func dig(v any, path ...string) any {
	for _, p := range path {
		m, _ := v.(map[string]any)
		v = m[p]
	}
	return v
}

func annotation(rsp *fnv1.RunFunctionResponse, key resource.Name, name string) any {
	return at(rsp, key, "metadata", "annotations", name)
}

// grant is what the RoleAssignment key grants, or nil without one. Its name in Azure
// isn't part of it, see TestAzureIDs.
func grant(rsp *fnv1.RunFunctionResponse, key resource.Name) any {
	forProvider, ok := at(rsp, key, "spec", "forProvider").(obj)
	if !ok {
		return nil
	}
	return with(forProvider, obj{"name": nil})
}

// Every resource is composed, with the identity that names.go gives it, in the
// XR's namespace. The composition tests pin the names themselves.
func TestIdentity(t *testing.T) {
	in, err := newInput(requestFor(t, everything(), options{}))
	if err != nil {
		t.Fatal(err)
	}
	rsp := run(t, everything(), options{observed: settled()})
	want := map[string]bool{string(keyBackupStorageAccount): true}
	for key := range identities {
		want[string(key)] = true
	}
	usages := 0
	for name, r := range rsp.GetDesired().GetResources() {
		got := r.GetResource().AsMap()
		id, err := in.identityOf(resource.Name(name))
		if err != nil {
			t.Error(err)
			continue
		}
		if diff := cmp.Diff(obj{"name": id.name, "namespace": "platform"}, obj{
			"name": dig(got, "metadata", "name"), "namespace": dig(got, "metadata", "namespace"),
		}); diff != "" {
			t.Errorf("%s (-want +got):\n%s", name, diff)
		}
		if got["kind"] == "Usage" {
			usages++
			if !strings.HasPrefix(name, "usage-") {
				t.Errorf("%s is a Usage", name)
			}
			continue
		}
		if !want[name] {
			t.Errorf("%s is composed, but isn't expected", name)
		}
		delete(want, name)
	}
	if len(want) != 0 {
		t.Errorf("not composed: %v", slices.Sorted(maps.Keys(want)))
	}
	if total := len(rsp.GetDesired().GetResources()); total != 57 || usages != 19 {
		t.Errorf("want 57 resources with 19 Usages, got %d with %d", total, usages)
	}
	if got := messages(rsp, fnv1.Severity_SEVERITY_NORMAL); len(got) != 0 {
		t.Errorf("nothing waits, but there are messages: %q", got)
	}
}

func TestNamespaceDefaults(t *testing.T) {
	xr := controlPlane("", "my-xr", everything())
	delete(xr["metadata"].(obj), "namespace")
	rsp := run(t, nil, options{xr: xr})
	if got := at(rsp, keyNetwork, "metadata", "namespace"); got != "default" {
		t.Errorf("namespace: want default, got %v", got)
	}
}

func TestExternalNames(t *testing.T) {
	want := map[string]any{
		string(keyArgoCDRelease):        "argocd",
		string(keyK8gbRelease):          "k8gb",
		string(keyBackupStorageAccount): "myctpbackups",
		string(keyBackupContainer):      "uxp",
	}
	for key, external := range externalNames {
		want[string(key)] = external
	}
	rsp := run(t, everything(), options{observed: settled()})
	got := map[string]any{}
	for name := range rsp.GetDesired().GetResources() {
		if external := annotation(rsp, resource.Name(name), externalNameAnnotation); external != nil {
			got[name] = external
		}
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("external names (-want +got):\n%s", diff)
	}
}

// A closed gate says what it waits for.
func TestGateMessages(t *testing.T) {
	const (
		license    = "vpa-release: composed once uxp-license is ready"
		restore    = "backup-restore: composed once " + restoreWaitsFor
		access     = "backup-identity, backup-federation, backup-role, backup-sa and controller-restart"
		backupRole = "backup-role: composed once backup-identity reports its principal id and backup-storage-account its id"
		k8gbRole   = "k8gb-ip-role: composed once aks reports the principal id of its identity and k8gb-ip its id"
	)
	backup := with(everything()["backup"].(obj), obj{"installFrom": nil})
	noAccess := settled().but(keyBackupIdentity, nil).but(keyBackupFederation, nil).but(keyBackupRole, nil).
		but(keyBackupServiceAccount, nil).but(keyControllerRestart, nil)
	cases := map[string]struct {
		parameters obj
		o          options
		want       []string
	}{
		"NothingObserved": {
			parameters: everything(),
			want: []string{
				"envoy-proxy-config and gateway-class: composed once envoy-gateway-release is deployed",
				k8gbRole,
				"k8gb-release: composed once k8gb-ip-role is ready",
				"argocd-gateway and argocd-httproute: composed once envoy-gateway-release is deployed",
				"argocd-issuer and argocd-cert: composed once certmanager-release is deployed",
				"argocd-app: composed once argocd-release is deployed",
				"backup-identity, backup-federation, backup-role, backup-source-role, backup-sa and controller-restart: composed once uxp-release is deployed and aks reports its OIDC issuer",
				restore,
				license,
				"knative-operator-release, knative-serving-ns and knative-serving-cr: composed once uxp-license is ready",
				"upbound-runtime-config: composed once vpa-release is deployed or knative-serving-cr serves",
			},
		},
		"NothingToRestore": {
			parameters: with(everything(), obj{"backup": backup}),
			o:          options{observed: noAccess.but(keyUXPRelease, obj{})},
			want:       []string{access + ": composed once uxp-release is deployed"},
		},
		"ClusterReportsNothing": {
			parameters: with(everything(), obj{"backup": backup}),
			o:          options{observed: noAccess.but(keyCluster, obj{}).but(keyK8gbIPRole, nil)},
			want:       []string{k8gbRole, access + ": composed once aks reports its OIDC issuer"},
		},
		"StorageAccountReportsNothing": {
			parameters: everything(),
			o:          options{observed: settled().but(keyBackupStorageAccount, obj{}).but(keyBackupRole, nil)},
			want:       []string{backupRole},
		},
		"NoResourceGroup": {
			parameters: everything(),
			o:          options{observed: settled().but(keyBackupIdentity, nil), noResourceGroup: true},
			want:       []string{"backup-identity: composed once the network's resource group reports its id"},
		},
		"KnativeWaitsForItsOperator": {
			parameters: everything(),
			o: options{observed: settled().but(keyKnativeOperatorRelease, obj{}).
				but(keyKnativeServingNamespace, nil).but(keyKnativeServing, nil)},
			want: []string{"knative-serving-ns and knative-serving-cr: composed once certmanager-release and knative-operator-release are deployed"},
		},
		"LicenseWithheld": {
			parameters: with(everything(), obj{"knative": nil}),
			o: options{
				observed: settled().but(keyLicenseSecret, nil).but(keyLicense, nil).but(keyVPARelease, nil),
				peers:    []obj{claimant("a", "other", "2026-01-01T00:00:00Z", "licenses")},
			},
			want: []string{"uxp-license-secret and uxp-license: composed once ControlPlane a/other no longer claims the license Secret", license},
		},
		"NoAddOns": {
			parameters: obj{"id": "my-ctp", "location": "westeurope", "nodes": obj{"count": 1}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := messages(run(t, tc.parameters, tc.o), fnv1.Severity_SEVERITY_NORMAL)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// managementMode decides the policies of every managed resource but the few that
// have their own. Only Full, which is also what an unknown mode counts as, deletes
// the storage account and its container. No mode deletes what UXP's chart installed,
// or does more than watch a Restore that is there.
func TestManagementPolicies(t *testing.T) {
	policies := func(p ...any) []any { return p }
	observe, updated := policies("Observe"), policies("Observe", "Create", "Update", "LateInitialize")
	kept := policies("Create", "Observe")
	cases := map[string]struct {
		mode                            any // nil: not set
		all, storage, operator, patched []any
	}{
		"Default":     {nil, policies("*"), policies("*"), kept, updated},
		"Full":        {"Full", policies("*"), policies("*"), kept, updated},
		"Unknown":     {"Other", policies("*"), policies("*"), kept, updated},
		"Provision":   {"Provision", updated, updated, kept, updated},
		"ObserveOnly": {"ObserveOnly", observe, observe, observe, observe},
		"Deprovision": {"Deprovision", policies("Create", "Delete", "Observe"), policies("Observe", "Create"), kept, kept},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, with(everything(), obj{"managementMode": tc.mode}), options{observed: settled()})
			for name := range rsp.GetDesired().GetResources() {
				want := tc.all
				path := []string{"spec", "managementPolicies"}
				switch key := resource.Name(name); key {
				case keyNetwork, keyCluster:
					path = []string{"spec", "parameters", "managementPolicies"}
				case keyBackupStorageAccount, keyBackupContainer:
					want = tc.storage
				case keyK8gbCoreDNS, keyBackupRestore:
					want = observe
				case keyKnativeOperatorRelease:
					want = tc.operator
				case keyBackupServiceAccount, keyControllerRestart:
					want = tc.patched
				default:
					if strings.HasPrefix(name, "usage-") {
						want = nil
					}
				}
				got, _ := at(rsp, resource.Name(name), path...).([]any)
				if diff := cmp.Diff(want, got); diff != "" {
					t.Errorf("%s: management policies (-want +got):\n%s", name, diff)
				}
			}
		})
	}
}

// function-auto-ready decides what is ready, from the Ready condition of each
// resource. The function marks none, so a Release that is deployed but not ready,
// as after an upgrade that failed, holds the XR back.
func TestReadinessIsLeftToAutoReady(t *testing.T) {
	rsp := run(t, everything(), options{observed: settled()})
	for name, r := range rsp.GetDesired().GetResources() {
		if got := annotation(rsp, resource.Name(name), "crossplane.io/ready"); got != nil {
			t.Errorf("%s: annotation crossplane.io/ready: want none, got %v", name, got)
		}
		if r.GetReady() != fnv1.Ready_READY_UNSPECIFIED {
			t.Errorf("%s: ready is %v", name, r.GetReady())
		}
	}
}

// status.controlplane.created is the time the API server gave the XR. Before that
// there is no such key: an empty string is no time.
func TestStatusCreated(t *testing.T) {
	cases := map[string]struct {
		timestamp any
		want      any
	}{
		"Created":       {"2026-03-02T08:07:06Z", "2026-03-02T08:07:06Z"},
		"NoTimestamp":   {nil, nil},
		"NullTimestamp": {json.RawMessage("null"), nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			xr := controlPlane("platform", "my-xr", everything())
			if tc.timestamp != nil {
				xr["metadata"].(obj)["creationTimestamp"] = tc.timestamp
			}
			cp, _ := status(run(t, nil, options{xr: xr})).(map[string]any)
			got, there := cp["created"]
			if got != tc.want || there != (tc.want != nil) {
				t.Errorf("status.controlplane.created: want %v, got %v (there: %t)", tc.want, got, there)
			}
		})
	}
}

// A lookup is asked for only where something reads it. The set of labels for the
// ControlPlanes is empty but there: without any criterion Crossplane refuses the
// selector.
func TestLookups(t *testing.T) {
	controlPlanes := &fnv1.ResourceSelector{
		ApiVersion: "azure.platform.upbound.io/v1alpha1",
		Kind:       "ControlPlane",
		Match:      &fnv1.ResourceSelector_MatchLabels{MatchLabels: &fnv1.MatchLabels{}},
	}
	group := &fnv1.ResourceSelector{
		ApiVersion: "azure.m.upbound.io/v1beta1",
		Kind:       "ResourceGroup",
		Namespace:  ptr.To("platform"),
		Match: &fnv1.ResourceSelector_MatchLabels{MatchLabels: &fnv1.MatchLabels{
			Labels: map[string]string{"azure.platform.upbound.io/network-id": "my-ctp"},
		}},
	}
	requirements := func(selectors map[string]*fnv1.ResourceSelector) *fnv1.Requirements {
		return &fnv1.Requirements{Resources: selectors}
	}
	want := requirements(map[string]*fnv1.ResourceSelector{"allControlPlanes": controlPlanes})
	off := obj{"enabled": "no"}
	cases := map[string]struct {
		changes obj
		want    *fnv1.Requirements
	}{
		"All": {obj{}, requirements(map[string]*fnv1.ResourceSelector{
			"allControlPlanes": controlPlanes, "networkResourceGroup": group,
		})},
		"LicenseAndK8gb": {obj{"backup": nil}, want},
		"License":        {obj{"backup": nil, "k8gb": nil}, want},
		"K8gb":           {obj{"backup": nil, "license": nil}, want},
		"Backup": {obj{"license": nil, "k8gb": nil}, requirements(map[string]*fnv1.ResourceSelector{
			"networkResourceGroup": group,
		})},
		"Off":  {obj{"license": nil, "k8gb": off, "backup": off}, nil},
		"None": {obj{"license": nil, "k8gb": nil, "backup": nil}, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := run(t, with(everything(), tc.changes), options{}).GetRequirements()
			if diff := cmp.Diff(tc.want, got, protocmp.Transform()); diff != "" {
				t.Errorf("requirements (-want +got):\n%s", diff)
			}
		})
	}
}

// What earlier pipeline steps desire stays, also in the status.
func TestEarlierSteps(t *testing.T) {
	earlier := func(t *testing.T) *fnv1.State {
		return &fnv1.State{
			Composite: protoResource(t, obj{"status": obj{"other": "x", "controlplane": obj{"extra": "y"}}}),
			Resources: map[string]*fnv1.Resource{"earlier": protoResource(t, obj{"apiVersion": "v1", "kind": "ConfigMap"})},
		}
	}
	t.Run("Kept", func(t *testing.T) {
		req := requestFor(t, everything(), options{})
		req.Desired = earlier(t)
		rsp := runRequest(t, req)
		if !slices.Contains(composedNames(rsp), "earlier") || !slices.Contains(composedNames(rsp), string(keyNetwork)) {
			t.Errorf("desired resources: want the earlier one and ours, got %v", composedNames(rsp))
		}
		if got := dig(rsp.GetDesired().GetComposite().GetResource().AsMap(), "status", "other"); got != "x" {
			t.Errorf("status.other: want x, got %v", got)
		}
		if status(rsp, "extra") != "y" || status(rsp, "uxp", "ready") != false {
			t.Errorf("status.controlplane: want the earlier key and ours, got %v", status(rsp))
		}
	})
	t.Run("UntouchedOnAnError", func(t *testing.T) {
		req := requestFor(t, with(everything(), obj{"nodes": "three"}), options{})
		req.Desired = earlier(t)
		rsp := runRequest(t, req)
		if fatal := messages(rsp, fnv1.Severity_SEVERITY_FATAL); len(fatal) != 1 || !strings.HasPrefix(fatal[0], "cannot convert composite resource: ") {
			t.Errorf("fatal results: want one about the composite resource, got %q", fatal)
		}
		if diff := cmp.Diff(earlier(t), rsp.GetDesired(), protocmp.Transform()); diff != "" {
			t.Errorf("desired state (-want +got):\n%s", diff)
		}
	})
}

type configMap struct {
	noValidate
	name resource.Name
}

func (c configMap) Build(*input) (built, error) {
	return built{resources: map[resource.Name]*resource.DesiredComposed{c.name: resource.NewDesiredComposed()}}, nil
}

// Without the error one of the two resources would silently be missing.
func TestDuplicateResourceName(t *testing.T) {
	in, err := newInput(requestFor(t, everything(), options{}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compose(in, []component{configMap{name: "a"}, configMap{name: "b"}}, nil); err != nil {
		t.Errorf("different names: %v", err)
	}
	_, err = compose(in, []component{configMap{name: "a"}, configMap{name: "a"}}, nil)
	if err == nil || err.Error() != "more than one component builds the resource a" {
		t.Errorf("same name: want an error naming it, got %v", err)
	}
}
