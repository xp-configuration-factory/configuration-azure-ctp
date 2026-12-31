package main

import (
	"fmt"
	"strings"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/errors"

	azurev1alpha1 "dev.upbound.io/models/io/upbound/platform/azure/v1alpha1"
)

// statusOf is the XR's status by field path. status.controlplane.license is
// read by licenseHolder on the other ControlPlanes, and status.controlplane.k8gb
// by whoever delegates the zone.
func statusOf(in *input) (map[string]any, error) {
	status := azurev1alpha1.ControlPlaneStatusControlplane{
		Uxp:        &azurev1alpha1.ControlPlaneStatusControlplaneUxp{Version: ptr.To(in.uxpVersion), Ready: ptr.To(in.deployed[keyUXPRelease])},
		Backup:     backupStatus(in),
		Resources:  resourcesStatus(in),
		Nodes:      &azurev1alpha1.ControlPlaneStatusControlplaneNodes{VMSize: ptr.To(ptr.Deref(in.vmSize, ""))},
		K8Gb:       k8gbStatus(in),
		Conditions: conditions(in),
	}
	if in.created != "" {
		status.Created = ptr.To(in.created)
	}
	if in.clusterName != "" {
		status.ClusterName = ptr.To(in.clusterName)
	}
	if in.runningVMSize != "" {
		status.Nodes.CurrentVMSize = ptr.To(in.runningVMSize)
	}
	if l := in.installedLicense; l != nil {
		status.License = &azurev1alpha1.ControlPlaneStatusControlplaneLicense{
			SecretRef: &azurev1alpha1.ControlPlaneStatusControlplaneLicenseSecretRef{Name: ptr.To(l.name), Namespace: ptr.To(l.namespace)},
		}
	}
	if in.vpa.mentioned {
		status.ProviderVerticalPodAutoscaling = &azurev1alpha1.ControlPlaneStatusControlplaneProviderVerticalPodAutoscaling{
			Enabled: ptr.To(yesOrNo(in.vpa.enabled)),
		}
	}
	if in.knative.mentioned {
		status.Knative = &azurev1alpha1.ControlPlaneStatusControlplaneKnative{Enabled: ptr.To(yesOrNo(in.knative.enabled))}
	}

	var fields map[string]any
	if err := convertViaJSON(&fields, status); err != nil {
		return nil, errors.Wrap(err, "cannot convert status")
	}
	out := map[string]any{}
	for name, value := range fields {
		out["status.controlplane."+name] = value
	}
	return out, nil
}

func backupStatus(in *input) *azurev1alpha1.ControlPlaneStatusControlplaneBackup {
	if !in.backup.enabled {
		return nil
	}
	s := &azurev1alpha1.ControlPlaneStatusControlplaneBackup{Enabled: ptr.To("yes")}
	if in.backup.location.named() {
		s.ContainerRef = ptr.To(in.backup.location.String())
	}
	if in.backupClientID != "" {
		s.IdentityClientID = ptr.To(in.backupClientID)
	}
	// The BackupSchedule calls it lastBackup.
	if last := in.observedString(keyBackupSchedule, "status.atProvider.manifest.status.lastBackup"); last != "" {
		s.LastBackupTime = ptr.To(last)
	}
	return s
}

// resourcesStatus counts everything that is composed, the Usages included.
func resourcesStatus(in *input) *azurev1alpha1.ControlPlaneStatusControlplaneResources {
	var synced, ready, both int
	for name, o := range in.observed {
		isSynced := hasTrueCondition(o.Resource.Object, "status.conditions", "Synced")
		if isSynced {
			synced++
		}
		if in.ready[name] {
			ready++
		}
		if isSynced && in.ready[name] {
			both++
		}
	}
	return &azurev1alpha1.ControlPlaneStatusControlplaneResources{
		Total: ptr.To(len(in.observed)), Synced: &synced, Ready: &ready, SyncedAndReady: &both,
	}
}

