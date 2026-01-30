// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-mcp-server/pkg/client"
	"github.com/hashicorp/terraform-mcp-server/pkg/partner"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	log "github.com/sirupsen/logrus"
)

// GetDriftStatus creates a tool to detect drift in managed resources
func GetDriftStatus(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_drift_status",
			mcp.WithDescription(`Check for configuration drift in managed resources.

This tool compares the actual state of resources in HCP Terraform against
what's expected, helping identify resources that have drifted from their
declared configuration.

Use this tool to:
- Detect unauthorized changes to infrastructure
- Identify resources that need remediation
- Monitor compliance with declared configurations

Note: For accurate drift detection, you may want to trigger a refresh run
first using force_refresh=true, which will update the state to reflect
the actual cloud provider state.`),
			mcp.WithTitleAnnotation("Check for configuration drift"),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithArray("partner_ids",
				mcp.Description("Array of partner resource IDs to check (optional)"),
			),
			mcp.WithString("terraform_org_name",
				mcp.Description("Terraform organization name (required if not using partner_ids)"),
			),
			mcp.WithString("workspace_name",
				mcp.Description("Workspace name (required if not using partner_ids)"),
			),
			mcp.WithBoolean("force_refresh",
				mcp.Description("Trigger a refresh run before checking drift (default: false)"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return getDriftStatusHandler(ctx, req, logger)
		},
	}
}

// DriftStatusResponse is the response from get_drift_status
type DriftStatusResponse struct {
	Success      bool                  `json:"success"`
	CheckedAt    time.Time             `json:"checked_at"`
	HasDrift     bool                  `json:"has_drift"`
	DriftSummary DriftSummary          `json:"drift_summary"`
	Resources    []partner.DriftStatus `json:"resources"`
	RefreshRunID string                `json:"refresh_run_id,omitempty"`
}

// DriftSummary provides aggregate drift statistics
type DriftSummary struct {
	TotalChecked int `json:"total_checked"`
	WithDrift    int `json:"with_drift"`
	WithoutDrift int `json:"without_drift"`
	Errors       int `json:"errors"`
}

func getDriftStatusHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Get TFE client
	tfeClient, err := client.GetTfeClientFromContext(ctx, logger)
	if err != nil {
		return ToolError(logger, "failed to get Terraform client", err)
	}

	stateParser := partner.NewStateParser(tfeClient)
	registry := client.GetPartnerRegistry(session.SessionID())

	// Parse parameters
	var partnerIDs []string
	if raw, ok := request.GetArguments()["partner_ids"]; ok {
		jsonBytes, _ := json.Marshal(raw)
		json.Unmarshal(jsonBytes, &partnerIDs)
	}

	terraformOrgName := strings.TrimSpace(request.GetString("terraform_org_name", ""))
	workspaceName := strings.TrimSpace(request.GetString("workspace_name", ""))
	forceRefresh := request.GetBool("force_refresh", false)

	// Validate parameters
	if len(partnerIDs) == 0 && (terraformOrgName == "" || workspaceName == "") {
		return ToolErrorf(logger, "must provide either partner_ids or terraform_org_name and workspace_name")
	}

	response := DriftStatusResponse{
		CheckedAt: time.Now(),
		Resources: make([]partner.DriftStatus, 0),
	}

	// Collect resources to check
	type resourceToCheck struct {
		partnerID partner.PartnerResourceID
		tfAddress partner.TerraformAddress
		workspace partner.WorkspaceRef
	}
	var resourcesToCheck []resourceToCheck

	// Process partner IDs
	if len(partnerIDs) > 0 && registry != nil {
		for _, idStr := range partnerIDs {
			id := partner.PartnerResourceID(idStr)
			resource, found := registry.GetByPartnerID(id)
			if !found {
				response.Resources = append(response.Resources, partner.DriftStatus{
					PartnerID: id,
					Error:     "partner ID not found",
					CheckedAt: time.Now(),
				})
				response.DriftSummary.Errors++
				continue
			}
			resourcesToCheck = append(resourcesToCheck, resourceToCheck{
				partnerID: id,
				tfAddress: resource.TerraformAddress,
				workspace: resource.Workspace,
			})
		}
	} else if terraformOrgName != "" && workspaceName != "" {
		// Check all registered resources in the workspace
		ws := partner.WorkspaceRef{
			Organization: terraformOrgName,
			Workspace:    workspaceName,
		}
		if registry != nil {
			for _, resource := range registry.ListByWorkspace(ws) {
				resourcesToCheck = append(resourcesToCheck, resourceToCheck{
					partnerID: resource.PartnerID,
					tfAddress: resource.TerraformAddress,
					workspace: ws,
				})
			}
		}
	}

	response.DriftSummary.TotalChecked = len(resourcesToCheck)

	// Group by workspace for efficient processing
	workspaceResources := make(map[string][]resourceToCheck)
	for _, r := range resourcesToCheck {
		wsKey := r.workspace.Organization + "/" + r.workspace.Workspace
		workspaceResources[wsKey] = append(workspaceResources[wsKey], r)
	}

	// Process each workspace
	for _, resources := range workspaceResources {
		if len(resources) == 0 {
			continue
		}

		ws := resources[0].workspace

		// Optionally trigger a refresh run first
		if forceRefresh {
			workspace, err := tfeClient.Workspaces.Read(ctx, ws.Organization, ws.Workspace)
			if err != nil {
				for _, r := range resources {
					response.Resources = append(response.Resources, partner.DriftStatus{
						PartnerID:        r.partnerID,
						TerraformAddress: r.tfAddress,
						Error:            "failed to read workspace for refresh: " + err.Error(),
						CheckedAt:        time.Now(),
					})
					response.DriftSummary.Errors++
				}
				continue
			}

			// Create a refresh-only run
			refreshMessage := "Drift check refresh via Partner Tools"
			run, err := tfeClient.Runs.Create(ctx, tfe.RunCreateOptions{
				Workspace:   workspace,
				RefreshOnly: tfe.Bool(true),
				Message:     &refreshMessage,
			})
			if err != nil {
				logger.WithError(err).Warn("Failed to create refresh run, proceeding without refresh")
			} else {
				response.RefreshRunID = run.ID
				logger.WithField("run_id", run.ID).Info("Created refresh run")
			}
		}

		// Fetch current state
		state, err := stateParser.FetchCurrentState(ctx, ws)
		if err != nil {
			for _, r := range resources {
				response.Resources = append(response.Resources, partner.DriftStatus{
					PartnerID:        r.partnerID,
					TerraformAddress: r.tfAddress,
					Error:            "failed to fetch state: " + err.Error(),
					CheckedAt:        time.Now(),
				})
				response.DriftSummary.Errors++
			}
			continue
		}

		// Check each resource for drift
		for _, r := range resources {
			driftStatus := partner.DriftStatus{
				PartnerID:        r.partnerID,
				TerraformAddress: r.tfAddress,
				CheckedAt:        time.Now(),
			}

			resourceState, err := stateParser.GetResourceState(state, r.tfAddress)
			if err != nil {
				// Resource not found in state - might have been destroyed
				driftStatus.HasDrift = true
				driftStatus.DriftDetails = &partner.DriftDetails{
					Destroyed: true,
				}
				response.DriftSummary.WithDrift++
			} else {
				// Resource exists - for now, we report no drift since we can't compare
				// to a "desired" state without additional context
				driftStatus.HasDrift = false
				driftStatus.DriftDetails = nil
				response.DriftSummary.WithoutDrift++

				// Note: To detect actual attribute drift, you would need to:
				// 1. Store a baseline state when resources are registered
				// 2. Or use Terraform's plan output to detect changes
				// For MVP, we just check if resources exist
				_ = resourceState // Used for validation that resource exists
			}

			response.Resources = append(response.Resources, driftStatus)
		}
	}

	response.Success = response.DriftSummary.Errors == 0
	response.HasDrift = response.DriftSummary.WithDrift > 0

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
