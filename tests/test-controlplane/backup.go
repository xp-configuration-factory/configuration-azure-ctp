package main

import "strings"

func backupCases() []testCase {
	backup := obj{"backup": obj{"enabled": "yes", "location": "mybackup001/uxp-backups"}}
	cluster := observed("aks", aks, obj{"aks": obj{"oidcUrl": "https://issuer.example.org"}})
	identity := func(status obj) obj {
		return observed("backup-identity", backupIdentity, status)
	}
	// The chart hands customAnnotations on to the ServiceAccount and to the pods of UXP's controller.
	withID := func(id string) obj {
		return uxpValues(obj{"metering": uxpMetering, "customAnnotations": identityAnnotation(id)})
	}
	releasedWith := func(id string) obj { return merge(deployedRelease("uxp"), obj{"spec": withID(id)}) }
	return []testCase{
		// No schedule, no installFrom, and the storage account is where the cluster is. UXP runs and the cluster has its
		// issuer, but Azure hasn't reported the identity or the account yet.
		{
			name:  "backup-alone",
			xr:    xr(backup),
			extra: list{networkGroup},
			observed: list{
				cluster,
				deployedRelease("uxp"),
			},
			expected: list{
				withStatus(composesBackup(), obj{"backup": exact(obj{"enabled": "yes", "containerRef": "mybackup001/uxp-backups"})}),
				identifiedAs(expect(backupIdentity, obj{}), identityID),
				expect(ref{accountType, "mybackup001"}, forProvider(obj{"location": "eastus"})),
				expect(object("backup-sa"), manifest(obj{"metadata": obj{"annotations": exact(obj{})}})),
				expect(uxp, exactValues(uxpValues(obj{"metering": uxpMetering}))),
			},
		},

		// The XRD doesn't ask for a location. Without one nothing is composed that needs the storage, also not once UXP
		// runs and the identity is there, and a condition says what is missing. The rest of the backup is there.
		{
			name: "backup-without-location",
			xr:   xr(obj{"backup": obj{"enabled": "yes", "schedule": "@daily"}}),
			observed: list{
				cluster,
				deployedRelease("uxp"),
				identity(reported(obj{"clientId": "client-1", "principalId": "principal-1"})),
			},
			expected: list{withStatus(
				composes(
					smallest,
					[]ref{backupIdentity, {federationType, "test-cp-backup-federation"}},
					objects("backup-rbac", "backup-rbac-binding", "backup-sa", "controller-restart"),
				),
				obj{
					"backup": exact(obj{"enabled": "yes", "identityClientId": "client-1"}),
					"conditions": list{
						obj{"type": "Ready"},
						locationMissing("Backup is on, but spec.parameters.backup.location is missing or isn't " +
							"<storage account>/<container>, so nothing is backed up. Set it to the storage account and the " +
							"container for the backups."),
					},
				},
			)},
		},

		// The storage account is there, and the container. The XR names another container in the same storage account.
		// UXP goes on with the one in use, and a condition says so.
		{
			name: "backup-container-changed",
			xr:   xr(set(backup, "backup.location", "mybackup001/uxp-other")),
			observed: list{
				observed("backup-storage-account", ref{accountType, "mybackup001"}, reported(obj{"id": accountID("mybackup001")})),
				observed("backup-container", container, containerIn("mybackup001", "uxp-backups")),
			},
			expected: list{
				identifiedAs(expect(container, forProvider(obj{"storageAccountNameRef": exact(obj{"name": "mybackup001"})})), "uxp-backups"),
				configuredStorage("mybackup001", "uxp-backups"),
				withStatus(expect(ref{controlPlaneType, "test-xr"}, obj{}), obj{
					"backup":     exact(obj{"enabled": "yes", "containerRef": "mybackup001/uxp-backups"}),
					"conditions": list{waiting(0, 2), locationImmutable("mybackup001/uxp-backups", "mybackup001/uxp-other")},
				}),
			},
		},

		// The location was changed with an earlier version of the package, which renamed the Account, and is now back. The
		// Account is for the new storage account. The container never left the one before, so UXP uses that, has access to
		// it, and no condition says otherwise.
		{
			name:     "backup-location-put-back",
			xr:       xr(backup),
			observed: movedAccount(cluster, deployedRelease("uxp"), identity(reported(obj{"principalId": "principal-1"}))),
			expected: list{
				identifiedAs(expect(ref{accountType, "mybackup001"}, obj{}), "mybackup001"),
				identifiedAs(expect(container, forProvider(obj{"storageAccountNameRef": exact(obj{"name": "mybackup001"})})), "uxp-backups"),
				configuredStorage("mybackup001", "uxp-backups"),
				expect(ownRole, forProvider(obj{"scope": accountID("mybackup001")})),
				withStatus(composesBackup(ownRole), obj{
					"backup":     exact(obj{"enabled": "yes", "containerRef": "mybackup001/uxp-backups"}),
					"conditions": list{obj{"type": "Ready"}},
				}),
			},
		},

		// The same, and the location is still the new one. A condition names the storage that has the backups.
		{
			name:     "backup-location-not-put-back",
			xr:       xr(set(backup, "backup.location", "mybackup002/uxp-backups")),
			observed: movedAccount(cluster, deployedRelease("uxp"), identity(reported(obj{"principalId": "principal-1"}))),
			expected: list{
				identifiedAs(expect(ref{accountType, "mybackup001"}, obj{}), "mybackup001"),
				identifiedAs(expect(container, obj{}), "uxp-backups"),
				configuredStorage("mybackup001", "uxp-backups"),
				expect(ownRole, forProvider(obj{"scope": accountID("mybackup001")})),
				withStatus(composesBackup(ownRole), obj{
					"backup": exact(obj{"enabled": "yes", "containerRef": "mybackup001/uxp-backups"}),
					"conditions": list{
						obj{"type": "Ready"},
						locationImmutable("mybackup001/uxp-backups", "mybackup002/uxp-backups"),
					},
				}),
			},
		},

		// Azure hasn't created the storage account, for one because somebody else has its name, so none is in use and the
		// XR's new location counts. The Account keeps its metadata.name, and what refers to it has to use that one.
		{
			name: "backup-location-corrected",
			xr:   xr(set(backup, "backup.location", "mybackup002/uxp-other")),
			observed: list{
				observed("backup-storage-account", ref{accountType, "mybackup001"}, conditions(notReady, notSynced)),
				merge(observed("backup-container", container, conditions(notReady, notSynced)), obj{
					"spec": forProvider(obj{"storageAccountName": "mybackup001"}),
				}),
			},
			expected: list{
				identifiedAs(expect(ref{accountType, "mybackup001"}, obj{}), "mybackup002"),
				identifiedAs(expect(container, forProvider(obj{
					"storageAccountNameRef": exact(obj{"name": "mybackup001", "policy": obj{"resolve": "Always"}}),
				})), "uxp-other"),
				configuredStorage("mybackup002", "uxp-other"),
				expect(ref{usageType, "test-cp-usage-backup-storage-network"}, obj{"by": obj{"resourceRef": obj{"name": "mybackup001"}}}),
				expect(ref{usageType, "test-cp-usage-backup-container-storage"}, obj{"of": obj{"resourceRef": obj{"name": "mybackup001"}}}),
				withStatus(expect(ref{controlPlaneType, "test-xr"}, obj{}), obj{
					"backup":     exact(obj{"enabled": "yes", "containerRef": "mybackup002/uxp-other"}),
					"conditions": list{waiting(0, 2)},
				}),
			},
		},

		// UXP's own Backup, BackupSchedule and Restore objects can run again in the control plane that is restored
		// from a backup that has them.
		{
			name: "with-schedule",
			xr:   xr(obj{"backup": merge(backup["backup"].(obj), obj{"schedule": "@daily"})}),
			expected: list{
				expect(object("backup-schedule"), manifest(exact(obj{
					"apiVersion": "admin.uxp.upbound.io/v1beta1",
					"kind":       "BackupSchedule",
					"metadata":   obj{"name": "test-cp-schedule"},
					"spec": obj{
						"schedule":  "@daily",
						"configRef": obj{"name": "test-cp-backup"},
						"excludedResources": list{
							"backups.admin.uxp.upbound.io",
							"backupschedules.admin.uxp.upbound.io",
							"restores.admin.uxp.upbound.io",
						},
					},
				}).(obj))),
			},
		},

		// Azure has reported the identity: one upgrade gives its client id to the service account and replaces the pod.
		{
			name: "backup-identity-reported",
			xr:   xr(backup),
			observed: list{
				cluster,
				deployedRelease("uxp"),
				identity(obj{"atProvider": obj{"clientId": "client-1"}}),
			},
			expected: list{
				expect(uxp, exactValues(withID("client-1"))),
				expect(object("backup-sa"), manifest(obj{"metadata": obj{"annotations": identityAnnotation("client-1")}})),
			},
		},

		// The identity reports nothing for a while. The release keeps the id: without it the chart would restart UXP's
		// controller, and again once the id is back. Nothing but the release has it here.
		{
			name:     "backup-identity-lost",
			xr:       xr(backup),
			observed: list{cluster, releasedWith("client-1"), identity(conditions(isReady, isSynced))},
			expected: list{expect(uxp, exactValues(withID("client-1")))},
		},

		// The identity was made anew. The service account gets the new id first: an upgrade would fail on the old one there.
		{
			name: "backup-identity-replaced",
			xr:   xr(backup),
			observed: list{
				cluster,
				releasedWith("client-1"),
				identity(obj{"atProvider": obj{"clientId": "client-2"}}),
				observed("backup-sa", object("backup-sa"), obj{"atProvider": obj{"manifest": obj{
					"metadata": obj{"annotations": identityAnnotation("client-1")},
				}}}),
			},
			expected: list{
				expect(uxp, exactValues(withID("client-1"))),
				expect(object("backup-sa"), manifest(obj{"metadata": obj{"annotations": identityAnnotation("client-2")}})),
			},
		},

		// The identity was made anew, so it has another principal. The role is still for the one before, and Azure can't
		// change it, so it goes. Once it is gone, one for the new principal is composed.
		{
			name:     "backup-role-for-replaced-identity",
			xr:       xr(backup),
			observed: withAccess(map[string]obj{"backup-identity": replacedIdentity}),
			expected: list{composesBackup()},
		},
		{
			name:     "backup-role-gone",
			xr:       xr(backup),
			observed: withAccess(map[string]obj{"backup-identity": replacedIdentity, "backup-role": nil}),
			expected: list{
				identifiedAs(expect(ownRole, forProvider(exact(obj{
					"name":               roleName(accountID("mybackup001"), "Storage Blob Data Contributor", "principal-2"),
					"principalId":        "principal-2",
					"roleDefinitionName": "Storage Blob Data Contributor",
					"scope":              accountID("mybackup001"),
				}).(obj))), roleID(accountID("mybackup001"), roleName(accountID("mybackup001"), "Storage Blob Data Contributor", "principal-2"))),
				composesBackup(ownRole),
			},
		},

		// A new management cluster is to adopt what an earlier one made. The provider finds the identity and the roles by
		// their IDs in Azure only, so these have to be the external names: first that of the identity, and once that reports
		// its principal those of the roles, whose names are in the spec too.
		{
			name:     "backup-provision-again",
			xr:       xr(merge(installFrom(otherAccount), obj{"managementMode": "Provision"})),
			extra:    list{networkGroup},
			observed: withAccess(map[string]obj{"backup-identity": nil, "backup-role": nil, "backup-source-role": nil}),
			expected: list{
				identifiedAs(expect(backupIdentity, obj{"managementPolicies": policies[provision]}), identityID),
				composesBackup(object("backup-source-config")),
			},
		},
		{
			name:     "backup-provision-again-roles",
			xr:       xr(merge(installFrom(otherAccount), obj{"managementMode": "Provision"})),
			observed: withAccess(map[string]obj{"backup-role": nil, "backup-source-role": nil}),
			expected: list{
				identifiedAs(expect(ownRole, forProvider(obj{"name": roleName(accountID("mybackup001"), "Storage Blob Data Contributor", "principal-1")})),
					roleID(accountID("mybackup001"), roleName(accountID("mybackup001"), "Storage Blob Data Contributor", "principal-1"))),
				identifiedAs(expect(sourceRole, forProvider(obj{"name": roleName(sourceAccountID, "Storage Blob Data Reader", "principal-1")})),
					roleID(sourceAccountID, roleName(sourceAccountID, "Storage Blob Data Reader", "principal-1"))),
				composesBackup(object("backup-source-config"), sourceRole, ownRole),
			},
		},

		// The provider made up the names of the roles that an earlier version of the package composed. They keep them:
		// under another one Azure would refuse the same role.
		{
			name:     "backup-external-names-kept",
			xr:       xr(installFrom(otherAccount)),
			extra:    list{networkGroup},
			observed: identified(withAccess(nil), earlierIDs),
			expected: list{
				identifiedAs(expect(backupIdentity, obj{}), earlierIDs["backup-identity"]),
				identifiedAs(expect(ownRole, forProvider(obj{"name": "earlier-1"})), earlierIDs["backup-role"]),
				identifiedAs(expect(sourceRole, forProvider(obj{"name": "earlier-2"})), earlierIDs["backup-source-role"]),
			},
		},

		// storageAccountId had a typo, so Azure never made the role. Corrected, the role gets the ID of the right one.
		{
			name: "install-from-corrected",
			xr:   xr(installFrom(otherAccount)),
			observed: withAccess(map[string]obj{"backup-source-role": merge(
				identifiedAs(observed("backup-source-role", sourceRole, nil),
					roleID(mistypedAccountID, roleName(mistypedAccountID, "Storage Blob Data Reader", "principal-1"))),
				obj{
					"spec":   forProvider(obj{"principalId": "principal-1", "scope": mistypedAccountID}),
					"status": conditions(notReady, notSynced),
				},
			)}),
			expected: list{
				identifiedAs(expect(sourceRole, forProvider(obj{
					"name":  roleName(sourceAccountID, "Storage Blob Data Reader", "principal-1"),
					"scope": sourceAccountID,
				})), roleID(sourceAccountID, roleName(sourceAccountID, "Storage Blob Data Reader", "principal-1"))),
				composesBackup(object("backup-source-config"), sourceRole, ownRole),
			},
		},

		// The backup of another control plane. Its container gets a BackupConfig of its own, and UXP may only read its
		// storage account. The Restore waits until UXP can.
		{
			name: "with-install-from",
			xr:   xr(installFrom(otherAccount)),
			observed: list{
				cluster,
				deployedRelease("uxp"),
				identity(reported(obj{"clientId": "client-1", "principalId": "principal-1"})),
			},
			expected: list{
				expect(object("backup-source-config"), manifest(exact(sourceConfig("oldbackup001", "uxp-old")).(obj))),
				expect(sourceRole, forProvider(exact(obj{
					"name":               roleName(sourceAccountID, "Storage Blob Data Reader", "principal-1"),
					"principalId":        "principal-1",
					"roleDefinitionName": "Storage Blob Data Reader",
					"scope":              sourceAccountID,
				}).(obj))),
				composesBackup(object("backup-source-config"), sourceRole),
			},
		},

		// UXP can read it. Nothing updates the Restore or deletes it with its Object.
		{
			name:     "install-from-restores",
			xr:       xr(installFrom(otherAccount)),
			observed: withAccess(nil),
			expected: list{
				expect(restoreObject, merge(
					obj{"managementPolicies": list{"Observe", "Create"}},
					manifest(exact(restoreOf("test-cp-backup-source", "old-cp-backup-002")).(obj)),
				)),
				composesBackup(object("backup-source-config"), sourceRole, ownRole, restoreObject),
			},
		},

		// The backup is in the control plane's own container, which UXP can read already.
		{
			name:     "install-from-own-container",
			xr:       xr(installFrom(obj{"location": "mybackup001/uxp-backups", "name": "lost-cp-backup-007"})),
			observed: withAccess(nil),
			expected: list{
				expect(restoreObject, manifest(exact(restoreOf("test-cp-backup", "lost-cp-backup-007")).(obj))),
				composesBackup(ownRole, restoreObject),
			},
		},

		// Another container in the control plane's own storage account: the role is for the whole account.
		{
			name: "install-from-own-account",
			xr:   xr(installFrom(obj{"location": "mybackup001/uxp-other", "name": "old-cp-backup-002"})),
			observed: withAccess(map[string]obj{
				"backup-source-config": {"status": merge(configFor("mybackup001", "uxp-other"), conditions(isReady))},
			}),
			expected: list{
				expect(object("backup-source-config"), manifest(exact(sourceConfig("mybackup001", "uxp-other")).(obj))),
				expect(restoreObject, manifest(exact(restoreOf("test-cp-backup-source", "old-cp-backup-002")).(obj))),
				composesBackup(object("backup-source-config"), ownRole, restoreObject),
			},
		},

		// Nothing says where the other storage account is, so UXP can't get access to it. That is reported, and nothing is
		// restored.
		{
			name:     "install-from-without-account-id",
			xr:       xr(installFrom(less(otherAccount, "storageAccountId"))),
			observed: withAccess(map[string]obj{"backup-source-role": nil}),
			expected: list{withStatus(composesBackup(object("backup-source-config"), ownRole), obj{"conditions": list{
				obj{"type": "Ready"},
				obj{
					"type":   "RestoreSourceUnknown",
					"status": "True",
					"reason": "MissingField",
					"message": "The backup to restore is in the storage account oldbackup001, which isn't this control plane's own, " +
						"so UXP needs access to it. Set backup.installFrom.storageAccountId to its resource ID, which " +
						"'az storage account show --name oldbackup001 --query id' prints. Until then nothing is restored.",
				},
			}})},
		},

		// UXP's release has the client id, but is still ready from before: its upgrade runs, and the controller can't log
		// in yet.
		{
			name: "install-from-uxp-upgrades",
			xr:   xr(installFrom(otherAccount)),
			observed: withAccess(map[string]obj{
				"uxp-release": {"status": merge(deployed, conditions(merge(isReady, obj{"observedGeneration": 1})))},
			}),
			expected: list{composesBackup(object("backup-source-config"), sourceRole, ownRole)},
		},

		// The BackupConfig in the cluster is still for the container before.
		{
			name: "install-from-config-for-other",
			xr:   xr(installFrom(otherAccount)),
			observed: withAccess(map[string]obj{
				"backup-source-config": {"status": merge(configFor("before001", "uxp-old"), conditions(isReady))},
			}),
			expected: list{composesBackup(object("backup-source-config"), sourceRole, ownRole)},
		},

		// The role is for the storage account before, whatever its spec says. Azure can't change it, so it goes, and once it
		// is gone one for the right account is composed, as in install-from-role-gone.
		{
			name: "install-from-changed",
			xr:   xr(installFrom(otherAccount)),
			observed: withAccess(map[string]obj{
				"backup-source-role": {
					"spec":   forProvider(obj{"principalId": "principal-1", "scope": sourceAccountID}),
					"status": merge(roleOn("principal-1", accountID("before001")), conditions(isReady)),
				},
			}),
			expected: list{composesBackup(object("backup-source-config"), ownRole)},
		},
		{
			name:     "install-from-role-gone",
			xr:       xr(installFrom(otherAccount)),
			observed: withAccess(map[string]obj{"backup-source-role": nil}),
			expected: list{
				expect(sourceRole, forProvider(obj{"scope": sourceAccountID})),
				composesBackup(object("backup-source-config"), sourceRole, ownRole),
			},
		},

		// Restored. From here on the Object only watches, also when UXP's release fails for a while.
		{
			name: "install-from-restored",
			xr:   xr(installFrom(otherAccount)),
			observed: list{
				observed("uxp-release", uxp, obj{"atProvider": obj{"state": "failed"}}),
				merge(observed("backup-restore", restoreObject, inTheCluster(obj{"phase": "Completed"})), obj{
					"spec": merge(obj{"managementPolicies": list{"Observe", "Create"}},
						manifest(restoreOf("test-cp-backup-source", "old-cp-backup-002"))),
				}),
			},
			expected: list{expect(restoreObject, obj{"managementPolicies": list{"Observe"}})},
		},

		// Someone deleted the finished Restore in the cluster. Another one would put the old state back.
		{
			name: "install-from-restore-deleted",
			xr:   xr(installFrom(otherAccount)),
			observed: append(withAccess(nil), merge(observed("backup-restore", restoreObject, obj{}), obj{
				"spec": obj{"managementPolicies": list{"Observe"}},
			})),
			expected: list{expect(restoreObject, obj{"managementPolicies": list{"Observe"}})},
		},

		// An earlier version left the Object of a Restore that UXP refuses. It keeps that until UXP can read the backup.
		{
			name:     "install-from-upgraded-waits",
			xr:       xr(installFrom(otherAccount)),
			observed: append(withAccess(map[string]obj{"backup-source-role": nil}), refusedRestore),
			expected: list{expect(restoreObject, manifest(obj{"spec": exact(refusedSpec)}))},
		},
		{
			name:     "install-from-upgraded-restores",
			xr:       xr(installFrom(otherAccount)),
			observed: append(withAccess(nil), refusedRestore),
			expected: list{expect(restoreObject, merge(
				obj{"managementPolicies": list{"Observe", "Create"}},
				manifest(exact(restoreOf("test-cp-backup-source", "old-cp-backup-002")).(obj)),
			))},
		},
	}
}

