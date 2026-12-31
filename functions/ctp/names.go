package main

import (
	"cmp"
	"strings"

	"github.com/crossplane/function-sdk-go/errors"
	"github.com/crossplane/function-sdk-go/resource"
)

// The composition resource names. Renaming one deletes the live resource and
// creates another.
const (
	keyNetwork resource.Name = "network"
	keyCluster resource.Name = "aks"

	keyUXPRelease         resource.Name = "uxp-release"
	keyCertManagerRelease resource.Name = "certmanager-release"

	keyEnvoyGatewayRelease resource.Name = "envoy-gateway-release"
	keyEnvoyProxy          resource.Name = "envoy-proxy-config"
	keyGatewayClass        resource.Name = "gateway-class"

	keyK8gbIP      resource.Name = "k8gb-ip"
	keyK8gbIPRole  resource.Name = "k8gb-ip-role"
	keyK8gbRelease resource.Name = "k8gb-release"
	keyK8gbCoreDNS resource.Name = "k8gb-coredns-observe"

	keyArgoCDRelease     resource.Name = "argocd-release"
	keyArgoCDGateway     resource.Name = "argocd-gateway"
	keyArgoCDRoute       resource.Name = "argocd-httproute"
	keyArgoCDIssuer      resource.Name = "argocd-issuer"
	keyArgoCDCertificate resource.Name = "argocd-cert"
	keyArgoCDApplication resource.Name = "argocd-app"

	keyBackupStorageAccount resource.Name = "backup-storage-account"
	keyBackupContainer      resource.Name = "backup-container"
	keyBackupConfig         resource.Name = "backup-config"
	keyBackupRBAC           resource.Name = "backup-rbac"
	keyBackupRBACBinding    resource.Name = "backup-rbac-binding"
	keyBackupSchedule       resource.Name = "backup-schedule"

	keyBackupIdentity       resource.Name = "backup-identity"
	keyBackupFederation     resource.Name = "backup-federation"
	keyBackupRole           resource.Name = "backup-role"
	keyBackupServiceAccount resource.Name = "backup-sa"
	keyControllerRestart    resource.Name = "controller-restart"

	keyBackupSourceRole   resource.Name = "backup-source-role"
	keyBackupSourceConfig resource.Name = "backup-source-config"
	keyBackupRestore      resource.Name = "backup-restore"

	keyLicenseSecret resource.Name = "uxp-license-secret"
	keyLicense       resource.Name = "uxp-license"

	keyVPARelease resource.Name = "vpa-release"

	keyKnativeOperatorRelease  resource.Name = "knative-operator-release"
	keyKnativeServingNamespace resource.Name = "knative-serving-ns"
	keyKnativeServing          resource.Name = "knative-serving-cr"

	keyRuntimeConfig resource.Name = "upbound-runtime-config"
)

const (
	platformAPI        = "azure.platform.upbound.io/v1alpha1"
	helmAPI            = "helm.m.crossplane.io/v1beta1"
	kubernetesAPI      = "kubernetes.m.crossplane.io/v1alpha1"
	networkAPI         = "network.azure.m.upbound.io/v1beta1"
	storageAPI         = "storage.azure.m.upbound.io/v1beta1"
	authorizationAPI   = "authorization.azure.m.upbound.io/v1beta1"
	managedIdentityAPI = "managedidentity.azure.m.upbound.io/v1beta1"
)

// identity is what a composed resource is. Its composition resource name and
// the parameters decide it, so a Usage can name a resource that isn't composed
// yet.
type identity struct{ apiVersion, kind, name string }

