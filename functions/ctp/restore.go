package main

import (
	"fmt"
	"slices"

	"github.com/crossplane/function-sdk-go/resource"
)

// restore brings UXP back from the backup in backup.installFrom, once. A restore
// overwrites what is in the cluster, so a second one would put an old state over
// the current one.
type restore struct{ noValidate }

func (restore) Build(in *input) (built, error) {
	if !in.backup.restores() {
		return built{}, nil
	}
	models := map[resource.Name]any{}
	if in.backup.foreignContainer() {
		models[keyBackupSourceConfig] = backupConfig(in, restoreConfigName(in), in.backup.restoreFrom)
	}

	var needs []string
	for _, key := range restoreNeeds(in) {
		needs = append(needs, string(key))
	}
	waitsFor := fmt.Sprintf("uxp-release is ready with the client id of the backup's identity, %s are ready, the last two for %s, "+
		"and a requested license is installed", enumerate(needs), in.backup.restoreFrom)
	var messages []string
	switch refused := refusedRestore(in); {
	case in.managementMode == modeDeprovision:
		// Nothing is restored on the way out. The Restore stays when its Object goes.
	case refused != nil && !in.restorable:
		models[keyBackupRestore] = objectWithPolicies(in, restorePolicies(in), refused)
		messages = []string{fmt.Sprintf("%s: replaced once %s", keyBackupRestore, waitsFor)}
	default:
		models[keyBackupRestore] = objectWithPolicies(in, restorePolicies(in), map[string]any{
			"apiVersion": backupAPI,
			"kind":       "Restore",
			"metadata":   map[string]any{"name": in.id + "-restore"},
			"spec": map[string]any{
				"configRef":  map[string]any{"name": restoreConfigName(in)},
				"backupName": in.backup.restoreName,
			},
		})
		messages = gate(in, models, in.restorable, waitsFor, keyBackupRestore)
	}
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}

// readRestore reads how far the restore of backup.installFrom is. It comes after
// readLicense, as UXP restores only with a license, and after readStorage, as the
// backup can be in the control plane's own container.
func (in *input) readRestore() {
	if !in.backup.restores() {
		return
	}
	if in.backup.foreignAccount() {
		in.sourceGrant = in.lastingGrant(keyBackupSourceRole, roleGrant{
			principalID: in.backupGrant.principalID,
			scope:       in.backup.restoreAccountID,
		})
		// The role can be for an earlier installFrom. An ID of another account is refused
		// by the XRD.
		if accountOf(in.sourceGrant.scope) != in.backup.restoreFrom.account {
			in.sourceGrant.scope = ""
		}
	}

	// The role and the BackupConfig can be ready for an earlier location, so what
	// counts is what the providers report for them.
	role, grant, config := restoreAccess(in)
	in.restorable = in.licensed && controllerHasIdentity(in) &&
		in.assigned(role).same(grant) && accountOf(grant.scope) == in.backup.restoreFrom.account &&
		in.configured(config) == in.backup.restoreFrom
	for _, key := range restoreNeeds(in) {
		in.restorable = in.restorable && in.ready[key] && in.observedString(key, "metadata.deletionTimestamp") == ""
	}

	// The Object loses the manifest when the Restore is deleted in the cluster. Then
	// its policies tell: they have no Create once there was one. In mode ObserveOnly
	// they never have, and a control plane that was observed is one in use.
	policies := in.observedStrings(keyBackupRestore, "spec.managementPolicies")
	forbidden := len(policies) > 0 && !slices.Contains(policies, "Create") && !slices.Contains(policies, "*")
	in.restored = forbidden || in.observedObject(keyBackupRestore, "status.atProvider.manifest") != nil
}

// restoreSourceUnknown reports whether the restore waits for the user to say where
// the storage account of the backup is.
func (in *input) restoreSourceUnknown() bool {
	return in.backup.foreignAccount() && in.sourceGrant.scope == "" && !in.restored
}

// restoreAccess is what lets UXP's controller read the container to restore from: a
// role, with what it has to grant, and a BackupConfig.
func restoreAccess(in *input) (role resource.Name, grant roleGrant, config resource.Name) {
	role, grant, config = keyBackupRole, in.backupGrant, keyBackupConfig
	if in.backup.foreignAccount() {
		role, grant = keyBackupSourceRole, in.sourceGrant
	}
	if in.backup.foreignContainer() {
		config = keyBackupSourceConfig
	}
	return role, grant, config
}

// restoreNeeds are the resources that have to be ready before the Restore, those of
// restoreAccess last.
func restoreNeeds(in *input) []resource.Name {
	role, _, config := restoreAccess(in)
	return []resource.Name{keyBackupIdentity, keyBackupFederation, keyControllerRestart, role, config}
}

// refusedRestore is the manifest in the Object that earlier versions of the package
// left, or nil. UXP refuses that Restore, because it has no backupName. A valid one
// in its place would be created at once, so the Object keeps this one until UXP's
// controller can read the backup.
func refusedRestore(in *input) map[string]any {
	manifest := in.observedObject(keyBackupRestore, "spec.forProvider.manifest")
	if stringAt(manifest, "spec.backupName") != "" {
		return nil
	}
	return manifest
}

// restorePolicies let the Object create the Restore, but never change it or delete
// it, so that it is still there when the Object is composed again. Once there was
// one, the Object doesn't create another, also not when somebody deletes it in the
// cluster.
func restorePolicies(in *input) []string {
	if in.restored || in.managementMode == modeObserveOnly {
		return []string{"Observe"}
	}
	return []string{"Observe", "Create"}
}

// restoreConfigName is the BackupConfig that the Restore reads from.
func restoreConfigName(in *input) string {
	if in.backup.foreignContainer() {
		return in.id + "-backup-source"
	}
	return backupConfigName(in)
}