// locationMissing is the condition of an XR whose backup is on without a usable location.
func locationMissing(message string) obj {
	return obj{"type": "BackupLocationMissing", "status": "True", "reason": "MissingField", "message": message}
}

// locationImmutable is the condition of an XR whose backup.location isn't the storage in use.
func locationImmutable(inUse, refused string) obj {
	return obj{
		"type":   "BackupLocationImmutable",
		"status": "True",
		"reason": "ImmutableField",
		"message": "The storage of a control plane's backups can't be moved. They still go to " + inUse + ", not to " + refused +
			". Set spec.parameters.backup.location back to " + inUse + ".",
	}
}

// movedAccount is more and a backup whose Account reports another storage account than its Container.
func movedAccount(more ...any) list {
	return append(more,
		observed("backup-storage-account", ref{accountType, "mybackup001"}, reported(obj{"id": accountID("mybackup002")})),
		observed("backup-container", container, containerIn("mybackup001", "uxp-backups")),
	)
}

// configuredStorage expects UXP's BackupConfig to name this container.
func configuredStorage(account, container string) obj {
	return expect(object("backup-config"), manifest(obj{"spec": obj{"objectStorage": obj{
		"bucket": container, "config": exact(obj{"storage_account": account}),
	}}}))
}

// installFrom is the backup of the control plane test-cp, which restores from another one.
func installFrom(from obj) obj {
	return obj{"backup": obj{"enabled": "yes", "location": "mybackup001/uxp-backups", "installFrom": from}}
}

