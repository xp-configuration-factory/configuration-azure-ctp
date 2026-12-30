"""The control plane with every add-on on, in the states it goes through.

RESOURCES has everything that XR composes, 53 resources, each written out whole: name,
annotations and spec, with no key left unnamed (_exact.py). The cases below it render the XR
with nothing observed, with every gate open and settled, in each managementMode, and settled
with one gate closed.

The XR's name, its id and its namespace differ, and so does every parameter from its default
and from every other one. The names of the composed resources come from the id, the storage
account's from backup.location, and their namespace from the XR.

An observed resource keeps its observed name in the render, whatever the function calls it.
So a name is only proven where the resource isn't observed: in the first render, or once the
gates are open. Of the five resources that both of these leave out, full-observe-only proves the
names of k8gb-ip-role and knative-serving-cr, and backup-alone and features-without-license in
_cases.py the others.
"""

from copy import deepcopy

from test._case import (
    AUTHORIZATION,
    AZURE,
    DEPLOYED,
    EXTERNAL_NAME,
    HELM,
    IDENTITY,
    IS_READY,
    IS_SYNCED,
    KUBERNETES,
    NETWORK,
    NOT_READY,
    PROTECTION,
    RESOURCE_NAME,
    STORAGE,
    case,
    control_plane,
    in_the_cluster,
    observed,
    waiting,
)
from test._exact import SET, exact, metadata, resource_refs

NAMESPACE = 'platform'

# Without managementMode, whose default is Full. The cases for the other modes set it.
PARAMETERS = {
    'id': 'my-ctp',
    'location': 'westeurope',
    'providerConfigName': 'azure-platform',
    'version': '1.33',
    'nodes': {'count': 5, 'vmSize': 'Standard_D8s_v5', 'availabilityZones': ['1', '3']},
    'network': {'addressRange': '172.20.0.0/16', 'generalSubnetRange': '172.20.3.0/24'},
    'uxp': {'version': '2.3.0-up.2'},
    'backup': {'enabled': 'yes',
               'location': 'myctpbackups/uxp-nightly',
               'bucketRegion': 'northeurope',
               'schedule': '0 4 * * *',
               'installFrom': {'location': 'oldctpbackups/uxp-weekly', 'name': 'old-ctp-042'}},
    'license': {'secretRef': {'name': 'uxp-license-my-ctp', 'namespace': 'licenses'}},
    # The bounds reach nothing.
    'providerVerticalPodAutoscaling': {'enabled': 'yes',
                                       'minCpu': '150m',
                                       'maxCpu': '3',
                                       'minMemory': '120Mi',
                                       'maxMemory': '3500Mi'},
    'knative': {'enabled': 'yes'},
    # Nor does the strategy.
    'k8gb': {'enabled': 'yes',
             'dnsZone': 'gslb.apps.example.org',
             'parentZone': 'example.org',
             'clusterGeoTag': 'eu-one',
             'strategy': 'roundRobin'},
    'argocd': {'enabled': 'yes',
               'hostname': 'argocd.example.org',
               'url': 'https://git.example.org/apps'},
}

# What the function reads from observed resources and passes on.
OIDC_URL = 'https://westeurope.oic.prod-aks.azure.com/tenant-id/issuer-id/'
CLUSTER_PRINCIPAL_ID = 'cluster-principal-id'
BACKUP_CLIENT_ID = 'backup-client-id'
BACKUP_PRINCIPAL_ID = 'backup-principal-id'
RESOURCE_GROUP = '/subscriptions/subscription-id/resourceGroups/observed-rg'
STORAGE_ACCOUNT_ID = (f'{RESOURCE_GROUP}/providers/Microsoft.Storage/'
                      'storageAccounts/observedaccount')

# --- What the XR composes: {composition-resource-name: resource} ---

RESOURCES = {}

AKS = (AZURE, 'AKS', 'my-ctp')
NETWORK_XR = (AZURE, 'Network', 'my-ctp')
ACCOUNT = (STORAGE, 'Account', 'myctpbackups')
CONTAINER = (STORAGE, 'Container', 'my-ctp-backup-container')
PUBLIC_IP = (NETWORK, 'PublicIP', 'my-ctp-k8gb-ip')
K8GB_IP_ROLE = (AUTHORIZATION, 'RoleAssignment', 'my-ctp-k8gb-ip-role')

# The resource group that the Network makes.
IN_RESOURCE_GROUP = {'resourceGroupNameSelector': {
    'matchLabels': {'azure.platform.upbound.io/network-id': 'my-ctp'}}}


def release_ref(name):
    return (HELM, 'Release', name)


def object_ref(name):
    return (KUBERNETES, 'Object', name)


def add(key, ref, spec, annotations=None):
    api_version, kind, name = ref
    RESOURCES[key] = {'apiVersion': api_version,
                      'kind': kind,
                      'metadata': {'name': name,
                                   'annotations': {RESOURCE_NAME: key, **(annotations or {})}},
                      'spec': spec}


def in_azure(key, ref, for_provider, external_name=None):
    """A managed resource."""
    add(key, ref, {'providerConfigRef': {'kind': 'ProviderConfig', 'name': 'azure-platform'},
                   'forProvider': for_provider},
        {EXTERNAL_NAME: external_name} if external_name else None)


