// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-mcp-server/pkg/client"
	"github.com/hashicorp/terraform-mcp-server/pkg/partner"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	log "github.com/sirupsen/logrus"
)

// LinkRecommendationResource creates a tool to link a recommendation's affected resource to Terraform
func LinkRecommendationResource(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("link_recommendation_resource",
			mcp.WithDescription(`Link a recommendation's affected resource to a Terraform resource.

This tool maps a cloud resource from a recommendation to its corresponding
Terraform resource address in HCP Terraform. Once linked, you can use
remediate_recommendation to preview and apply fixes.

Use get_recommendation to see affected resources and their indices.`),
			mcp.WithTitleAnnotation("Link recommendation to Terraform"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithString("recommendation_id",
				mcp.Required(),
				mcp.Description("ID of the recommendation"),
			),
			mcp.WithNumber("resource_index",
				mcp.Required(),
				mcp.Description("Index of the affected resource (0-based)"),
			),
			mcp.WithString("terraform_org_name",
				mcp.Required(),
				mcp.Description("Terraform organization name"),
			),
			mcp.WithString("workspace_name",
				mcp.Required(),
				mcp.Description("Terraform workspace name"),
			),
			mcp.WithString("terraform_address",
				mcp.Required(),
				mcp.Description("Terraform resource address (e.g., aws_instance.web)"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return linkRecommendationResourceHandler(ctx, req, logger)
		},
	}
}

// LinkRecommendationResourceResponse is the response from link_recommendation_resource
type LinkRecommendationResourceResponse struct {
	Success          bool                       `json:"success"`
	RecommendationID string                     `json:"recommendation_id"`
	ResourceIndex    int                        `json:"resource_index"`
	CloudResourceID  string                     `json:"cloud_resource_id"`
	TerraformAddress partner.TerraformAddress   `json:"terraform_address"`
	Workspace        partner.WorkspaceRef       `json:"workspace"`
	Message          string                     `json:"message"`
}

func linkRecommendationResourceHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Parse required parameters
	recommendationID, err := request.RequireString("recommendation_id")
	if err != nil {
		return ToolError(logger, "missing required input: recommendation_id", err)
	}

	resourceIndexRaw, ok := request.GetArguments()["resource_index"]
	if !ok {
		return ToolErrorf(logger, "missing required input: resource_index")
	}
	resourceIndex := 0
	switch v := resourceIndexRaw.(type) {
	case float64:
		resourceIndex = int(v)
	case int:
		resourceIndex = v
	default:
		return ToolErrorf(logger, "invalid resource_index type")
	}

	terraformOrgName, err := request.RequireString("terraform_org_name")
	if err != nil {
		return ToolError(logger, "missing required input: terraform_org_name", err)
	}

	workspaceName, err := request.RequireString("workspace_name")
	if err != nil {
		return ToolError(logger, "missing required input: workspace_name", err)
	}

	terraformAddress, err := request.RequireString("terraform_address")
	if err != nil {
		return ToolError(logger, "missing required input: terraform_address", err)
	}

	// Get recommendation registry
	registry := client.GetOrCreateRecommendationRegistry(session.SessionID())

	// Get the recommendation first to validate and get resource info
	recommendation := registry.Get(recommendationID)
	if recommendation == nil {
		return ToolErrorf(logger, "recommendation not found: %s", recommendationID)
	}

	if resourceIndex >= len(recommendation.AffectedResources) {
		return ToolErrorf(logger, "resource_index %d out of range (recommendation has %d resources)",
			resourceIndex, len(recommendation.AffectedResources))
	}

	cloudResourceID := recommendation.AffectedResources[resourceIndex].CloudResourceID

	// Create workspace reference
	ws := partner.WorkspaceRef{
		Organization: terraformOrgName,
		Workspace:    workspaceName,
	}

	// Link the resource
	err = registry.LinkToTerraform(recommendationID, resourceIndex, ws, partner.TerraformAddress(terraformAddress))
	if err != nil {
		return ToolError(logger, "failed to link resource", err)
	}

	response := LinkRecommendationResourceResponse{
		Success:          true,
		RecommendationID: recommendationID,
		ResourceIndex:    resourceIndex,
		CloudResourceID:  cloudResourceID,
		TerraformAddress: partner.TerraformAddress(terraformAddress),
		Workspace:        ws,
		Message:          "Resource linked successfully. Use remediate_recommendation to preview and apply fixes.",
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