func accountID(name string) string {
	return "/subscriptions/other-subscription-id/resourceGroups/old-cp-rg/providers/Microsoft.Storage/storageAccounts/" + name
}

var (
	sourceAccountID = accountID("oldbackup001")
	// mistypedAccountID is sourceAccountID with another resource group.
	mistypedAccountID = strings.Replace(sourceAccountID, "/old-cp-rg/", "/typo-rg/", 1)
	otherAccount      = obj{"location": "oldbackup001/uxp-old", "storageAccountId": sourceAccountID, "name": "old-cp-backup-002"}

	backupIdentity = ref{identityType, "test-cp-backup-identity"}
	identityID     = "/subscriptions/x/resourceGroups/test-cp-rg/providers/Microsoft.ManagedIdentity/userAssignedIdentities/test-cp-backup-identity"
	// earlierIDs are external names that this version wouldn't give, by composition resource name.
	earlierIDs = map[string]string{
		"backup-identity":    "/subscriptions/x/resourceGroups/earlier-rg/providers/Microsoft.ManagedIdentity/userAssignedIdentities/earlier",
		"backup-role":        roleID(accountID("mybackup001"), "earlier-1"),
		"backup-source-role": roleID(sourceAccountID, "earlier-2"),
	}

	ownRole    = ref{roleAssignmentType, "test-cp-backup-role"}
	sourceRole = ref{roleAssignmentType, "test-cp-backup-source-role"}
	// replacedIdentity is the backup's identity in withAccess, made anew.
	replacedIdentity = obj{"status": merge(reported(obj{"clientId": "client-2", "principalId": "principal-2"}), conditions(isReady, isSynced))}

	restoreObject = object("backup-restore")
	container     = ref{containerType, "test-cp-backup-container"}

	refusedSpec = obj{
		"backupRef": obj{"name": "old-cp-backup-002"},
		"backupLocation": obj{
			"provider":    "Azure",
			"bucket":      "uxp-old",
			"credentials": obj{"source": "InjectedIdentity"},
			"config":      obj{"endpoint": "oldbackup001.blob.core.windows.net"},
		},
	}
	refusedRestore = merge(observed("backup-restore", restoreObject, conditions(notReady, notSynced)), obj{
		"spec": merge(obj{"managementPolicies": list{"*"}}, manifest(obj{
			"apiVersion": "admin.uxp.upbound.io/v1beta1",
			"kind":       "Restore",
			"metadata":   obj{"name": "test-cp-restore"},
			"spec":       refusedSpec,
		})),
	})
)

