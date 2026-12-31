package main

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"

	"github.com/crossplane/function-sdk-go/resource"
)

const (
	ownAccountLower    = "/subscriptions/s/resourcegroups/my-ctp-rg/providers/microsoft.storage/storageaccounts/myctpbackups"
	sourceAccountLower = "/subscriptions/other/resourcegroups/old-ctp-rg/providers/microsoft.storage/storageaccounts/oldbackups"
)

// nameFrom is the UUID, version 5, in the namespace for URLs.
func nameFrom(unique string) string { return uuid.NewSHA1(uuid.NameSpaceURL, []byte(unique)).String() }

// The IDs in Azure of the backup's identity and of the role assignments when this
// version of the package makes them. A control plane that is there in Azure is found
// by these, so what the names are made from must never change.
var azureIDs = map[resource.Name]string{
	keyBackupIdentity:   identityID,
	keyBackupRole:       ownAccount + "/providers/Microsoft.Authorization/roleAssignments/" + nameFrom(ownAccountLower+"|storage blob data contributor|backup-principal"),
	keyBackupSourceRole: sourceAccount + "/providers/Microsoft.Authorization/roleAssignments/" + nameFrom(sourceAccountLower+"|storage blob data reader|backup-principal"),
	keyK8gbIPRole:       resourceGroup + "/providers/Microsoft.Authorization/roleAssignments/" + nameFrom("/subscriptions/s/resourcegroups/my-ctp-rg|network contributor|cluster-principal"),
}

// identified is with this external name and this ID in the status, each left out when
// empty.
func (o observations) identified(key resource.Name, external, reported string) observations {
	atProvider := with(dig(o[key], "status", "atProvider").(obj), obj{"id": reported})
	if reported == "" {
		delete(atProvider, "id")
	}
	out := o.but(key, with(o[key]["status"].(obj), obj{"atProvider": atProvider}))
	annotations := obj{}
	if external != "" {
		annotations[externalNameAnnotation] = external
	}
	out[key]["metadata"] = with(o[key]["metadata"].(obj), obj{"annotations": annotations})
	return out
}

// The provider finds none of these four by name. So a new management cluster finds
// what an earlier one made only if the function knows the ID, in every mode. One that
// is there keeps the ID that it has, which is another one where an earlier version
// made the role.
func TestAzureIDs(t *testing.T) {
	there := installed(t)
	for key, id := range azureIDs {
		scope := id[:strings.LastIndex(id, "/")+1]
		cases := map[string]struct {
			observed observations
			want     string
		}{
			"First":        {there.but(key, nil), id},
			"Kept":         {there.identified(key, scope+"earlier", ""), scope + "earlier"},
			"KeptReported": {there.identified(key, scope+"earlier", scope+"reported"), scope + "earlier"},
			// The provider has no LateInitialize in mode Deprovision, so it doesn't write the
			// external name.
			"OnlyReported": {there.identified(key, "", scope+"reported"), scope + "reported"},
			"NotYet":       {there.identified(key, "", ""), id},
		}
		for name, tc := range cases {
			for mode := range modePolicies {
				t.Run(string(key)+"/"+name+"/"+mode, func(t *testing.T) {
					rsp := run(t, with(everything(), obj{"managementMode": mode}), options{observed: tc.observed})
					if got := annotation(rsp, key, externalNameAnnotation); got != tc.want {
						t.Errorf("external name:\nwant %v\ngot  %v", tc.want, got)
					}
					if key == keyBackupIdentity {
						return
					}
					// Azure's API gets the name, and the provider makes one up where there is none.
					if got, want := at(rsp, key, "spec", "forProvider", "name"), lastSegment(tc.want); got != want {
						t.Errorf("name: want %v, got %v", want, got)
					}
				})
			}
		}
	}
}

