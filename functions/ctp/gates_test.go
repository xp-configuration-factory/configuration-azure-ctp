package main

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

// failed is the status of a Release whose upgrade failed.
var failed = obj{"atProvider": obj{"state": "failed"}}

// installed is settled, with the specs that the function gave the resources.
func installed(t *testing.T) observations {
	t.Helper()
	out := settled()
	for key, spec := range specs(run(t, everything(), options{observed: out})) {
		if r, ok := out[key]; ok {
			r["spec"] = spec
		}
	}
	return out
}

// silent is without what any resource reports: every gate is closed.
func (o observations) silent() observations {
	out := maps.Clone(o)
	for key := range o {
		out = out.but(key, obj{})
	}
	return out
}

// withoutPrincipal has nothing left that knows the principal of the backup's identity.
func withoutPrincipal(o observations) observations {
	o = o.but(keyBackupIdentity, obj{}).but(keyBackupRole, reports(keyBackupRole))
	delete(o[keyBackupRole], "spec")
	return o
}

func specs(rsp *fnv1.RunFunctionResponse) map[resource.Name]any {
	out := map[resource.Name]any{}
	for name := range rsp.GetDesired().GetResources() {
		out[resource.Name(name)] = at(rsp, resource.Name(name), "spec")
	}
	return out
}

// published is the XR once its status has the delegation of a settled k8gb.
func published(t *testing.T, parameters obj) obj {
	t.Helper()
	xr := controlPlane("platform", "my-xr", parameters)
	xr["status"] = obj{"controlplane": obj{"k8gb": status(run(t, everything(), options{observed: settled()}), "k8gb")}}
	return xr
}

// Crossplane deletes what is missing from the desired state. So whatever a
// resource stops reporting, everything that is there stays, as it is.
func TestClosedGateChangesNothing(t *testing.T) {
	there, xr := installed(t), published(t, everything())
	// The parent zone is fed from the first two.
	lasting := func(rsp *fnv1.RunFunctionResponse) []any {
		return []any{status(rsp, "k8gb", "glueAddresses"), status(rsp, "k8gb", "delegationRecord"), status(rsp, "backup", "identityClientId")}
	}
	before := run(t, nil, options{xr: xr, observed: there})
	if slices.Contains([]bool{lasting(before)[0] != nil, lasting(before)[1] != nil, lasting(before)[2] != nil}, false) {
		t.Fatalf("not in the status of a settled control plane: %v", lasting(before))
	}
	check := func(t *testing.T, o options, ignored ...resource.Name) {
		t.Helper()
		o.xr = xr
		rsp := run(t, nil, o)
		got, want := specs(rsp), specs(before)
		for _, key := range ignored {
			delete(got, key)
			delete(want, key)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("specs (-everything reported +now):\n%s", diff)
		}
		if diff := cmp.Diff(lasting(before), lasting(rsp)); diff != "" {
			t.Errorf("status (-everything reported +now):\n%s", diff)
		}
		if waiting := messages(rsp, fnv1.Severity_SEVERITY_NORMAL); len(ignored) == 0 && len(waiting) != 0 {
			t.Errorf("nothing waits for its first creation, but there are messages: %q", waiting)
		}
	}

	for key := range there {
		t.Run("Silent/"+string(key), func(t *testing.T) {
			check(t, options{observed: there.but(key, obj{})})
		})
		// It is composed again, or waits. What was built on it stays.
		t.Run("Gone/"+string(key), func(t *testing.T) {
			check(t, options{observed: there.but(key, nil)}, key)
		})
		if identities[key].kind == "Release" {
			t.Run("Failed/"+string(key), func(t *testing.T) {
				check(t, options{observed: there.but(key, failed)})
			})
		}
	}
	t.Run("LicenseClaimedByAnother", func(t *testing.T) {
		check(t, options{observed: there, peers: []obj{claimant("a", "other", "2026-01-01T00:00:00Z", "licenses")}})
	})
	t.Run("AllSilent", func(t *testing.T) {
		check(t, options{observed: there.silent()})
	})
}