def in_cluster(key, name, manifest, **spec):
    """An object in the new cluster."""
    add(key, object_ref(name), {'providerConfigRef': {'kind': 'ProviderConfig', 'name': 'my-ctp'},
                                'forProvider': {'manifest': manifest}, **spec})


def chart(key, name, chart_name, repository, for_provider, version=SET, external_name=None,
          **spec):
    """A Helm release in the new cluster."""
    add(key, release_ref(name),
        {'providerConfigRef': {'kind': 'ProviderConfig', 'name': 'my-ctp'},
         'forProvider': {'chart': {'name': chart_name, 'repository': repository,
                                   'version': version},
                         'skipCreateNamespace': False,
                         'wait': True,
                         **for_provider}, **spec},
        {EXTERNAL_NAME: external_name} if external_name else None)


def usage(key, of, by, reason):
    """`of` isn't deleted before `by` is gone."""
    add(key, (PROTECTION, 'Usage', f'my-ctp-{key}'),
        {'of': {'apiVersion': of[0], 'kind': of[1],
                'resourceRef': {'name': of[2], 'namespace': NAMESPACE}},
         'by': {'apiVersion': by[0], 'kind': by[1], 'resourceRef': {'name': by[2]}},
         'reason': reason,
         'replayDeletion': True})


# The cluster, UXP and cert-manager.
add('network', NETWORK_XR,
    {'parameters': {'id': 'my-ctp',
                    'region': 'westeurope',
                    'addressRange': '172.20.0.0/16',
                    'generalSubnetRange': '172.20.3.0/24',
                    'providerConfigName': 'azure-platform'}})
add('aks', AKS,
    {'parameters': {'id': 'my-ctp',
                    'region': 'westeurope',
                    'version': '1.33',
                    'nodes': {'count': 5,
                              'instanceType': 'Standard_D8s_v5',
                              'availabilityZones': ['1', '3']},
                    'providerConfigName': 'azure-platform'}})
chart('uxp-release', 'my-ctp-uxp', 'crossplane', 'oci://xpkg.upbound.io/upbound',
      {'namespace': 'crossplane-system',
       'waitTimeout': '20m',
       'values': {'upbound': {'manager': {
           'metering': {'podSecurityContext': {'fsGroup': 65532,
                                               'fsGroupChangePolicy': 'OnRootMismatch'}}}}}},
      version='2.3.0-up.2')
chart('certmanager-release', 'my-ctp-certmanager', 'cert-manager', 'https://charts.jetstack.io',
      {'namespace': 'cert-manager',
       'set': [{'name': 'crds.enabled', 'value': 'true'}]})

# The backup.
in_azure('backup-storage-account', ACCOUNT,
         {**IN_RESOURCE_GROUP,
          'location': 'northeurope',
          'accountTier': 'Standard',
          'accountReplicationType': 'LRS',
          'accountKind': 'StorageV2'},
         external_name='myctpbackups')
in_azure('backup-container', CONTAINER,
         {'storageAccountNameRef': {'name': 'myctpbackups'},
          'containerAccessType': 'private'},
         external_name='uxp-nightly')
in_cluster('backup-config', 'my-ctp-backup-config',
           {'apiVersion': 'admin.uxp.upbound.io/v1beta1',
            'kind': 'BackupConfig',
            'metadata': {'name': 'my-ctp-backup'},
            'spec': {'objectStorage': {'provider': 'Azure',
                                       'bucket': 'uxp-nightly',
                                       'credentials': {'source': 'InjectedIdentity'},
                                       'config': {'storage_account': 'myctpbackups'}}}})
in_cluster('backup-rbac', 'my-ctp-backup-rbac',
           {'apiVersion': 'rbac.authorization.k8s.io/v1',
            'kind': 'ClusterRole',
            'metadata': {'name': 'upbound-backup-storeconfigs'},
            'rules': [{'apiGroups': ['secrets.crossplane.io'],
                       'resources': ['storeconfigs'],
                       'verbs': ['get', 'list']}]})
in_cluster('backup-rbac-binding', 'my-ctp-backup-rbac-binding',
           {'apiVersion': 'rbac.authorization.k8s.io/v1',
            'kind': 'ClusterRoleBinding',
            'metadata': {'name': 'upbound-backup-storeconfigs'},
            'roleRef': {'apiGroup': 'rbac.authorization.k8s.io',
                        'kind': 'ClusterRole',
                        'name': 'upbound-backup-storeconfigs'},
            'subjects': [{'kind': 'ServiceAccount',
                          'name': 'upbound-controller-manager',
                          'namespace': 'crossplane-system'}]})
in_cluster('backup-schedule', 'my-ctp-backup-schedule',
           {'apiVersion': 'admin.uxp.upbound.io/v1beta1',
            'kind': 'BackupSchedule',
            'metadata': {'name': 'my-ctp-schedule'},
            'spec': {'schedule': '0 4 * * *', 'configRef': {'name': 'my-ctp-backup'}}})