func k8gbStatus(in *input) *azurev1alpha1.ControlPlaneStatusControlplaneK8Gb {
	if !in.k8gb.mentioned {
		return nil
	}
	s := &azurev1alpha1.ControlPlaneStatusControlplaneK8Gb{Enabled: ptr.To(yesOrNo(in.k8gb.enabled))}
	if !in.k8gb.enabled {
		return s
	}
	// The name server's name as k8gb itself builds it: the geo tag before the
	// zone, relative to its parent and with dashes for dots.
	zone := strings.ReplaceAll(strings.TrimSuffix(in.k8gb.dnsZone, "."+in.k8gb.parentZone), ".", "-")
	nameServer := fmt.Sprintf("gslb-ns-%s-%s.%s", in.k8gb.geoTag, zone, in.k8gb.parentZone)
	s.NsName = ptr.To(nameServer)
	if in.coreDNSEndpoint != "" {
		s.CoreDNSEndpoint = ptr.To(in.coreDNSEndpoint)
	}
	if in.k8gbGlueAddress != "" {
		s.GlueAddresses = &[]string{in.k8gbGlueAddress}
		s.DelegationRecord = ptr.To(fmt.Sprintf("%s. 30 IN NS %s.\n%s. 30 IN A %s", in.k8gb.dnsZone, nameServer, nameServer, in.k8gbGlueAddress))
	}
	return s
}

// conditions are the function's own, for people to read. Crossplane has its own
// condition Ready at status.conditions.
func conditions(in *input) *[]azurev1alpha1.ControlPlaneStatusControlplaneConditionsItem {
	resources := resourcesStatus(in)
	var out []azurev1alpha1.ControlPlaneStatusControlplaneConditionsItem
	add := func(conditionType, status, reason, message string) {
		out = append(out, azurev1alpha1.ControlPlaneStatusControlplaneConditionsItem{
			Type: &conditionType, Status: &status, Reason: &reason, Message: &message,
		})
	}

	if total, ready := *resources.Total, *resources.SyncedAndReady; total > 0 && ready == total {
		add("Ready", "True", "Available", "Control plane is ready")
	} else {
		add("Ready", "False", "Creating", fmt.Sprintf("Waiting for resources: %d/%d ready", ready, total))
	}
	if running, wanted := in.runningVMSize, ptr.Deref(in.vmSize, ""); running != "" && running != wanted {
		add("NodePoolVmSizeImmutable", "True", "ImmutableField", fmt.Sprintf(
			"AKS default node pool vmSize is immutable. Current: %s, Desired: %s. To change VM size, provision a new "+
				"ControlPlane with backup.installFrom pointing to this control plane's backup.", running, wanted))
	}
	if in.licenseHolder != "" {
		add("LicenseConflict", "True", "DuplicateSecret", fmt.Sprintf(
			"License secret is already claimed by ControlPlane '%s'. Each ControlPlane must use a unique license secret.", in.licenseHolder))
	}
	if in.backup.enabled && !in.backup.located {
		message := "Backup is on, but spec.parameters.backup.location is missing or isn't <storage account>/<container>"
		if there := in.backup.location; there.named() {
			message += fmt.Sprintf(". What is composed of the backup stays and uses %s, but a part that is missing isn't composed. "+
				"Set the location to %s to keep this storage.", there, there)
		} else {
			message += ", so nothing is backed up. Set it to the storage account and the container for the backups."
		}
		add("BackupLocationMissing", "True", "MissingField", message)
	}
	if refused := in.backup.refused; in.backup.enabled && refused != (blobContainer{}) {
		add("BackupLocationImmutable", "True", "ImmutableField", fmt.Sprintf(
			"The storage of a control plane's backups can't be moved. They still go to %s, not to %s. "+
				"Set spec.parameters.backup.location back to %s.", in.backup.location, refused, in.backup.location))
	}
	if in.restoreSourceUnknown() {
		account := in.backup.restoreFrom.account
		add("RestoreSourceUnknown", "True", "MissingField", fmt.Sprintf(
			"The backup to restore is in the storage account %s, which isn't this control plane's own, so UXP needs access to it. "+
				"Set backup.installFrom.storageAccountId to its resource ID, which 'az storage account show --name %s --query id' prints. "+
				"Until then nothing is restored.", account, account))
	}
	return &out
}