// What the user switches off goes, whether or not its gates are open.
func TestSwitchedOffIsRemoved(t *testing.T) {
	off := obj{"enabled": "no"}
	argoCD := []resource.Name{
		keyArgoCDRelease, keyArgoCDGateway, keyArgoCDRoute, keyArgoCDIssuer, keyArgoCDCertificate, keyArgoCDApplication,
	}
	k8gb := []resource.Name{keyK8gbIP, keyK8gbIPRole, keyK8gbRelease, keyK8gbCoreDNS}
	envoyGateway := []resource.Name{keyEnvoyGatewayRelease, keyEnvoyProxy, keyGatewayClass}
	autoscaler := []resource.Name{keyVPARelease}
	knative := []resource.Name{keyKnativeOperatorRelease, keyKnativeServingNamespace, keyKnativeServing}
	both := []any{"--enable-provider-vpa", "--enable-knative-runtime"}
	capabilityOf := map[any]any{"--enable-provider-vpa": "ProviderVPA", "--enable-knative-runtime": "FunctionKnativeRuntime"}

	there := installed(t)
	backup := everything()["backup"].(obj)
	cases := map[string]struct {
		changes obj
		gone    []resource.Name
		on      []any // the features of UXP, by the argument of its controller
	}{
		"ArgoCD":        {obj{"argocd": off}, argoCD, both},
		"K8gb":          {obj{"k8gb": off}, k8gb, both},
		"ArgoCDAndK8gb": {obj{"argocd": off, "k8gb": nil}, slices.Concat(argoCD, k8gb, envoyGateway), both},
		"Backup": {obj{"backup": off}, []resource.Name{
			keyBackupStorageAccount, keyBackupContainer, keyBackupConfig, keyBackupRBAC, keyBackupRBACBinding, keyBackupSchedule,
			keyBackupIdentity, keyBackupFederation, keyBackupRole, keyBackupServiceAccount, keyControllerRestart,
			keyBackupSourceRole, keyBackupSourceConfig, keyBackupRestore,
		}, both},
		"Restore": {
			obj{"backup": with(backup, obj{"installFrom": nil})},
			[]resource.Name{keyBackupSourceRole, keyBackupSourceConfig, keyBackupRestore}, both,
		},
		"License":    {obj{"license": nil}, []resource.Name{keyLicenseSecret, keyLicense}, both},
		"Autoscaler": {obj{"providerVerticalPodAutoscaling": off}, autoscaler, both[1:]},
		"Knative":    {obj{"knative": off}, knative, both[:1]},
		"AutoscalerAndKnative": {
			obj{"providerVerticalPodAutoscaling": off, "knative": off},
			slices.Concat(autoscaler, knative, []resource.Name{keyRuntimeConfig}), nil,
		},
	}
	for name, tc := range cases {
		for state, observed := range map[string]observations{"Settled": there, "Silent": there.silent()} {
			t.Run(name+"/"+state, func(t *testing.T) {
				rsp := run(t, nil, options{xr: published(t, with(everything(), tc.changes)), observed: observed})
				var gone []resource.Name
				for key := range there {
					if !isComposed(rsp, key) {
						gone = append(gone, key)
					}
				}
				slices.Sort(gone)
				if diff := cmp.Diff(slices.Sorted(slices.Values(tc.gone)), gone); diff != "" {
					t.Errorf("no longer composed (-want +got):\n%s", diff)
				}
				k8gbIsOff := slices.Contains(tc.gone, keyK8gbRelease)
				if isComposed(rsp, "usage-k8gb-ip-role-release") == k8gbIsOff {
					t.Errorf("Usage of k8gb-ip-role composed: %v", !k8gbIsOff)
				}
				if delegated := status(rsp, "k8gb", "delegationRecord") != nil; delegated == k8gbIsOff {
					t.Errorf("delegation in the status: %v", delegated)
				}
				args, _ := at(rsp, keyUXPRelease, "spec", "forProvider", "values", "upbound", "manager", "args").([]any)
				if diff := cmp.Diff(tc.on, args); diff != "" {
					t.Errorf("args of UXP's controller (-want +got):\n%s", diff)
				}
				var want []any
				for _, arg := range tc.on {
					want = append(want, capabilityOf[arg])
				}
				capabilities, _ := at(rsp, keyRuntimeConfig, "spec", "forProvider", "manifest", "spec", "capabilities").([]any)
				if diff := cmp.Diff(want, capabilities); diff != "" {
					t.Errorf("capabilities in the UpboundRuntimeConfig (-want +got):\n%s", diff)
				}
			})
		}
	}
}

