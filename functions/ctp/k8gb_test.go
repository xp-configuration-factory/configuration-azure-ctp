package main

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// The role needs two values that Azure assigns, and one that is there keeps its
// own. For another value it goes. Its Usage would keep it, so it comes and goes with
// it.
func TestK8gbRoleWaitsForItsValues(t *testing.T) {
	granted := obj{
		"principalId": "cluster-principal", "principalType": "ServicePrincipal", "skipServicePrincipalAadCheck": true,
		"roleDefinitionName": "Network Contributor", "scope": resourceGroup,
	}
	noID := obj{"atProvider": obj{"ipAddress": "203.0.113.7"}}
	newPrincipal := obj{"aks": obj{"identityPrincipalId": "new"}}
	newGroup := obj{"atProvider": obj{"id": "/subscriptions/s/resourceGroups/new/providers/x"}}
	first, there := settled().but(keyK8gbIPRole, nil), installed(t)
	cases := map[string]struct {
		observed observations
		want     any
	}{
		"Both":        {first, granted},
		"NoPrincipal": {first.but(keyCluster, obj{}), nil},
		"NoID":        {first.but(keyK8gbIP, noID), nil},
		"NotCreated":  {first.but(keyK8gbIP, nil), nil},

		"InstalledNoPrincipal":   {there.but(keyCluster, obj{}), granted},
		"InstalledNoID":          {there.but(keyK8gbIP, noID), granted},
		"InstalledNeither":       {there.but(keyCluster, obj{}).but(keyK8gbIP, nil), granted},
		"InstalledNewPrincipal":  {there.but(keyCluster, newPrincipal), nil},
		"ThenGoneOnNewPrincipal": {there.but(keyCluster, newPrincipal).but(keyK8gbIPRole, nil), with(granted, obj{"principalId": "new"})},
		"InstalledNewGroup":      {there.but(keyK8gbIP, newGroup), nil},
		"ThenGoneOnNewGroup": {
			there.but(keyK8gbIP, newGroup).but(keyK8gbIPRole, nil), with(granted, obj{"scope": "/subscriptions/s/resourceGroups/new"}),
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed})
			if diff := cmp.Diff(tc.want, at(rsp, keyK8gbIPRole, "spec", "forProvider")); diff != "" {
				t.Errorf("role (-want +got):\n%s", diff)
			}
			if got := at(rsp, "usage-k8gb-ip-role-release", "kind") != nil; got != (tc.want != nil) {
				t.Errorf("Usage composed: want %v, got %v", tc.want != nil, got)
			}
		})
	}
}

// The role has to be for the cluster's identity. A release that is there stays,
// whatever becomes of the role.
func TestK8gbReleaseWaitsForTheRole(t *testing.T) {
	notReady := obj{"conditions": []any{condition("Synced", "True"), condition("Ready", "False")}}
	forAnother := with(settled()[keyK8gbIPRole]["status"].(obj), obj{"atProvider": obj{"principalId": "before", "scope": resourceGroup}})
	cases := map[string]struct {
		observed observations
		want     bool
	}{
		"RoleReady":                   {settled().but(keyK8gbRelease, nil), true},
		"RoleReadyForAnother":         {settled().but(keyK8gbRelease, nil).but(keyK8gbIPRole, forAnother), false},
		"InstalledAndRoleForAnother":  {settled().but(keyK8gbIPRole, forAnother), true},
		"RoleNotReady":                {settled().but(keyK8gbRelease, nil).but(keyK8gbIPRole, notReady), false},
		"NoRole":                      {settled().but(keyK8gbRelease, nil).but(keyK8gbIPRole, nil), false},
		"InstalledAndRoleNotReady":    {settled().but(keyK8gbIPRole, notReady), true},
		"InstallationFailedAndNoRole": {settled().but(keyK8gbRelease, obj{}).but(keyK8gbIPRole, nil), true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := at(run(t, everything(), options{observed: tc.observed}), keyK8gbRelease, "kind") != nil; got != tc.want {
				t.Errorf("composed: want %v, got %v", tc.want, got)
			}
		})
	}
}

// The parent zone must not get an address that CoreDNS doesn't answer on.
func TestK8gbDelegation(t *testing.T) {
	const nameServer = "gslb-ns-azure-westeurope-my-ctp-gslb.example.org"
	delegated := obj{
		"enabled": "yes", "nsName": nameServer, "coreDNSEndpoint": "203.0.113.7", "glueAddresses": []any{"203.0.113.7"},
		"delegationRecord": "gslb.example.org. 30 IN NS " + nameServer + ".\n" + nameServer + ". 30 IN A 203.0.113.7",
	}
	loadBalancer := func(ingress ...any) obj {
		return obj{"atProvider": obj{"manifest": obj{"status": obj{"loadBalancer": obj{"ingress": ingress}}}}}
	}
	cases := map[string]struct {
		observed observations
		want     obj
	}{
		"Answers":       {settled(), delegated},
		"NotDeployed":   {settled().but(keyK8gbRelease, obj{}), with(delegated, obj{"glueAddresses": nil, "delegationRecord": nil})},
		"AnotherIP":     {settled().but(keyK8gbCoreDNS, loadBalancer(obj{"ip": "198.51.100.1"})), obj{"enabled": "yes", "nsName": nameServer, "coreDNSEndpoint": "198.51.100.1"}},
		"Hostname":      {settled().but(keyK8gbCoreDNS, loadBalancer(obj{"hostname": "lb.example.org"})), obj{"enabled": "yes", "nsName": nameServer, "coreDNSEndpoint": "lb.example.org"}},
		"NoIngress":     {settled().but(keyK8gbCoreDNS, loadBalancer()), obj{"enabled": "yes", "nsName": nameServer}},
		"NothingAtAll":  {nil, obj{"enabled": "yes", "nsName": nameServer}},
		"NoReservation": {settled().but(keyK8gbIP, obj{}).but(keyK8gbCoreDNS, obj{}), obj{"enabled": "yes", "nsName": nameServer}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := status(run(t, everything(), options{observed: tc.observed}), "k8gb")
			if diff := cmp.Diff(any(tc.want), got); diff != "" {
				t.Errorf("status (-want +got):\n%s", diff)
			}
		})
	}
}