in_cluster('backup-restore', 'my-ctp-backup-restore',
           {'apiVersion': 'admin.uxp.upbound.io/v1beta1',
            'kind': 'Restore',
            'metadata': {'name': 'my-ctp-restore'},
            'spec': {'backupRef': {'name': 'old-ctp-042'},
                     'backupLocation': {
                         'provider': 'Azure',
                         'bucket': 'uxp-weekly',
                         'credentials': {'source': 'InjectedIdentity'},
                         'config': {'endpoint': 'oldctpbackups.blob.core.windows.net'}}}})

# UXP's access to the storage account, through AKS workload identity.
in_azure('backup-identity', (IDENTITY, 'UserAssignedIdentity', 'my-ctp-backup-identity'),
         {**IN_RESOURCE_GROUP,
          'name': 'my-ctp-backup-identity',
          'location': 'westeurope'})
in_azure('backup-federation',
         (IDENTITY, 'FederatedIdentityCredential', 'my-ctp-backup-federation'),
         {**IN_RESOURCE_GROUP,
          'parentIdRef': {'name': 'my-ctp-backup-identity'},
          'audience': ['api://AzureADTokenExchange'],
          'issuer': OIDC_URL,
          'subject': 'system:serviceaccount:crossplane-system:upbound-controller-manager'})
in_azure('backup-role', (AUTHORIZATION, 'RoleAssignment', 'my-ctp-backup-role'),
         {'principalId': BACKUP_PRINCIPAL_ID,
          'roleDefinitionName': 'Storage Blob Data Contributor',
          'scope': STORAGE_ACCOUNT_ID})
in_cluster('backup-sa', 'my-ctp-backup-sa',
           {'apiVersion': 'v1',
            'kind': 'ServiceAccount',
            'metadata': {'name': 'upbound-controller-manager',
                         'namespace': 'crossplane-system',
                         'annotations': {'azure.workload.identity/client-id': BACKUP_CLIENT_ID},
                         'labels': {'azure.workload.identity/use': 'true'}}})
in_cluster('controller-restart', 'my-ctp-controller-restart',
           {'apiVersion': 'apps/v1',
            'kind': 'Deployment',
            'metadata': {'name': 'upbound-controller-manager',
                         'namespace': 'crossplane-system',
                         'annotations': {'kubectl.kubernetes.io/restartedAt': '{{ now }}'}},
            'spec': {'template': {'metadata': {
                'labels': {'azure.workload.identity/use': 'true'}}}}})

# The license, and the UXP features that need one.
in_cluster('uxp-license-secret', 'my-ctp-uxp-license-secret',
           {'apiVersion': 'v1',
            'kind': 'Secret',
            'metadata': {'name': 'uxp-license-my-ctp', 'namespace': 'crossplane-system'},
            'type': 'Opaque',
            'data': {}},
           references=[{'patchesFrom': {'apiVersion': 'v1',
                                        'kind': 'Secret',
                                        'name': 'uxp-license-my-ctp',
                                        'namespace': 'licenses',
                                        'fieldPath': 'data["license.json"]'},
                        'toFieldPath': 'data["license.json"]'}])
in_cluster('uxp-license', 'my-ctp-uxp-license',
           {'apiVersion': 'licensing.upbound.io/v1alpha1',
            'kind': 'License',
            'metadata': {'name': 'uxp'},
            'spec': {'secretRef': {'name': 'uxp-license-my-ctp',
                                   'namespace': 'crossplane-system'}}})
chart('vpa-release', 'my-ctp-vpa', 'vpa', 'https://charts.fairwinds.com/stable',
      {'namespace': 'kube-system'})
chart('knative-operator-release', 'my-ctp-knative-operator', 'knative-operator',
      'https://knative.github.io/operator', {'namespace': 'default'})
in_cluster('knative-serving-ns', 'my-ctp-knative-serving-ns',
           {'apiVersion': 'v1',
            'kind': 'Namespace',
            'metadata': {'name': 'knative-serving'}})
in_cluster('knative-serving-cr', 'my-ctp-knative-serving-cr',
           {'apiVersion': 'operator.knative.dev/v1beta1',
            'kind': 'KnativeServing',
            'metadata': {'name': 'knative-serving', 'namespace': 'knative-serving'},
            'spec': {'config': {'network': {'auto-tls': 'Enabled',
                                            'http-protocol': 'Redirected'}}}})
in_cluster('upbound-runtime-config', 'my-ctp-upbound-runtime-config',
           {'apiVersion': 'pkg.upbound.io/v1beta1',
            'kind': 'UpboundRuntimeConfig',
            'metadata': {'name': 'default'},
            'spec': {'capabilities': ['ProviderVPA', 'FunctionKnativeRuntime']}})

# Envoy Gateway.
chart('envoy-gateway-release', 'my-ctp-envoy-gateway', 'gateway-helm',
      'oci://docker.io/envoyproxy', {'namespace': 'envoy-gateway-system'})
in_cluster('envoy-proxy-config', 'my-ctp-envoy-proxy-config',
           {'apiVersion': 'gateway.envoyproxy.io/v1alpha1',
            'kind': 'EnvoyProxy',
            'metadata': {'name': 'eg-proxy', 'namespace': 'envoy-gateway-system'},
            'spec': {'provider': {'type': 'Kubernetes',
                                  'kubernetes': {'envoyService': {'type': 'LoadBalancer'}}}}})
