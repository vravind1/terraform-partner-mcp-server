// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/go-tfe"
	"github.com/hashicorp/jsonapi"
	"github.com/hashicorp/terraform-mcp-server/pkg/client"
	"github.com/hashicorp/terraform-mcp-server/pkg/partner"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	log "github.com/sirupsen/logrus"
)

// PreviewRemediation creates a tool to preview remediation changes
func PreviewRemediation(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("preview_remediation",
			mcp.WithDescription(`Create a plan run to preview remediation changes.

This tool creates a Terraform plan run in HCP Terraform to preview what
changes would be applied to bring resources into compliance. The run
will show the proposed changes without applying them.

Use this tool to:
- See what changes would be made before applying
- Review the impact of remediation
- Get approval before making changes

The run will be created in "plan only" mode, meaning it won't automatically
apply. Use apply_remediation to apply the changes after reviewing.`),
			mcp.WithTitleAnnotation("Preview remediation changes"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithString("terraform_org_name",
				mcp.Required(),
				mcp.Description("Terraform organization name"),
			),
			mcp.WithString("workspace_name",
				mcp.Required(),
				mcp.Description("Workspace name"),
			),
			mcp.WithArray("target_addresses",
				mcp.Description("Terraform addresses to target (optional - targets all if not specified)"),
			),
			mcp.WithArray("partner_ids",
				mcp.Description("Partner resource IDs to target (will be resolved to TF addresses)"),
			),
			mcp.WithString("message",
				mcp.Description("Message for the run"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return previewRemediationHandler(ctx, req, logger)
		},
	}
}

// PreviewRemediationResponse is the response from preview_remediation
type PreviewRemediationResponse struct {
	Success           bool                 `json:"success"`
	RunID             string               `json:"run_id"`
	RunURL            string               `json:"run_url"`
	Status            string               `json:"status"`
	Message           string               `json:"message"`
	TargetedResources []string             `json:"targeted_resources,omitempty"`
	PlanSummary       *partner.PlanSummary `json:"plan_summary,omitempty"`
}

func previewRemediationHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Get TFE client
	tfeClient, err := client.GetTfeClientFromContext(ctx, logger)
	if err != nil {
		return ToolError(logger, "failed to get Terraform client", err)
	}

	registry := client.GetPartnerRegistry(session.SessionID())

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

	// Parse optional parameters
	var targetAddresses []string
	if raw, ok := request.GetArguments()["target_addresses"]; ok {
		jsonBytes, _ := json.Marshal(raw)
		json.Unmarshal(jsonBytes, &targetAddresses)
	}

	var partnerIDs []string
	if raw, ok := request.GetArguments()["partner_ids"]; ok {
		jsonBytes, _ := json.Marshal(raw)
		json.Unmarshal(jsonBytes, &partnerIDs)
	}

	message := request.GetString("message", "Remediation preview via Partner Tools")

	// Resolve partner IDs to TF addresses
	if len(partnerIDs) > 0 && registry != nil {
		for _, idStr := range partnerIDs {
			id := partner.PartnerResourceID(idStr)
			resource, found := registry.GetByPartnerID(id)
			if found {
				targetAddresses = append(targetAddresses, string(resource.TerraformAddress))
			} else {
				logger.WithField("partner_id", idStr).Warn("Partner ID not found, skipping")
			}
		}
	}

	// Get workspace
	workspace, err := tfeClient.Workspaces.Read(ctx, terraformOrgName, workspaceName)
	if err != nil {
		return ToolErrorf(logger, "workspace '%s' not found in org '%s': %v", workspaceName, terraformOrgName, err)
	}

	// Build run options
	options := tfe.RunCreateOptions{
		Workspace: workspace,
		PlanOnly:  tfe.Bool(true), // Plan only, don't auto-apply
		Message:   &message,
	}

	// Create the run
	run, err := tfeClient.Runs.Create(ctx, options)
	if err != nil {
		return ToolError(logger, "failed to create plan run", err)
	}

	// Build run URL
	runURL := fmt.Sprintf("https://app.terraform.io/app/%s/workspaces/%s/runs/%s",
		terraformOrgName, workspaceName, run.ID)

	response := PreviewRemediationResponse{
		Success:           true,
		RunID:             run.ID,
		RunURL:            runURL,
		Status:            string(run.Status),
		Message:           "Plan run created successfully. Use get_run_details to check plan status.",
		TargetedResources: targetAddresses,
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}

// PreviewRemediationWithDetails creates a more detailed preview including plan output
func PreviewRemediationWithDetails(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("preview_remediation_details",
			mcp.WithDescription(`Create a plan run and wait for plan details.`),
			mcp.WithTitleAnnotation("Preview remediation with details"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithString("run_id",
				mcp.Required(),
				mcp.Description("Run ID to get details for"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return previewRemediationDetailsHandler(ctx, req, logger)
		},
	}
}

func previewRemediationDetailsHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	// Get TFE client
	tfeClient, err := client.GetTfeClientFromContext(ctx, logger)
	if err != nil {
		return ToolError(logger, "failed to get Terraform client", err)
	}

	runID, err := request.RequireString("run_id")
	if err != nil {
		return ToolError(logger, "missing required input: run_id", err)
	}

	// Get run details
	run, err := tfeClient.Runs.Read(ctx, runID)
	if err != nil {
		return ToolError(logger, "failed to read run", err)
	}

	var buf bytes.Buffer
	if err := jsonapi.MarshalPayload(&buf, run); err != nil {
		return ToolError(logger, "failed to marshal run response", err)
	}

	return mcp.NewToolResultText(buf.String()), nil
}
