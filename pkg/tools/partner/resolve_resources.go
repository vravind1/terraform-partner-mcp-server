// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"context"
	"encoding/json"
	"time"

	"github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-mcp-server/pkg/client"
	"github.com/hashicorp/terraform-mcp-server/pkg/partner"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	log "github.com/sirupsen/logrus"
)

// ResolveResources creates a tool to map partner IDs to Terraform addresses and fetch state
func ResolveResources(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("resolve_resources",
			mcp.WithDescription(`Resolve partner resource IDs to Terraform addresses and optionally fetch current state.

This tool takes a list of partner resource IDs and returns their corresponding
Terraform resource addresses along with current state information from HCP Terraform.

Use this tool to:
- Verify that your registered mappings are correct
- Get the current state of resources you're managing
- Understand the relationship between your resource IDs and Terraform resources`),
			mcp.WithTitleAnnotation("Resolve partner resources to Terraform addresses"),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithArray("partner_ids",
				mcp.Required(),
				mcp.Description("Array of partner resource IDs to resolve"),
			),
			mcp.WithBoolean("include_state",
				mcp.Description("Whether to fetch current Terraform state for each resource (default: true)"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return resolveResourcesHandler(ctx, req, logger)
		},
	}
}

// ResolveResourcesResponse is the response from resolve_resources
type ResolveResourcesResponse struct {
	Success  bool                       `json:"success"`
	Resolved []partner.ResolvedResource `json:"resolved"`
	NotFound []string                   `json:"not_found"`
}

func resolveResourcesHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	// Get session for registry access
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Get partner registry
	registry := client.GetPartnerRegistry(session.SessionID())
	if registry == nil {
		return ToolError(logger, "no partner registry found - register resources first", nil)
	}

	// Extract partner_ids array
	partnerIDsRaw, ok := request.GetArguments()["partner_ids"]
	if !ok {
		return ToolError(logger, "missing required input: partner_ids", nil)
	}

	partnerIDsJSON, err := json.Marshal(partnerIDsRaw)
	if err != nil {
		return ToolError(logger, "failed to parse partner_ids", err)
	}

	var partnerIDs []string
	if err := json.Unmarshal(partnerIDsJSON, &partnerIDs); err != nil {
		return ToolError(logger, "failed to parse partner_ids array", err)
	}

	if len(partnerIDs) == 0 {
		return ToolErrorf(logger, "partner_ids array is empty")
	}

	// Get include_state option (default true)
	includeState := request.GetBool("include_state", true)

	// Get TFE client if we need state
	var tfeClient *tfe.Client
	var stateParser *partner.StateParser
	if includeState {
		tfeClient, err = client.GetTfeClientFromContext(ctx, logger)
		if err != nil {
			logger.WithError(err).Warn("Could not get TFE client, proceeding without state")
		} else {
			stateParser = partner.NewStateParser(tfeClient)
		}
	}

	// Cache for workspace states to avoid fetching the same state multiple times
	stateCache := make(map[string]*partner.TerraformState)

	resolved := make([]partner.ResolvedResource, 0)
	notFound := make([]string, 0)

	for _, idStr := range partnerIDs {
		id := partner.PartnerResourceID(idStr)
		resource, found := registry.GetByPartnerID(id)
		if !found {
			notFound = append(notFound, idStr)
			continue
		}

		resolvedResource := partner.ResolvedResource{
			PartnerResource: *resource,
			LastUpdated:     time.Now(),
		}

		// Fetch state if requested and TFE client is available
		if includeState && stateParser != nil && tfeClient != nil {
			wsKey := resource.Workspace.Organization + "/" + resource.Workspace.Workspace

			// Check cache first
			state, ok := stateCache[wsKey]
			if !ok {
				var fetchErr error
				state, fetchErr = stateParser.FetchCurrentState(ctx, resource.Workspace)
				if fetchErr != nil {
					resolvedResource.StateError = fetchErr.Error()
				} else {
					stateCache[wsKey] = state
				}
			}

			if state != nil {
				resourceState, err := stateParser.GetResourceState(state, resource.TerraformAddress)
				if err != nil {
					resolvedResource.StateError = err.Error()
				} else {
					resolvedResource.CurrentState = resourceState
				}
			}
		}

		resolved = append(resolved, resolvedResource)
	}

	response := ResolveResourcesResponse{
		Success:  len(notFound) == 0,
		Resolved: resolved,
		NotFound: notFound,
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