in_cluster('gateway-class', 'my-ctp-gateway-class',
           {'apiVersion': 'gateway.networking.k8s.io/v1',
            'kind': 'GatewayClass',
            'metadata': {'name': 'eg'},
            'spec': {'controllerName': 'gateway.envoyproxy.io/gatewayclass-controller',
                     'parametersRef': {'group': 'gateway.envoyproxy.io',
                                       'kind': 'EnvoyProxy',
                                       'name': 'eg-proxy',
                                       'namespace': 'envoy-gateway-system'}}})

# k8gb: a reserved address on the load balancer of its CoreDNS, and the role that lets the
# cluster's identity attach it. The scope is the resource group that the address reports.
in_azure('k8gb-ip', PUBLIC_IP,
         {**IN_RESOURCE_GROUP,
          'location': 'westeurope',
          'sku': 'Standard',
          'allocationMethod': 'Static'})
in_azure('k8gb-ip-role', K8GB_IP_ROLE,
         {'principalId': CLUSTER_PRINCIPAL_ID,
          'principalType': 'ServicePrincipal',
          'skipServicePrincipalAadCheck': True,
          'roleDefinitionName': 'Network Contributor',
          'scope': RESOURCE_GROUP})
chart('k8gb-release', 'my-ctp-k8gb', 'k8gb', 'https://www.k8gb.io',
      {'namespace': 'k8gb',
       'waitTimeout': '8m',
       'values': {
           'k8gb': {'deployCrds': True,
                    'deployRbac': True,
                    'installLegacyCrds': True,
                    'clusterGeoTag': 'eu-one',
                    'extGslbClustersGeoTags': '',
                    'dnsZones': [{'loadBalancedZone': 'gslb.apps.example.org',
                                  'parentZone': 'example.org'}],
                    'edgeDNSServers': ['1.1.1.1']},
           'extdns': {'enabled': False},
           'coredns': {
               'serviceType': 'LoadBalancer',
               # UDP and TCP.
               'servers': [{'zones': [{'zone': '.', 'use_tcp': True}],
                            'port': 5353,
                            'servicePort': 53,
                            'plugins': [{'name': 'prometheus', 'parameters': '0.0.0.0:9153'}]}],
               'service': {'annotations': {
                   'service.beta.kubernetes.io/azure-pip-name': 'my-ctp-k8gb-ip',
                   'service.beta.kubernetes.io/azure-load-balancer-resource-group':
                       'my-ctp-rg'}}}}},
      external_name='k8gb', rollbackLimit=3)
in_cluster('k8gb-coredns-observe', 'my-ctp-k8gb-coredns',
           {'apiVersion': 'v1',
            'kind': 'Service',
            'metadata': {'name': 'k8gb-coredns', 'namespace': 'k8gb'}})

# Argo CD.
chart('argocd-release', 'my-ctp-argocd', 'argo-cd', 'https://argoproj.github.io/argo-helm',
      {'namespace': 'argocd',
       'values': {'configs': {'params': {'server.insecure': True}}}},
      external_name='argocd')
in_cluster('argocd-gateway', 'my-ctp-argocd-gateway',
           {'apiVersion': 'gateway.networking.k8s.io/v1',
            'kind': 'Gateway',
            'metadata': {'name': 'argocd', 'namespace': 'argocd'},
            'spec': {'gatewayClassName': 'eg',
                     'listeners': [{'name': 'https',
                                    'protocol': 'HTTPS',
                                    'port': 443,
                                    'hostname': 'argocd.example.org',
                                    'allowedRoutes': {'namespaces': {'from': 'Same'}},
                                    'tls': {'mode': 'Terminate',
                                            'certificateRefs': [
                                                {'name': 'argocd-server-tls'}]}}]}})
in_cluster('argocd-httproute', 'my-ctp-argocd-httproute',
           {'apiVersion': 'gateway.networking.k8s.io/v1',
            'kind': 'HTTPRoute',
            'metadata': {'name': 'argocd-server', 'namespace': 'argocd'},
            'spec': {'parentRefs': [{'name': 'argocd', 'sectionName': 'https'}],
                     'hostnames': ['argocd.example.org'],
                     'rules': [{'backendRefs': [{'name': 'argocd-server', 'port': 80}]}]}})
in_cluster('argocd-issuer', 'my-ctp-argocd-issuer',
           {'apiVersion': 'cert-manager.io/v1',
            'kind': 'ClusterIssuer',
            'metadata': {'name': 'argocd-selfsigned'},
            'spec': {'selfSigned': {}}})
in_cluster('argocd-cert', 'my-ctp-argocd-cert',
           {'apiVersion': 'cert-manager.io/v1',
            'kind': 'Certificate',
            'metadata': {'name': 'argocd-server-cert', 'namespace': 'argocd'},
            'spec': {'secretName': 'argocd-server-tls',
                     'dnsNames': ['argocd.example.org'],
                     'issuerRef': {'name': 'argocd-selfsigned', 'kind': 'ClusterIssuer'}}})