// Once the parent zone has got the address, it stays until the user switches k8gb
// off or something says that CoreDNS doesn't answer on it any more.
func TestK8gbDelegationStays(t *testing.T) {
	serves := func(ip string) obj {
		return obj{"atProvider": obj{"manifest": obj{"status": obj{"loadBalancer": obj{"ingress": []any{obj{"ip": ip}}}}}}}
	}
	reserved := func(ip string) obj { return obj{"atProvider": obj{"ipAddress": ip}} }
	there := installed(t)
	cases := map[string]struct {
		observed observations
		want     any
	}{
		"AddressSilent":       {there.but(keyK8gbIP, obj{}), "203.0.113.7"},
		"AddressGone":         {there.but(keyK8gbIP, nil), "203.0.113.7"},
		"ReleaseFailed":       {there.but(keyK8gbRelease, failed), "203.0.113.7"},
		"ReleaseGone":         {there.but(keyK8gbRelease, nil), "203.0.113.7"},
		"ServiceSilent":       {there.but(keyK8gbCoreDNS, obj{}), "203.0.113.7"},
		"ServiceGone":         {there.but(keyK8gbCoreDNS, nil), "203.0.113.7"},
		"OnlyTheRelease":      {there.but(keyK8gbIP, obj{}).but(keyK8gbCoreDNS, obj{}), "203.0.113.7"},
		"ServedElsewhere":     {there.but(keyK8gbCoreDNS, serves("198.51.100.1")), nil},
		"ServedElsewhereLost": {there.but(keyK8gbCoreDNS, serves("198.51.100.1")).but(keyK8gbIP, obj{}), nil},
		"AnotherReserved":     {there.but(keyK8gbIP, reserved("198.51.100.1")), nil},
		"AnotherServed": {
			there.but(keyK8gbIP, reserved("198.51.100.1")).but(keyK8gbCoreDNS, serves("198.51.100.1")), "198.51.100.1",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, nil, options{xr: published(t, everything()), observed: tc.observed})
			var glue any
			if tc.want != nil {
				glue = []any{tc.want}
			}
			if diff := cmp.Diff(glue, status(rsp, "k8gb", "glueAddresses")); diff != "" {
				t.Errorf("glueAddresses (-want +got):\n%s", diff)
			}
			record, _ := status(rsp, "k8gb", "delegationRecord").(string)
			if address, _ := tc.want.(string); (record == "") != (address == "") || !strings.HasSuffix(record, address) {
				t.Errorf("delegationRecord: want one with %v, got %q", tc.want, record)
			}
		})
	}
}

func TestK8gbPeers(t *testing.T) {
	peer := func(id string, k8gb obj) obj {
		return controlPlane("other", "xr-"+id, obj{"id": id, "location": "eastus", "k8gb": k8gb})
	}
	zone := obj{"enabled": "yes", "dnsZone": "gslb.example.org"}
	rsp := run(t, everything(), options{observed: settled(), peers: []obj{
		peer("zulu", zone),
		peer("tagged", with(zone, obj{"clusterGeoTag": "eu-one"})),
		peer("alpha", zone),
		peer("alpha", zone),
		peer("mike", zone),
		peer("bravo", zone),
		peer("my-ctp", zone), // the same control plane, whatever its location
		peer("off", with(zone, obj{"enabled": "no"})),
		peer("other-zone", with(zone, obj{"dnsZone": "gslb.example.com"})),
		peer("same-tag", with(zone, obj{"clusterGeoTag": "azure-westeurope-my-ctp"})),
		controlPlane("other", "no-k8gb", obj{"id": "no-k8gb"}),
		controlPlane("other", "no-id", obj{"k8gb": zone}),
		controlPlane("platform", "my-xr", everything()),
	}})
	values := []string{"spec", "forProvider", "values", "k8gb"}
	got := []any{
		at(rsp, keyK8gbRelease, append(values, "clusterGeoTag")...),
		at(rsp, keyK8gbRelease, append(values, "extGslbClustersGeoTags")...),
	}
	want := []any{"azure-westeurope-my-ctp", "azure-eastus-alpha,azure-eastus-bravo,azure-eastus-mike,azure-eastus-zulu,eu-one"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("own geo tag, and those of the peers (-want +got):\n%s", diff)
	}
}

func TestK8gbGeoTagIsTheXRs(t *testing.T) {
	k8gb := with(everything()["k8gb"].(obj), obj{"clusterGeoTag": "eu-one"})
	rsp := run(t, with(everything(), obj{"k8gb": k8gb}), options{observed: settled()})
	if got := at(rsp, keyK8gbRelease, "spec", "forProvider", "values", "k8gb", "clusterGeoTag"); got != "eu-one" {
		t.Errorf("geo tag: want eu-one, got %v", got)
	}
	if got, want := status(rsp, "k8gb", "nsName"), "gslb-ns-eu-one-gslb.example.org"; got != want {
		t.Errorf("name server: want %v, got %v", want, got)
	}
}