func sourceConfig(account, container string) obj {
	return obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "BackupConfig",
		"metadata":   obj{"name": "test-cp-backup-source"},
		"spec": obj{"objectStorage": obj{
			"provider":    "Azure",
			"bucket":      container,
			"credentials": obj{"source": "InjectedIdentity"},
			"config":      obj{"storage_account": account},
		}},
	}
}

// reported is the status of a managed resource whose provider reports these fields.
func reported(fields obj) obj { return obj{"atProvider": fields} }

func restoreOf(config, backup string) obj {
	return obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "Restore",
		"metadata":   obj{"name": "test-cp-restore"},
		"spec":       obj{"configRef": obj{"name": config}, "backupName": backup},
	}
}

// withAccess is a control plane whose UXP can read its own container and the one to restore from, with these fields of
// some of the resources instead; nil removes one. The XR decides which of these are composed.
func withAccess(changes map[string]obj) list {
	ready := func(status obj) obj { return merge(status, conditions(isReady, isSynced)) }
	all := list{
		observed("aks", aks, ready(obj{"aks": obj{"oidcUrl": "https://issuer.example.org"}})),
		merge(deployedRelease("uxp"), obj{"spec": uxpValues(obj{"customAnnotations": identityAnnotation("client-1")})}),
		observed("backup-storage-account", ref{accountType, "mybackup001"}, ready(reported(obj{"id": accountID("mybackup001")}))),
		observed("backup-identity", backupIdentity,
			ready(reported(obj{"clientId": "client-1", "principalId": "principal-1"}))),
		observed("backup-federation", ref{federationType, "test-cp-backup-federation"}, ready(nil)),
		observed("controller-restart", object("controller-restart"), ready(nil)),
		observed("backup-role", ownRole, ready(roleOn("principal-1", accountID("mybackup001")))),
		observed("backup-config", object("backup-config"), ready(configFor("mybackup001", "uxp-backups"))),
		observed("backup-source-role", sourceRole, ready(roleOn("principal-1", sourceAccountID))),
		observed("backup-source-config", object("backup-source-config"), ready(configFor("oldbackup001", "uxp-old"))),
	}
	var out list
	for _, r := range withCurrentUXP(all) {
		change, ok := changes[keyOf(r.(obj))]
		if ok && change == nil {
			continue
		}
		out = append(out, merge(r.(obj), change))
	}
	return out
}