// UXP gets no argument for a feature before the license is in, also when the
// feature is installed already.
func TestFeaturesWaitForTheLicense(t *testing.T) {
	for name, tc := range map[string]struct {
		observed observations
		want     []any
	}{
		"Licensed":   {settled(), []any{"--enable-provider-vpa", "--enable-knative-runtime"}},
		"Unlicensed": {settled().but(keyLicense, obj{}), nil},
	} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed})
			got, _ := at(rsp, keyUXPRelease, "spec", "forProvider", "values", "upbound", "manager", "args").([]any)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("args of UXP's controller (-want +got):\n%s", diff)
			}
		})
	}
}

// The configuration of UXP's packages stays while one of the features is
// wanted, also when none is on.
func TestRuntimeConfigWithoutFeatures(t *testing.T) {
	knativeOnly := with(everything(), obj{"providerVerticalPodAutoscaling": nil})
	autoscalerOnly := with(everything(), obj{"knative": nil})
	there := settled()
	there[keyRuntimeConfig]["spec"] = specs(run(t, knativeOnly, options{observed: settled()}))[keyRuntimeConfig]

	rsp := run(t, autoscalerOnly, options{observed: there.but(keyVPARelease, obj{})})
	want := obj{"apiVersion": "pkg.upbound.io/v1beta1", "kind": "UpboundRuntimeConfig", "metadata": obj{"name": "default"}}
	if diff := cmp.Diff(any(want), at(rsp, keyRuntimeConfig, "spec", "forProvider", "manifest")); diff != "" {
		t.Errorf("manifest (-want +got):\n%s", diff)
	}
}

// Of the resources behind a gate only those that aren't there wait for it, and
// the message names them alone.
func TestGateHoldsBackWhatIsMissing(t *testing.T) {
	const (
		backupRole = "backup-identity reports its principal id and backup-storage-account its id"
		k8gbRole   = "aks reports the principal id of its identity and k8gb-ip its id"
	)
	there := installed(t)
	cases := map[string]struct {
		observed observations
		waiting  resource.Name
		waitsFor string
	}{
		"BackupIdentity":       {there.but(keyUXPRelease, failed), keyBackupIdentity, "uxp-release is deployed"},
		"BackupRestore":        {there.but(keyUXPRelease, failed), keyBackupRestore, restoreWaitsFor},
		"BackupFederation":     {there.but(keyCluster, obj{}), keyBackupFederation, "aks reports its OIDC issuer"},
		"BackupRoleUXPFailed":  {there.but(keyUXPRelease, failed), keyBackupRole, "uxp-release is deployed"},
		"BackupRoleNoIdentity": {there.but(keyBackupIdentity, obj{}), keyBackupRole, backupRole},
		"BackupRoleNoAccount":  {there.but(keyBackupStorageAccount, obj{}), keyBackupRole, backupRole},
		"SourceRoleUXPFailed":  {there.but(keyUXPRelease, failed), keyBackupSourceRole, "uxp-release is deployed"},
		"SourceRoleNoIdentity": {
			withoutPrincipal(there), keyBackupSourceRole, "backup-identity reports its principal id",
		},
		"GatewayClass":      {there.but(keyEnvoyGatewayRelease, failed), keyGatewayClass, "envoy-gateway-release is deployed"},
		"ArgoCDRoute":       {there.but(keyEnvoyGatewayRelease, failed), keyArgoCDRoute, "envoy-gateway-release is deployed"},
		"ArgoCDCertificate": {there.but(keyCertManagerRelease, failed), keyArgoCDCertificate, "certmanager-release is deployed"},
		"ArgoCDApplication": {there.but(keyArgoCDRelease, failed), keyArgoCDApplication, "argocd-release is deployed"},
		"Autoscaler":        {there.but(keyLicense, obj{}), keyVPARelease, "uxp-license is ready"},
		"KnativeServing": {
			there.but(keyCertManagerRelease, failed), keyKnativeServing, "certmanager-release and knative-operator-release are deployed",
		},
		"KnativeServingUnlicensed": {there.but(keyLicense, obj{}), keyKnativeServing, "uxp-license is ready"},
		"K8gb":                     {there.but(keyK8gbIPRole, obj{}), keyK8gbRelease, "k8gb-ip-role is ready"},
		"K8gbRoleNoAddress":        {there.but(keyK8gbIP, obj{}), keyK8gbIPRole, k8gbRole},
		"K8gbRoleNoCluster":        {there.but(keyCluster, obj{}), keyK8gbIPRole, k8gbRole},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed.but(tc.waiting, nil)})
			for key := range there {
				if composed := isComposed(rsp, key); composed != (key != tc.waiting) {
					t.Errorf("%s composed: %v", key, composed)
				}
			}
			want := []string{string(tc.waiting) + ": composed once " + tc.waitsFor}
			if diff := cmp.Diff(want, messages(rsp, fnv1.Severity_SEVERITY_NORMAL)); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// A value that is nowhere to be found is left out. An empty one would be an