in_cluster('argocd-app', 'my-ctp-argocd-app',
           {'apiVersion': 'argoproj.io/v1alpha1',
            'kind': 'Application',
            'metadata': {'name': 'root', 'namespace': 'argocd'},
            'spec': {'project': 'default',
                     'source': {'repoURL': 'https://git.example.org/apps',
                                'path': '.',
                                'targetRevision': 'HEAD'},
                     'destination': {'server': 'https://kubernetes.default.svc',
                                     'namespace': 'default'},
                     'syncPolicy': {'automated': {'prune': True, 'selfHeal': True}}}})

# The order of deletion. Nothing in the cluster outlives it, and neither the cluster nor the
# storage account outlives the network, whose resource group they are in.
K8GB = release_ref('my-ctp-k8gb')

usage('usage-aks-network', NETWORK_XR, AKS,
      'AKS cluster must be fully deleted before the network is removed')
usage('usage-release-aks', AKS, release_ref('my-ctp-uxp'),
      'UXP Helm Release must finish uninstalling before the AKS cluster is deleted')
usage('usage-backup-storage-network', NETWORK_XR, ACCOUNT,
      "Backup StorageAccount must be deleted before the network's resource group")
usage('usage-backup-container-storage', ACCOUNT, CONTAINER,
      'Backup Container must be deleted before its StorageAccount')
usage('usage-envoy-gateway-aks', AKS, release_ref('my-ctp-envoy-gateway'),
      'Envoy Gateway Release must finish uninstalling before the AKS cluster is deleted')
usage('usage-envoy-proxy-config-aks', AKS, object_ref('my-ctp-envoy-proxy-config'),
      'Envoy Gateway envoy-proxy-config Object must be removed before the AKS cluster is deleted')
usage('usage-gateway-class-aks', AKS, object_ref('my-ctp-gateway-class'),
      'Envoy Gateway gateway-class Object must be removed before the AKS cluster is deleted')
usage('usage-k8gb-aks', AKS, K8GB,
      'k8gb Release must finish uninstalling before the AKS cluster is deleted')
usage('usage-k8gb-coredns-aks', AKS, object_ref('my-ctp-k8gb-coredns'),
      'k8gb CoreDNS observe Object must be removed before the AKS cluster is deleted')
usage('usage-k8gb-ip-release', PUBLIC_IP, K8GB,
      'CoreDNS reserved Public IP must be released only after the k8gb Release (and its LB) '
      'is gone')
usage('usage-k8gb-ip-role-release', K8GB_IP_ROLE, K8GB,
      'CoreDNS Public IP RoleAssignment must be released only after the k8gb Release (and its LB) '
      'is gone')
usage('usage-argocd-aks', AKS, release_ref('my-ctp-argocd'),
      'ArgoCD Release must finish uninstalling before the AKS cluster is deleted')
usage('usage-argocd-issuer-aks', AKS, object_ref('my-ctp-argocd-issuer'),
      'ArgoCD argocd-issuer Object must be removed before the AKS cluster is deleted')
usage('usage-argocd-cert-aks', AKS, object_ref('my-ctp-argocd-cert'),
      'ArgoCD argocd-cert Object must be removed before the AKS cluster is deleted')
usage('usage-argocd-gateway-aks', AKS, object_ref('my-ctp-argocd-gateway'),
      'ArgoCD argocd-gateway Object must be removed before the AKS cluster is deleted')
usage('usage-argocd-httproute-aks', AKS, object_ref('my-ctp-argocd-httproute'),
      'ArgoCD argocd-httproute Object must be removed before the AKS cluster is deleted')
usage('usage-argocd-app-aks', AKS, object_ref('my-ctp-argocd-app'),
      'ArgoCD argocd-app Object must be removed before the AKS cluster is deleted')

assert len(RESOURCES) == 53, len(RESOURCES)

# --- The management policies of each managementMode ---

POLICIES = {'Full': ['*'],
            'Provision': ['Observe', 'Create', 'Update', 'LateInitialize'],
            'ObserveOnly': ['Observe'],
            'Deprovision': ['Create', 'Delete', 'Observe']}
# Only Full deletes the backups.
STORAGE_POLICIES = {**POLICIES, 'Deprovision': ['Observe', 'Create']}
# Installed once and then left alone: each upgrade would empty the Secret with its certificates.
OPERATOR_POLICIES = {**dict.fromkeys(POLICIES, ['Create', 'Observe']), 'ObserveOnly': ['Observe']}
# The CoreDNS Service is the chart's; it is only read.
READ_ONLY = dict.fromkeys(POLICIES, ['Observe'])

OWN_POLICIES = {'backup-storage-account': STORAGE_POLICIES,
                'backup-container': STORAGE_POLICIES,
                'knative-operator-release': OPERATOR_POLICIES,
                'k8gb-coredns-observe': READ_ONLY}

# --- What is observed ---

