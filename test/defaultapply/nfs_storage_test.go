// Copyright © 2025, SAS Institute Inc., Cary, NC, USA. All Rights Reserved.
// SPDX-License-Identifier: Apache-2.0

package defaultapply

import (
	"context"
	"os"
	"strings"
	"test/helpers"
	"testing"

	"github.com/Azure/azure-sdk-for-go/services/compute/mgmt/2019-07-01/compute"
	"github.com/Azure/go-autorest/autorest/to"
	"github.com/gruntwork-io/terratest/modules/azure"
	"github.com/gruntwork-io/terratest/modules/terraform"
	"github.com/stretchr/testify/assert"
)

// nfsExpectedMapperDevice is the device-mapper path for the RAID5 logical volume created by
// files/cloud-init/nfs/cloud-config. LVM escapes hyphens in VG/LV names by doubling them, so
// "data-vg01"/"data-lv01" map to "data--vg01-data--lv01" (NOT "data_vg01-data_lv01").
const nfsExpectedMapperDevice = "/dev/mapper/data--vg01-data--lv01"

// testApplyNFSStorage validates that cloud-init actually finished setting up the NFS storage inside
// the guest OS, rather than just checking that the Azure disk resources exist and are attached (see
// testApplyNFSDisks). cloud-init's runcmd module does not stop on the first failing command, so a
// broken RAID5/LVM assembly or a bad UUID lookup can leave "cloud-init status" reporting success while
// /export is never actually mounted - this is exactly the failure mode reported by EDU/GEL workshops.
// Since the NFS VM has no public IP by default, the checks are executed via the Azure Run Command API,
// which runs over the control plane and requires no network path to the VM.
func testApplyNFSStorage(t *testing.T, plan *terraform.PlanStruct) {
	resourceGroupName := helpers.RetrieveFromPlan(plan, "azurerm_resource_group.aks_rg[0]", "{$.name}")()
	nfsVmName := helpers.RetrieveFromPlan(plan, "module.nfs[0].azurerm_linux_virtual_machine.vm", "{$.name}")()
	subscriptionID := os.Getenv("TF_VAR_subscription_id")

	output, err := runNFSStorageValidationScript(nfsVmName, resourceGroupName, subscriptionID)
	if err != nil {
		t.Errorf("Error running NFS storage validation command: %s\n", err)
		return
	}

	tests := map[string]helpers.ApplyTestCase{
		"nfsCloudInitStatusTest": {
			Expected:       "CLOUDINIT_EXIT=0",
			Actual:         output,
			AssertFunction: assert.Contains,
			Message:        "cloud-init did not report a successful 'status --wait' on the NFS VM",
		},
		"nfsExportMountedTest": {
			Expected:       "EXPORT_MOUNTED=yes",
			Actual:         output,
			AssertFunction: assert.Contains,
			Message:        "/export is not mounted on the NFS VM",
		},
		"nfsExportDeviceTest": {
			Expected:       "EXPORT_DEVICE=" + nfsExpectedMapperDevice,
			Actual:         output,
			AssertFunction: assert.Contains,
			Message:        "/export is not backed by the expected RAID5/LVM device",
		},
		"nfsExportsConfiguredTest": {
			Expected:       "/export",
			Actual:         output,
			AssertFunction: assert.Contains,
			Message:        "exportfs does not list the /export path",
		},
		"nfsExportsOptionsTest": {
			Expected:       "no_root_squash",
			Actual:         output,
			AssertFunction: assert.Contains,
			Message:        "exportfs does not show the expected export options for /export",
		},
	}

	helpers.RunApplyTests(t, tests)
}

// runNFSStorageValidationScript executes a shell script on the NFS VM via the Azure Run Command API
// (az vm run-command / Microsoft.Compute/virtualMachines/runCommand) and returns its combined output.
func runNFSStorageValidationScript(vmName string, resourceGroupName string, subscriptionID string) (string, error) {
	vmClient, err := azure.GetVirtualMachineClientE(subscriptionID)
	if err != nil {
		return "", err
	}

	script := []string{
		// cloud-init status --wait blocks until cloud-init finishes (it may still be running right
		// after `terraform apply` returns, since that only waits for the Azure VM resource, not the
		// guest OS provisioning) and then reports whether it completed without a fatal error.
		"echo CLOUDINIT_EXIT=$(cloud-init status --wait >/tmp/cloud-init-status.log 2>&1; echo $?)",
		"cat /tmp/cloud-init-status.log",
		"if mountpoint -q /export; then echo EXPORT_MOUNTED=yes; else echo EXPORT_MOUNTED=no; fi",
		"echo EXPORT_DEVICE=$(findmnt -n -o SOURCE --target /export)",
		"exportfs -v",
	}

	ctx := context.Background()
	future, err := vmClient.RunCommand(ctx, resourceGroupName, vmName, compute.RunCommandInput{
		CommandID: to.StringPtr("RunShellScript"),
		Script:    &script,
	})
	if err != nil {
		return "", err
	}

	if err := future.WaitForCompletionRef(ctx, vmClient.Client); err != nil {
		return "", err
	}

	result, err := future.Result(*vmClient)
	if err != nil {
		return "", err
	}

	var output strings.Builder
	if result.Value != nil {
		for _, status := range *result.Value {
			if status.Message != nil {
				output.WriteString(*status.Message)
				output.WriteString("\n")
			}
		}
	}

	return output.String(), nil
}
