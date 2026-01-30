// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-mcp-server/pkg/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	log "github.com/sirupsen/logrus"
)

// ApplyRemediation creates a tool to apply remediation changes
// This tool requires ENABLE_TF_OPERATIONS=true to be registered
func ApplyRemediation(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("apply_remediation",
			mcp.WithDescription(`Apply remediation changes to bring resources into compliance.

This tool applies a previously planned Terraform run. It requires explicit
confirmation to proceed, ensuring that changes are intentional.

IMPORTANT: This tool performs destructive operations and requires:
1. A valid run_id from a previous preview_remediation call
2. The run must be in a "planned" or similar confirmable state
3. The confirm parameter must be set to true

Use this tool after reviewing the plan from preview_remediation to
actually apply the infrastructure changes.`),
			mcp.WithTitleAnnotation("Apply remediation changes"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(true),
			mcp.WithString("run_id",
				mcp.Required(),
				mcp.Description("ID of the planned run to apply"),
			),
			mcp.WithBoolean("confirm",
				mcp.Required(),
				mcp.Description("Must be true to apply changes - explicit confirmation required"),
			),
			mcp.WithString("comment",
				mcp.Description("Optional comment for the apply action"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return applyRemediationHandler(ctx, req, logger)
		},
	}
}

// ApplyRemediationResponse is the response from apply_remediation
type ApplyRemediationResponse struct {
	Success   bool      `json:"success"`
	RunID     string    `json:"run_id"`
	RunURL    string    `json:"run_url"`
	Status    string    `json:"status"`
	Message   string    `json:"message"`
	AppliedAt time.Time `json:"applied_at,omitempty"`
}

func applyRemediationHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Get TFE client
	tfeClient, err := client.GetTfeClientFromContext(ctx, logger)
	if err != nil {
		return ToolError(logger, "failed to get Terraform client", err)
	}

	// Parse required parameters
	runID, err := request.RequireString("run_id")
	if err != nil {
		return ToolError(logger, "missing required input: run_id", err)
	}
	runID = strings.TrimSpace(runID)

	// Check confirmation
	confirm := request.GetBool("confirm", false)
	if !confirm {
		return ToolErrorf(logger, "Confirmation required. Set 'confirm' to true to apply remediation changes. This action will modify infrastructure.")
	}

	// Get optional comment
	comment := request.GetString("comment", "Applied via Partner Tools")

	// Get the run to verify its state and get workspace info
	run, err := tfeClient.Runs.Read(ctx, runID)
	if err != nil {
		return ToolErrorf(logger, "failed to read run '%s': %v", runID, err)
	}

	// Verify run is in an applyable state
	applyableStates := map[tfe.RunStatus]bool{
		tfe.RunPlanned:            true,
		tfe.RunPlannedAndFinished: true,
		tfe.RunCostEstimated:      true,
		tfe.RunPolicyChecked:      true,
		tfe.RunPolicyOverride:     true,
		tfe.RunConfirmed:          true,
	}

	if !applyableStates[run.Status] {
		return ToolErrorf(logger, "run '%s' is in state '%s' and cannot be applied. Run must be in a confirmable state (e.g., planned, policy_checked)", runID, run.Status)
	}

	// Check if this is a plan-only run
	if run.PlanOnly {
		return ToolErrorf(logger, "run '%s' was created as plan-only and cannot be applied. Create a new run with preview_remediation or use create_run directly", runID)
	}

	// Apply the run
	err = tfeClient.Runs.Apply(ctx, runID, tfe.RunApplyOptions{
		Comment: &comment,
	})
	if err != nil {
		return ToolErrorf(logger, "failed to apply run '%s': %v", runID, err)
	}

	// Build run URL
	runURL := ""
	if run.Workspace != nil {
		orgName := ""
		wsName := ""
		if run.Workspace.Organization != nil {
			orgName = run.Workspace.Organization.Name
		}
		wsName = run.Workspace.Name
		if orgName != "" && wsName != "" {
			runURL = fmt.Sprintf("https://app.terraform.io/app/%s/workspaces/%s/runs/%s",
				orgName, wsName, runID)
		}
	}

	response := ApplyRemediationResponse{
		Success:   true,
		RunID:     runID,
		RunURL:    runURL,
		Status:    "applying",
		Message:   "Remediation apply initiated. Use get_run_details to monitor progress.",
		AppliedAt: time.Now(),
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}

// ApplyRemediationSafe is a safer version that creates a new non-plan-only run
func ApplyRemediationSafe(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("apply_remediation",
			mcp.WithDescription(`Apply remediation by creating and applying a new run.

This tool creates a new Terraform run that will plan and then apply changes.
Use this when you want to remediate resources and have reviewed the expected
changes via preview_remediation.

Requires explicit confirmation to proceed.`),
			mcp.WithTitleAnnotation("Apply remediation changes"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(true),
			mcp.WithString("terraform_org_name",
				mcp.Required(),
				mcp.Description("Terraform organization name"),
			),
			mcp.WithString("workspace_name",
				mcp.Required(),
				mcp.Description("Workspace name"),
			),
			mcp.WithBoolean("confirm",
				mcp.Required(),
				mcp.Description("Must be true to apply changes - explicit confirmation required"),
			),
			mcp.WithBoolean("auto_apply",
				mcp.Description("Auto-apply after successful plan (default: false, requires manual confirmation)"),
			),
			mcp.WithString("message",
				mcp.Description("Message for the run"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return applyRemediationSafeHandler(ctx, req, logger)
		},
	}
}

func applyRemediationSafeHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Get TFE client
	tfeClient, err := client.GetTfeClientFromContext(ctx, logger)
	if err != nil {
		return ToolError(logger, "failed to get Terraform client", err)
	}

	// Parse required parameters
	terraformOrgName, err := request.RequireString("terraform_org_name")
	if err != nil {
		return ToolError(logger, "missing required input: terraform_org_name", err)
	}
	terraformOrgName = strings.TrimSpace(terraformOrgName)

	workspaceName, err := request.RequireString("workspace_name")
	if err != nil {
		return ToolError(logger, "missing required input: workspace_name", err)
	}
	workspaceName = strings.TrimSpace(workspaceName)

	// Check confirmation
	confirm := request.GetBool("confirm", false)
	if !confirm {
		return ToolErrorf(logger, "Confirmation required. Set 'confirm' to true to apply remediation changes.")
	}

	autoApply := request.GetBool("auto_apply", false)
	message := request.GetString("message", "Remediation apply via Partner Tools")

	// Get workspace
	workspace, err := tfeClient.Workspaces.Read(ctx, terraformOrgName, workspaceName)
	if err != nil {
		return ToolErrorf(logger, "workspace '%s' not found in org '%s': %v", workspaceName, terraformOrgName, err)
	}

	// Create the run
	options := tfe.RunCreateOptions{
		Workspace: workspace,
		AutoApply: tfe.Bool(autoApply),
		Message:   &message,
	}

	run, err := tfeClient.Runs.Create(ctx, options)
	if err != nil {
		return ToolError(logger, "failed to create run", err)
	}

	runURL := fmt.Sprintf("https://app.terraform.io/app/%s/workspaces/%s/runs/%s",
		terraformOrgName, workspaceName, run.ID)

	statusMsg := "Run created. Plan will execute first."
	if autoApply {
		statusMsg = "Run created with auto-apply. Changes will be applied automatically after successful plan."
	} else {
		statusMsg = "Run created. After plan completes, use apply_remediation with the run_id to apply."
	}

	response := ApplyRemediationResponse{
		Success:   true,
		RunID:     run.ID,
		RunURL:    runURL,
		Status:    string(run.Status),
		Message:   statusMsg,
		AppliedAt: time.Now(),
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
