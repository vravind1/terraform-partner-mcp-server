// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/hashicorp/terraform-mcp-server/pkg/client"
	"github.com/hashicorp/terraform-mcp-server/pkg/partner"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	log "github.com/sirupsen/logrus"
)

// GetResourceState creates a tool to get detailed Terraform state for resources
func GetResourceState(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_resource_state",
			mcp.WithDescription(`Get detailed Terraform state for specific resources.

This tool retrieves the full state information for resources, including all attributes,
dependencies, and metadata. You can query by partner IDs (if registered) or directly
by Terraform addresses.

Use this tool to:
- Inspect the current configuration of managed resources
- Debug issues by examining resource attributes
- Understand resource dependencies`),
			mcp.WithTitleAnnotation("Get detailed resource state"),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithArray("partner_ids",
				mcp.Description("Array of partner resource IDs to query (optional)"),
			),
			mcp.WithString("terraform_org_name",
				mcp.Description("Terraform organization name (required if using terraform_addresses)"),
			),
			mcp.WithString("workspace_name",
				mcp.Description("Workspace name (required if using terraform_addresses)"),
			),
			mcp.WithArray("terraform_addresses",
				mcp.Description("Array of Terraform resource addresses to query (optional)"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return getResourceStateHandler(ctx, req, logger)
		},
	}
}

// ResourceStateResponse is the response from get_resource_state
type ResourceStateResponse struct {
	Success      bool                         `json:"success"`
	Resources    []ResourceStateWithPartnerID `json:"resources"`
	StateVersion *StateVersionInfo            `json:"state_version,omitempty"`
	Errors       []string                     `json:"errors,omitempty"`
}

// ResourceStateWithPartnerID includes partner ID if available
type ResourceStateWithPartnerID struct {
	PartnerID *partner.PartnerResourceID `json:"partner_id,omitempty"`
	partner.ResourceState
}

// StateVersionInfo contains metadata about the state
type StateVersionInfo struct {
	Serial           int64  `json:"serial"`
	TerraformVersion string `json:"terraform_version"`
}

func getResourceStateHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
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

	var terraformAddresses []string
	if raw, ok := request.GetArguments()["terraform_addresses"]; ok {
		jsonBytes, _ := json.Marshal(raw)
		json.Unmarshal(jsonBytes, &terraformAddresses)
	}

	// Validate we have something to query
	if len(partnerIDs) == 0 && len(terraformAddresses) == 0 {
		return ToolErrorf(logger, "must provide either partner_ids or terraform_addresses")
	}

	// If querying by TF addresses, need workspace info
	if len(terraformAddresses) > 0 && (terraformOrgName == "" || workspaceName == "") {
		return ToolErrorf(logger, "terraform_org_name and workspace_name required when using terraform_addresses")
	}

	resources := make([]ResourceStateWithPartnerID, 0)
	errors := make([]string, 0)
	var stateVersion *StateVersionInfo

	// Process partner IDs first
	if len(partnerIDs) > 0 && registry != nil {
		// Group by workspace for efficient state fetching
		workspaceResources := make(map[string][]*partner.PartnerResource)
		for _, idStr := range partnerIDs {
			id := partner.PartnerResourceID(idStr)
			resource, found := registry.GetByPartnerID(id)
			if !found {
				errors = append(errors, "partner ID not found: "+idStr)
				continue
			}
			wsKey := resource.Workspace.Organization + "/" + resource.Workspace.Workspace
			workspaceResources[wsKey] = append(workspaceResources[wsKey], resource)
		}

		// Fetch state for each workspace
		for _, partnerResources := range workspaceResources {
			if len(partnerResources) == 0 {
				continue
			}
			ws := partnerResources[0].Workspace
			state, err := stateParser.FetchCurrentState(ctx, ws)
			if err != nil {
				errors = append(errors, "failed to fetch state for "+ws.Organization+"/"+ws.Workspace+": "+err.Error())
				continue
			}

			if stateVersion == nil {
				stateVersion = &StateVersionInfo{
					Serial:           state.Serial,
					TerraformVersion: state.TerraformVersion,
				}
			}

			for _, pr := range partnerResources {
				resourceState, err := stateParser.GetResourceState(state, pr.TerraformAddress)
				if err != nil {
					errors = append(errors, "resource not found: "+string(pr.TerraformAddress)+": "+err.Error())
					continue
				}
				pid := pr.PartnerID
				resources = append(resources, ResourceStateWithPartnerID{
					PartnerID:     &pid,
					ResourceState: *resourceState,
				})
			}
		}
	}

	// Process Terraform addresses
	if len(terraformAddresses) > 0 {
		ws := partner.WorkspaceRef{
			Organization: terraformOrgName,
			Workspace:    workspaceName,
		}
		state, err := stateParser.FetchCurrentState(ctx, ws)
		if err != nil {
			return ToolError(logger, "failed to fetch state", err)
		}

		if stateVersion == nil {
			stateVersion = &StateVersionInfo{
				Serial:           state.Serial,
				TerraformVersion: state.TerraformVersion,
			}
		}

		for _, addrStr := range terraformAddresses {
			addr := partner.TerraformAddress(addrStr)
			resourceState, err := stateParser.GetResourceState(state, addr)
			if err != nil {
				errors = append(errors, "resource not found: "+addrStr+": "+err.Error())
				continue
			}

			// Check if this address is registered with a partner ID
			var partnerID *partner.PartnerResourceID
			if registry != nil {
				if pr, found := registry.GetByTerraformAddress(ws, addr); found {
					partnerID = &pr.PartnerID
				}
			}

			resources = append(resources, ResourceStateWithPartnerID{
				PartnerID:     partnerID,
				ResourceState: *resourceState,
			})
		}
	}

	response := ResourceStateResponse{
		Success:      len(errors) == 0,
		Resources:    resources,
		StateVersion: stateVersion,
		Errors:       errors,
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
