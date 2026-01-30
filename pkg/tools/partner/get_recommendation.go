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

// GetRecommendation creates a tool to get full details of a recommendation
func GetRecommendation(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("get_recommendation",
			mcp.WithDescription(`Get full details of a specific recommendation.

Returns complete information including:
- Title, description, and category
- All affected resources with their details
- Current and recommended configurations
- Remediation guidance and steps
- Estimated cost savings (if applicable)
- Terraform resource links (if configured)

Use list_recommendations to find recommendation IDs.`),
			mcp.WithTitleAnnotation("Get recommendation details"),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithString("recommendation_id",
				mcp.Required(),
				mcp.Description("ID of the recommendation to retrieve"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return getRecommendationHandler(ctx, req, logger)
		},
	}
}

// GetRecommendationResponse is the response from get_recommendation
type GetRecommendationResponse struct {
	Success        bool                   `json:"success"`
	Recommendation *partner.Recommendation `json:"recommendation"`
}

func getRecommendationHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Parse required parameters
	recommendationID, err := request.RequireString("recommendation_id")
	if err != nil {
		return ToolError(logger, "missing required input: recommendation_id", err)
	}

	// Get recommendation registry
	registry := client.GetOrCreateRecommendationRegistry(session.SessionID())

	// Get the recommendation
	recommendation := registry.Get(recommendationID)
	if recommendation == nil {
		return ToolErrorf(logger, "recommendation not found: %s", recommendationID)
	}

	response := GetRecommendationResponse{
		Success:        true,
		Recommendation: recommendation,
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