# The status the function reads from observed resources, by composition-resource-name.
READ = {
    'aks': {'aks': {'clusterName': 'my-xr-0123456789ab',
                    'oidcUrl': OIDC_URL,
                    'identityPrincipalId': CLUSTER_PRINCIPAL_ID,
                    'nodes': {'vmSize': 'Standard_D8s_v5'}}},
    'k8gb-ip': {'atProvider': {
        'ipAddress': '203.0.113.10',
        'id': f'{RESOURCE_GROUP}/providers/Microsoft.Network/publicIPAddresses/my-ctp-k8gb-ip'}},
    'backup-identity': {'atProvider': {'clientId': BACKUP_CLIENT_ID,
                                       'principalId': BACKUP_PRINCIPAL_ID}},
    'backup-storage-account': {'atProvider': {'id': STORAGE_ACCOUNT_ID}},
    **{key: DEPLOYED for key, res in RESOURCES.items() if res['kind'] == 'Release'},
    'knative-serving-cr': in_the_cluster({'conditions': [IS_READY]}),
    'k8gb-coredns-observe': in_the_cluster({
        'loadBalancer': {'ingress': [{'ip': '203.0.113.10'}]}}),
    'backup-schedule': in_the_cluster({'lastBackup': '2026-05-04T04:00:00Z'}),
}


def ref(key):
    res = RESOURCES[key]
    return (res['apiVersion'], res['kind'], res['metadata']['name'])


def read_back(key, *conditions, status=None):
    return observed(key, ref(key), NAMESPACE, READ.get(key) if status is None else status,
                    conditions)


def settled(changed=None, ready=IS_READY, status=None):
    """Everything is there, synced and ready, except for what the resource `changed` says."""
    return [read_back(key, ready, IS_SYNCED, status=status) if key == changed else
            read_back(key, IS_READY, IS_SYNCED) for key in RESOURCES]


# --- What is expected ---

UXP_ARGS = 'forProvider.values.upbound.manager.args'
CAPABILITIES = 'forProvider.manifest.spec.capabilities'
VPA_ARG, KNATIVE_ARG = '--enable-provider-vpa', '--enable-knative-runtime'
VPA = (VPA_ARG, 'ProviderVPA')
KNATIVE = (KNATIVE_ARG, 'FunctionKnativeRuntime')
ONLY_VPA = (CAPABILITIES, ['ProviderVPA'])
ONLY_KNATIVE = (CAPABILITIES, ['FunctionKnativeRuntime'])


def expected(key, *changes, ready=False, mode='Full'):
    """The whole resource. `changes` sets parts of its spec: ('a.b', value), ... `ready`: the
    function marks a release as ready once it is deployed."""
    res = deepcopy(RESOURCES[key])
    annotations, spec = res['metadata']['annotations'], res['spec']
    if ready:
        annotations['crossplane.io/ready'] = 'True'
    if 'forProvider' in spec:
        spec['managementPolicies'] = OWN_POLICIES.get(key, POLICIES)[mode]
    elif 'parameters' in spec:
        spec['parameters']['managementPolicies'] = POLICIES[mode]
    for dotted, value in changes:
        *parents, last = dotted.split('.')
        node = spec
        for parent in parents:
            node = node[parent]
        node[last] = value
    return {'apiVersion': res['apiVersion'],
            'kind': res['kind'],
            'metadata': metadata(res['metadata']['name'], NAMESPACE, annotations),
            'spec': exact(spec)}


def expected_uxp(*args, ready=True, mode='Full'):
    return expected('uxp-release', *([(UXP_ARGS, list(args))] if args else []), ready=ready,
                    mode=mode)


def expected_all(*features, deployed, mode='Full'):
    """All 53 resources, in a control plane that has these UXP features."""
    args, capabilities = zip(*features)
    return [expected_uxp(*args, mode=mode),
            expected('upbound-runtime-config', (CAPABILITIES, list(capabilities)), mode=mode),
            *(expected(key, ready=key in deployed, mode=mode)
              for key in without('uxp-release', 'upbound-runtime-config'))]


def composes(keys, ready, status):
    """The XR composes exactly these resources, is Ready or not, and has this status, whole."""
    return {'apiVersion': AZURE,
            'kind': 'ControlPlane',
            'metadata': {'name': 'my-xr', 'namespace': NAMESPACE},
            'spec': {'crossplane': {'resourceRefs': resource_refs(ref(key) for key in keys)}},
            'status': {"(conditions[?type == 'Ready'] | [0].status)": ready,
                       'controlplane': exact(status)}}


def without(*keys):
    missing = set(keys) - set(RESOURCES)
    assert not missing, missing
    return [key for key in RESOURCES if key not in keys]


NS_NAME = 'gslb-ns-eu-one-gslb-apps.example.org'
NO_DELEGATION = {'enabled': 'yes', 'nsName': NS_NAME}
COREDNS_ENDPOINT = {'coreDNSEndpoint': '203.0.113.10'}