// identified has these external names on what is observed, by composition resource name.
func identified(observed list, ids map[string]string) list {
	out := make(list, 0, len(observed))
	for _, r := range observed {
		r := r.(obj)
		if id, ok := ids[keyOf(r)]; ok {
			r = identifiedAs(r, id)
		}
		out = append(out, r)
	}
	return out
}

// withCurrentUXP makes UXP's release ready with the spec that it has, the second.
func withCurrentUXP(observed list) list {
	out := make(list, 0, len(observed))
	for _, r := range observed {
		if r := r.(obj); keyOf(r) == "uxp-release" {
			out = append(out, merge(r, obj{
				"metadata": merge(r["metadata"].(obj), obj{"generation": 2}),
				"status":   merge(r["status"].(obj), conditions(merge(isReady, obj{"observedGeneration": 2}), isSynced)),
			}))
			continue
		}
		out = append(out, r)
	}
	return out
}

// composesBackup expects the XR to compose the smallest control plane, what every backup has once UXP runs but for its
// role, and more.
func composesBackup(more ...ref) obj {
	return composes(
		smallest,
		[]ref{
			{accountType, "mybackup001"},
			{containerType, "test-cp-backup-container"},
			backupIdentity,
			{federationType, "test-cp-backup-federation"},
		},
		objects("backup-config", "backup-rbac", "backup-rbac-binding", "backup-sa", "controller-restart"),
		usages("backup-storage-network", "backup-container-storage"),
		more,
	)
}

// exactValues expects the complete values of a release, and nothing about the rest of its forProvider.
func exactValues(spec obj) obj {
	return forProvider(obj{"values": exact(spec["forProvider"].(obj)["values"])})
}