// update of what works.
func TestUnknownValuesAreLeftOut(t *testing.T) {
	fields := map[string]struct {
		key  resource.Name
		path []string
	}{
		"Issuer":              {keyBackupFederation, []string{"issuer"}},
		"BackupPrincipal":     {keyBackupRole, []string{"principalId"}},
		"SourcePrincipal":     {keyBackupSourceRole, []string{"principalId"}},
		"BackupScope":         {keyBackupRole, []string{"scope"}},
		"K8gbPrincipal":       {keyK8gbIPRole, []string{"principalId"}},
		"K8gbScope":           {keyK8gbIPRole, []string{"scope"}},
		"ClientIDOfTheBackup": {keyBackupServiceAccount, []string{"manifest", "metadata", "annotations", workloadIdentityClientID}},
		"ClientIDInUXPValues": {keyUXPRelease, []string{"values", "upbound", "manager", "customAnnotations"}},
	}

	// All is there, but nothing is known about it.
	rsp := run(t, everything(), options{observed: settled().silent()})
	for key := range settled() {
		if !isComposed(rsp, key) {
			t.Errorf("%s isn't composed", key)
		}
	}
	complete := run(t, everything(), options{observed: settled()})
	for name, f := range fields {
		path := append([]string{"spec", "forProvider"}, f.path...)
		if at(complete, f.key, path...) == nil {
			t.Errorf("%s: %v isn't there when it is known", name, path)
		}
		if got := at(rsp, f.key, path...); got != nil {
			t.Errorf("%s: %s: want nothing, got %q", name, f.key, got)
		}
	}
	for _, field := range []string{"glueAddresses", "delegationRecord"} {
		if got := status(rsp, "k8gb", field); got != nil {
			t.Errorf("status.controlplane.k8gb.%s: want none, got %v", field, got)
		}
	}
	if got := status(rsp, "backup", "identityClientId"); got != nil {
		t.Errorf("status.controlplane.backup.identityClientId: want none, got %v", got)
	}
	for key, spec := range specs(rsp) {
		bs, err := json.Marshal(spec)
		if err != nil {
			t.Fatal(err)
		}
		// The first ControlPlane in a zone has no peers.
		if s := strings.ReplaceAll(string(bs), `"extGslbClustersGeoTags":""`, ""); strings.Contains(s, `:""`) {
			t.Errorf("%s has an empty value: %s", key, s)
		}
	}
}