FIRST_STATUS = {
    'created': '',
    'uxp': {'version': '2.3.0-up.2', 'ready': False},
    'backup': {'enabled': 'yes', 'containerRef': 'myctpbackups/uxp-nightly'},
    'resources': {'total': 0, 'synced': 0, 'ready': 0, 'syncedAndReady': 0},
    'nodes': {'vmSize': 'Standard_D8s_v5'},
    'license': {'secretRef': {'name': 'uxp-license-my-ctp', 'namespace': 'licenses'}},
    'providerVerticalPodAutoscaling': {'enabled': 'yes'},
    'knative': {'enabled': 'yes'},
    'k8gb': NO_DELEGATION,
    'conditions': [waiting(0, 0)],
}
# With the gates open.
OPEN_STATUS = {
    **FIRST_STATUS,
    'clusterName': 'my-xr-0123456789ab',
    'uxp': {'version': '2.3.0-up.2', 'ready': True},
    'backup': {**FIRST_STATUS['backup'], 'identityClientId': BACKUP_CLIENT_ID},
    'nodes': {'vmSize': 'Standard_D8s_v5', 'currentVmSize': 'Standard_D8s_v5'},
}
SETTLED_STATUS = {
    **OPEN_STATUS,
    'backup': {**OPEN_STATUS['backup'], 'lastBackupTime': '2026-05-04T04:00:00Z'},
    'resources': {'total': 53, 'synced': 53, 'ready': 53, 'syncedAndReady': 53},
    'k8gb': {**NO_DELEGATION,
             **COREDNS_ENDPOINT,
             'glueAddresses': ['203.0.113.10'],
             'delegationRecord': f'gslb.apps.example.org. 30 IN NS {NS_NAME}.\n'
                                 f'{NS_NAME}. 30 IN A 203.0.113.10'},
    'conditions': [{'type': 'Ready',
                    'status': 'True',
                    'reason': 'Available',
                    'message': 'Control plane is ready'}],
}
# Settled, but for one resource.
ONE_NOT_READY = {**SETTLED_STATUS,
                 'resources': {'total': 53, 'synced': 53, 'ready': 52, 'syncedAndReady': 52},
                 'conditions': [waiting(52, 53)]}


def less(status, *paths):
    """The status without these keys: 'a' or 'a.b'."""
    status = deepcopy(status)
    for path in paths:
        *parents, last = path.split('.')
        node = status
        for parent in parents:
            node = node[parent]
        del node[last]
    return status


# --- The cases ---

# The releases that the function marks as ready once they are deployed: all but the VPA's.
MARKED_READY = ('uxp-release', 'certmanager-release', 'envoy-gateway-release', 'argocd-release',
                'knative-operator-release', 'k8gb-release')

# What waits for a release, the license or a value in a status.
BEHIND_UXP = ('backup-identity', 'backup-federation', 'backup-role', 'backup-sa',
              'controller-restart', 'backup-restore')
BEHIND_ENVOY_GATEWAY = ('envoy-proxy-config', 'gateway-class', 'argocd-gateway',
                        'argocd-httproute')
BEHIND_KNATIVE_OPERATOR = ('knative-serving-ns', 'knative-serving-cr')
BEHIND_CERT_MANAGER = ('argocd-issuer', 'argocd-cert', *BEHIND_KNATIVE_OPERATOR)
BEHIND_ARGOCD = ('argocd-app',)
BEHIND_LICENSE = ('vpa-release', 'knative-operator-release', *BEHIND_KNATIVE_OPERATOR)
BEHIND_PUBLIC_IP = ('k8gb-ip-role', 'usage-k8gb-ip-role-release')
BEHIND_AKS = (*BEHIND_UXP, *BEHIND_PUBLIC_IP)

AT_FIRST = without(*BEHIND_AKS, *BEHIND_ENVOY_GATEWAY, *BEHIND_CERT_MANAGER, *BEHIND_ARGOCD,
                   *BEHIND_LICENSE, 'k8gb-release', 'upbound-runtime-config')

# What opens the gates, each with the conditions it has. The rest isn't observed, so that the
# names in that case are the function's. Two are there that open nothing yet: Knative Serving
# installs, and no backup has run.
GATES = {'aks': (), 'uxp-release': (), 'certmanager-release': (), 'argocd-release': (),
         'knative-operator-release': (), 'k8gb-ip': (), 'backup-identity': (),
         'backup-storage-account': (),
         'envoy-gateway-release': (IS_SYNCED,), 'vpa-release': (IS_SYNCED,),
         'uxp-license': (IS_READY,), 'k8gb-ip-role': (IS_READY, IS_SYNCED)}
GATES_OPEN = [*(read_back(key, *conditions) for key, conditions in GATES.items()),
              read_back('knative-serving-cr', status=in_the_cluster({
                  'conditions': [{'type': 'DependenciesInstalled', 'status': 'True'},
                                 NOT_READY]})),
              read_back('backup-schedule', status=in_the_cluster({}))]

# Neither role is there, nor Knative Serving, and the load balancer of k8gb's CoreDNS has another
# address than the reserved one.
UNSETTLED = [res for res in settled('k8gb-coredns-observe', status=in_the_cluster({
                 'loadBalancer': {'ingress': [{'hostname': 'lb.example.org'}]}}))
             if res['metadata']['annotations'][RESOURCE_NAME] not in (
                 'backup-role', 'k8gb-ip-role', 'knative-serving-cr')]


def full(name, observed_resources, assert_resources, **parameters):
    return case(name, control_plane('my-xr', {**PARAMETERS, **parameters}, NAMESPACE),
                assert_resources, observed_resources)


