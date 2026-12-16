# Troubleshooting

- [Troubleshooting](#troubleshooting)
  - [Kubernetes Version is not supported in Azure region](#kubernetes-version-is-not-supported-in-azure-region)
  - [Failure to delete AKS Node Pool](#failure-to-delete-aks-node-pool)
  - [Import Azure Resource into Terraform state](#import-azure-resource-into-terraform-state)
  - [Not able to access AKS with kubectl](#not-able-to-access-aks-with-kubectl)
  - [Azure NetApp Files creation fails](#azure-netapp-files-creation-fails)
  - [Azure NetApp NFSv3 volume file lock issue](#azure-netapp-nfsv3-volume-file-lock-issue)
  - [Data disk attachment fails with ConflictingConcurrentWriteNotAllowed](#data-disk-attachment-fails-with-conflictingconcurrentwritenotallowed)

##  Kubernetes Version is not supported in Azure region
```bash
Error: creating Managed Kubernetes Cluster "viya-tst-aks" (Resource Group "viya-tst-rg"): containerservice.ManagedClustersClient#CreateOrUpdate: Failure sending request: StatusCode=0 -- Original Error: Code="AgentPoolK8sVersionNotSupported" Message="Version 1.18.14 is not supported in this region. Please use [az aks get-versions] command to get the supported version list in this region. For more information, please check https://aka.ms/supported-version-list"

  on modules/azure_aks/main.tf line 2, in resource "azurerm_kubernetes_cluster" "aks":
   2: resource "azurerm_kubernetes_cluster" "aks" {
```
### Resolution:
Run this Azure CLI command to get the supported Kubernetes versions in your Azure region and use value for `kubernetes_version` variable in input tfvars.
```bash
az aks get-versions --location <YOUR_AZURE_LOCATION> --output table 
```

## Failure to delete AKS Node Pool

There is a bug that has no real owner at this time that sometimes requires one to run the `terraform destroy` command twice before all resources are removed from terraform.

Here is a sample of the error:

```bash
Error: waiting for the deletion of Node Pool "stateful" (Managed Kubernetes Cluster "viya-tst1-aks" / Resource Group "viya-tst1-rg"): Code="Canceled" Message="The operation was overriden and canceled by a later operation REDACTED."
```

## Import Azure Resource into Terraform state

```bash
Error: A resource with the ID "/subscriptions/REDACTED/resourcegroups/viya-tst-rg/providers/Microsoft.ContainerService/managedClusters/viya-tst-aks/agentPools/stateless" already exists - to be managed via Terraform this resource needs to be imported into the State. Please see the resource documentation for "azurerm_kubernetes_cluster_node_pool" for more information.
```

### Resolution:

```bash
terraform import -var-file=sample-input.tfvars -state=terraform.tfstate module.node_pools[\"stateless\"].azurerm_kubernetes_cluster_node_pool.autoscale_node_pool[0] "/subscriptions/REDACTED/resourceGroups/viya-tst-rg/providers/Microsoft.ContainerService/managedClusters/viya-tst-aks/agentPools/stateless"
```

## Not able to access AKS with kubectl

```bash
Error: authorization.RoleAssignmentsClient#Create: Failure responding to request: StatusCode=403 -- Original Error: autorest/azure: Service returned an error. Status=403 Code="AuthorizationFailed" Message="The client 'REDACTED' with object id 'REDACTED' does not have authorization to perform action 'Microsoft.Authorization/roleAssignments/write' over scope '/subscriptions/REDACTED/resourceGroups/viya-tst-rg/providers/Microsoft.ContainerRegistry/registries/viyatstacr/providers/Microsoft.Authorization/roleAssignments/REDACTED' or the scope is invalid. If access was recently granted, please refresh your credentials."

  on modules/azurerm_container_registry/main.tf line 18, in resource "azurerm_role_assignment" "acr":
  18: resource "azurerm_role_assignment" "acr" {
```

### Resolution:
Check values of environment variables - `ARM_* and TF_*`

## Azure NetApp Files creation fails

```bash
Error: Error creating NetApp Account "sse-vdsdp-ha1-netappaccount" (Resource Group "sse-vdsdp-ha1-rg"): netappre sending request: StatusCode=404 -- Original Error: Code="InvalidResourceType" Message="The resource type cocrosoft.NetApp' for api version '2019-10-01'."


  on modules/azurerm_netapp/main.tf line 29, in resource "azurerm_netapp_account" "anf":
  29: resource "azurerm_netapp_account" "anf" {
 ```

 ### Resolution:
 Check your Azure Subscription has been granted access to Azure NetApp Files service: [Azure Netapp Quickstart](https://docs.microsoft.com/en-us/azure/azure-netapp-files/azure-netapp-files-quickstart-set-up-account-create-volumes?tabs=azure-portal#before-you-begin)


## Azure NetApp NFSv3 volume file lock issue
In event of SAS Viya Platform deployment shutdown on an AKS cluster with Azure NetApp NFSv3 volume, the file locks persist and `sas-consul-server` cannot access raft.db until the file locks are broken. 

### Resolution:
There are two options to avoid this issue:

1. Break the file locks from Azure Portal. For details see [Troubleshoot file locks on an Azure NetApp Files volume](https://learn.microsoft.com/en-us/azure/azure-netapp-files/troubleshoot-file-locks).

2. Use Azure NetApp NFS volume version 4.1. Update to the latest version of `sassoftware/viya4-iac-azure` to use NFSv4.1 by default. If you are using sassoftware/viya4-iac-azure's release v7.2.0 or before, then add the variable `netapp_protocols` to your terraform.tfvars to switch to NFSv4.1.

   **Note:** Changing this on existing cluster will result in data loss.
   
   Example:
   ```bash
   # Storage HA
   storage_type = "ha"
   netapp_protocols = ["NFSv4.1"]
   ``` 

## Data disk attachment fails with ConflictingConcurrentWriteNotAllowed

```bash
Error: creating/attaching Managed Disk "prefix-nfs-disk04" (Virtual Machine Name: "prefix-nfs-vm"): performing CreateOrUpdate: unexpected status 409 (409 Conflict) with error: ConflictingConcurrentWriteNotAllowed: The operation was interrupted by a conflicting concurrent write on the same entity. Please retry later.

  with module.nfs[0].azurerm_virtual_machine_data_disk_attachment.vm_data_disk_attach[3],
  on modules/azurerm_vm/main.tf line 50, in resource "azurerm_virtual_machine_data_disk_attachment" "vm_data_disk_attach":
  50: resource "azurerm_virtual_machine_data_disk_attachment" "vm_data_disk_attach" {
```

### Cause:

The NFS VM's 4 data disks (`modules/azurerm_vm/main.tf`) are each attached with a separate `azurerm_virtual_machine_data_disk_attachment` resource. Attaching a data disk is implemented by Azure as an update to the Virtual Machine resource itself, so when Terraform's default parallelism (10) lets multiple disk attachments run at the same time against the *same* VM, the Azure Resource Manager API rejects all but one of the simultaneous writes with a `409 ConflictingConcurrentWriteNotAllowed`. This is a known limitation of the Azure API/azurerm provider combination (not specific to this module) that also affects other resources which share a single parent resource (e.g. NICs, subnets). Terraform does not automatically retry this error.

### Resolution:

1. Simply re-running `terraform apply` (or re-running the pipeline) usually succeeds, since the disks that were already attached are recorded in state and only the failed attachment(s) need to be retried.
2. To avoid the conflict altogether, reduce the parallelism Terraform uses so fewer operations run concurrently, e.g.:
   ```bash
   terraform apply -parallelism=4 -var-file=sample-input.tfvars
   ```
   or, when running via the `viya4-iac-azure` Docker image, set the equivalent environment variable so it doesn't need to be added to every command:
   ```bash
   export TF_CLI_ARGS_apply="-parallelism=4"
   ```