// Azure refuses another principal or scope under a name that it has.
func TestRoleForAnotherHasAnotherID(t *testing.T) {
	forNew := map[resource.Name]string{
		keyBackupRole:       nameFrom(ownAccountLower + "|storage blob data contributor|new"),
		keyBackupSourceRole: nameFrom(sourceAccountLower + "|storage blob data reader|new"),
		keyK8gbIPRole:       nameFrom("/subscriptions/s/resourcegroups/my-ctp-rg|network contributor|new"),
	}
	there := installed(t).
		but(keyBackupIdentity, obj{"atProvider": obj{"principalId": "new"}}).
		but(keyCluster, obj{"aks": obj{"identityPrincipalId": "new"}})
	for key, want := range forNew {
		rsp := run(t, everything(), options{observed: there.but(key, nil)})
		if got := at(rsp, key, "spec", "forProvider", "name"); got != want {
			t.Errorf("%s: want %v, got %v", key, want, got)
		}
	}
	if a, b := roleAssignmentID("r", roleGrant{"p", "/s/a"}), roleAssignmentID("r", roleGrant{"p", "/s/b"}); lastSegment(a) == lastSegment(b) {
		t.Errorf("two scopes have one name: %s and %s", a, b)
	}
}

// A role that Azure never made, for example because the ID of the storage account to
// restore from has a typo, has the external name that the function derived for that
// grant. When the grant is corrected, the name has to follow: under the old one the
// provider would look in the wrong place, and no other management cluster would find
// what it makes.
func TestRoleNeverMadeFollowsItsGrant(t *testing.T) {
	there := installed(t)
	for key, id := range azureIDs {
		if key == keyBackupIdentity {
			continue
		}
		wanted := dig(there[key], "spec", "forProvider").(obj)
		role, scope := wanted["roleDefinitionName"].(string), wanted["scope"].(string)
		typo := strings.Replace(scope, "-rg", "-typo-rg", 1)
		earlier := scope + "/providers/Microsoft.Authorization/roleAssignments/earlier"
		for before, grant := range map[string]roleGrant{
			"Scope":     {principalID: wanted["principalId"].(string), scope: typo},
			"Principal": {principalID: "before", scope: scope},
		} {
			derived := roleAssignmentID(role, grant)
			for name, tc := range map[string]struct{ external, reported, want string }{
				"NeverMade": {derived, "", id},
				// Azure has the first, and the function didn't derive the second.
				"Made":    {derived, derived, derived},
				"Renamed": {earlier, "", earlier},
			} {
				observed := there.but(key, obj{"atProvider": obj{}}).identified(key, tc.external, tc.reported)
				observed[key]["spec"] = obj{"forProvider": with(wanted, obj{
					"name": lastSegment(tc.external), "principalId": grant.principalID, "scope": grant.scope,
				})}
				t.Run(string(key)+"/"+before+"/"+name, func(t *testing.T) {
					rsp := run(t, everything(), options{observed: observed})
					if got := annotation(rsp, key, externalNameAnnotation); got != tc.want {
						t.Errorf("external name:\nwant %v\ngot  %v", tc.want, got)
					}
					if diff := cmp.Diff(with(wanted, obj{"name": lastSegment(tc.want)}), at(rsp, key, "spec", "forProvider")); diff != "" {
						t.Errorf("role (-want +got):\n%s", diff)
					}
				})
			}
		}
	}
}

// Azure doesn't tell the cases of an ID apart, and the XR has the ID of the storage
// account to restore from as the user wrote it.
func TestRoleNameIgnoresCase(t *testing.T) {
	g := roleGrant{principalID: "p", scope: "/subscriptions/s/resourceGroups/a"}
	upper := roleGrant{principalID: "P", scope: strings.ToUpper(g.scope)}
	if a, b := lastSegment(roleAssignmentID("Reader", g)), lastSegment(roleAssignmentID("reader", upper)); a != b || a == "" {
		t.Errorf("want one name, got %q and %q", a, b)
	}
}

// An identity that is there stays without the resource group too, and keeps its
// external name.
func TestIdentityWithoutResourceGroup(t *testing.T) {
	there := installed(t)
	for name, tc := range map[string]struct {
		observed observations
		want     any
	}{
		"Kept":    {there, identityID},
		"Unnamed": {there.identified(keyBackupIdentity, "", ""), nil},
	} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed, noResourceGroup: true})
			if !isComposed(rsp, keyBackupIdentity) {
				t.Error("the identity isn't composed")
			}
			if got := annotation(rsp, keyBackupIdentity, externalNameAnnotation); got != tc.want {
				t.Errorf("external name: want %v, got %v", tc.want, got)
			}
		})
	}
}