def release_failed(name, key, behind, *assert_resources, status=ONE_NOT_READY):
    """Settled, then the release `key` fails: it is no longer marked as ready, and what waits
    for it drops out of the render, which deletes it."""
    return full(name, settled(key, NOT_READY, {'atProvider': {'state': 'failed'}}),
                [composes(without(*behind), 'False', status), *assert_resources])


CASES = [
    # Nothing is observed. Every name here is the function's.
    full('full-first-render', [],
         [composes(AT_FIRST, 'False', FIRST_STATUS), *(expected(key) for key in AT_FIRST)]),

    # Every resource. Knative Serving isn't ready yet, so UXP doesn't use it.
    full('full-gates-open-provision', GATES_OPEN,
         [composes(RESOURCES, 'False',
                   {**OPEN_STATUS,
                    'resources': {'total': 14, 'synced': 3, 'ready': 2, 'syncedAndReady': 1},
                    'conditions': [waiting(1, 14)]}),
          *expected_all(VPA, deployed=set(MARKED_READY) & set(GATES), mode='Provision')],
         managementMode='Provision'),

    # All is there: every resource once more, and the status.
    full('full-settled', settled(),
         [composes(RESOURCES, 'True', SETTLED_STATUS),
          *expected_all(VPA, KNATIVE, deployed=MARKED_READY)]),

    # The other two modes. k8gb's release waits for its role, but one that is there stays. The
    # parent zone gets no address that the load balancer doesn't have.
    full('full-observe-only', UNSETTLED,
         [composes(RESOURCES, 'False',
                   {**SETTLED_STATUS,
                    'resources': {'total': 50, 'synced': 50, 'ready': 50, 'syncedAndReady': 50},
                    'k8gb': {**NO_DELEGATION, 'coreDNSEndpoint': 'lb.example.org'}}),
          *expected_all(VPA, deployed=MARKED_READY, mode='ObserveOnly')],
         managementMode='ObserveOnly'),
    full('full-deprovision', settled(),
         [composes(RESOURCES, 'True', SETTLED_STATUS),
          *expected_all(VPA, KNATIVE, deployed=MARKED_READY, mode='Deprovision')],
         managementMode='Deprovision'),

    # What closes a gate. UXP's arguments and capabilities go one by one with the features.
    release_failed('full-uxp-failed', 'uxp-release', BEHIND_UXP,
                   expected_uxp(VPA_ARG, KNATIVE_ARG, ready=False),
                   status={**ONE_NOT_READY, 'uxp': {'version': '2.3.0-up.2', 'ready': False}}),
    release_failed('full-envoy-gateway-failed', 'envoy-gateway-release', BEHIND_ENVOY_GATEWAY,
                   expected('envoy-gateway-release')),
    release_failed('full-cert-manager-failed', 'certmanager-release', BEHIND_CERT_MANAGER,
                   expected('certmanager-release'),
                   expected_uxp(VPA_ARG),
                   expected('upbound-runtime-config', ONLY_VPA)),
    release_failed('full-knative-operator-failed', 'knative-operator-release',
                   BEHIND_KNATIVE_OPERATOR,
                   expected('knative-operator-release'),
                   expected_uxp(VPA_ARG),
                   expected('upbound-runtime-config', ONLY_VPA)),
    release_failed('full-vpa-failed', 'vpa-release', (),
                   expected('vpa-release'),
                   expected_uxp(KNATIVE_ARG),
                   expected('upbound-runtime-config', ONLY_KNATIVE)),
    release_failed('full-argocd-failed', 'argocd-release', BEHIND_ARGOCD,
                   expected('argocd-release')),
    # The parent zone loses its delegation.
    release_failed('full-k8gb-failed', 'k8gb-release', (),
                   expected('k8gb-release'),
                   status={**ONE_NOT_READY, 'k8gb': {**NO_DELEGATION, **COREDNS_ENDPOINT}}),
    # UXP loses the arguments of the licensed features, but its configuration keeps them.
    full('full-license-not-ready', settled('uxp-license', NOT_READY),
         [composes(without(*BEHIND_LICENSE), 'False', ONE_NOT_READY),
          expected_uxp(),
          expected('upbound-runtime-config')]),
    # The rest is ready, only a status is empty.
    full('full-aks-without-status', settled('aks', status={}),
         [composes(without(*BEHIND_AKS), 'True',
                   less(SETTLED_STATUS, 'clusterName', 'nodes.currentVmSize'))]),
    full('full-k8gb-ip-without-status', settled('k8gb-ip', status={}),
         [composes(without(*BEHIND_PUBLIC_IP), 'True',
                   less(SETTLED_STATUS, 'k8gb.glueAddresses', 'k8gb.delegationRecord'))]),
    full('full-backup-identity-without-status', settled('backup-identity', status={}),
         [composes(without('backup-role'), 'True',
                   less(SETTLED_STATUS, 'backup.identityClientId')),
          expected('backup-sa', ('forProvider.manifest.metadata.annotations', {}))]),
    full('full-storage-account-without-status', settled('backup-storage-account', status={}),
         [composes(without('backup-role'), 'True', SETTLED_STATUS)]),
]