// identities has the resources whose metadata.name is spec.parameters.id with
// this suffix. The XR's own name isn't part of it.
var identities = map[resource.Name]struct{ apiVersion, kind, suffix string }{
	keyNetwork: {platformAPI, "Network", ""},
	keyCluster: {platformAPI, "AKS", ""},

	keyUXPRelease:         {helmAPI, "Release", "-uxp"},
	keyCertManagerRelease: {helmAPI, "Release", "-certmanager"},

	keyEnvoyGatewayRelease: {helmAPI, "Release", "-envoy-gateway"},
	keyEnvoyProxy:          {kubernetesAPI, "Object", "-envoy-proxy-config"},
	keyGatewayClass:        {kubernetesAPI, "Object", "-gateway-class"},

	keyK8gbIP:      {networkAPI, "PublicIP", "-k8gb-ip"},
	keyK8gbIPRole:  {authorizationAPI, "RoleAssignment", "-k8gb-ip-role"},
	keyK8gbRelease: {helmAPI, "Release", "-k8gb"},
	keyK8gbCoreDNS: {kubernetesAPI, "Object", "-k8gb-coredns"},

	keyArgoCDRelease:     {helmAPI, "Release", "-argocd"},
	keyArgoCDGateway:     {kubernetesAPI, "Object", "-argocd-gateway"},
	keyArgoCDRoute:       {kubernetesAPI, "Object", "-argocd-httproute"},
	keyArgoCDIssuer:      {kubernetesAPI, "Object", "-argocd-issuer"},
	keyArgoCDCertificate: {kubernetesAPI, "Object", "-argocd-cert"},
	keyArgoCDApplication: {kubernetesAPI, "Object", "-argocd-app"},

	keyBackupContainer:   {storageAPI, "Container", "-backup-container"},
	keyBackupConfig:      {kubernetesAPI, "Object", "-backup-config"},
	keyBackupRBAC:        {kubernetesAPI, "Object", "-backup-rbac"},
	keyBackupRBACBinding: {kubernetesAPI, "Object", "-backup-rbac-binding"},
	keyBackupSchedule:    {kubernetesAPI, "Object", "-backup-schedule"},

	keyBackupIdentity:       {managedIdentityAPI, "UserAssignedIdentity", "-backup-identity"},
	keyBackupFederation:     {managedIdentityAPI, "FederatedIdentityCredential", "-backup-federation"},
	keyBackupRole:           {authorizationAPI, "RoleAssignment", "-backup-role"},
	keyBackupServiceAccount: {kubernetesAPI, "Object", "-backup-sa"},
	keyControllerRestart:    {kubernetesAPI, "Object", "-controller-restart"},

	keyBackupSourceRole:   {authorizationAPI, "RoleAssignment", "-backup-source-role"},
	keyBackupSourceConfig: {kubernetesAPI, "Object", "-backup-source-config"},
	keyBackupRestore:      {kubernetesAPI, "Object", "-backup-restore"},

	keyLicenseSecret: {kubernetesAPI, "Object", "-uxp-license-secret"},
	keyLicense:       {kubernetesAPI, "Object", "-uxp-license"},

	keyVPARelease: {helmAPI, "Release", "-vpa"},

	keyKnativeOperatorRelease:  {helmAPI, "Release", "-knative-operator"},
	keyKnativeServingNamespace: {kubernetesAPI, "Object", "-knative-serving-ns"},
	keyKnativeServing:          {kubernetesAPI, "Object", "-knative-serving-cr"},

	keyRuntimeConfig: {kubernetesAPI, "Object", "-upbound-runtime-config"},
}

// objectName is the metadata.name of a resource in identities.
func (p *parameters) objectName(key resource.Name) string { return p.id + identities[key].suffix }

// accountObjectName is the metadata.name of the storage account's Account. Crossplane
// doesn't rename a resource, so one that is there keeps the name that it has.
func (p *parameters) accountObjectName() string {
	return cmp.Or(p.backup.accountObject, p.backup.location.account)
}

func (p *parameters) identityOf(key resource.Name) (identity, error) {
	if i, ok := identities[key]; ok {
		return identity{i.apiVersion, i.kind, p.id + i.suffix}, nil
	}
	if key == keyBackupStorageAccount {
		return identity{storageAPI, "Account", p.accountObjectName()}, nil
	}
	if strings.HasPrefix(string(key), "usage-") {
		return identity{"protection.crossplane.io/v1beta1", "Usage", p.id + "-" + string(key)}, nil
	}
	return identity{}, errors.Errorf("no identity is recorded for the resource %s", key)
}
