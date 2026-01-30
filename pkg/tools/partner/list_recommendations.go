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

// ListRecommendations creates a tool to list and filter recommendations
func ListRecommendations(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("list_recommendations",
			mcp.WithDescription(`List and filter recommendations from synced sources.

Filter recommendations by:
- source_id: Filter by recommendation source
- category: security, cost_optimization, performance, fault_tolerance, compliance
- severity: critical, high, medium, low, info
- status: open, in_progress, resolved, suppressed
- managed_only: Only show recommendations for resources managed by HCP Terraform

IMPORTANT: Use managed_only=true to see only actionable recommendations.
Recommendations for unmanaged resources cannot be remediated through HCP Terraform.

Workflow:
1. sync_recommendations - fetch from AWS
2. link_recommendation_resource - link cloud resources to Terraform addresses
3. list_recommendations(managed_only=true) - see actionable recommendations
4. remediate_recommendation - apply fixes through HCP Terraform`),
			mcp.WithTitleAnnotation("List recommendations"),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithString("source_id",
				mcp.Description("Filter by source ID"),
			),
			mcp.WithString("category",
				mcp.Description("Filter by category: security, cost_optimization, performance, fault_tolerance, compliance"),
			),
			mcp.WithString("severity",
				mcp.Description("Filter by minimum severity: critical, high, medium, low, info"),
			),
			mcp.WithString("status",
				mcp.Description("Filter by status: open, in_progress, resolved, suppressed"),
			),
			mcp.WithBoolean("managed_only",
				mcp.Description("Only show recommendations for resources linked to HCP Terraform workspaces (actionable recommendations)"),
			),
			mcp.WithNumber("limit",
				mcp.Description("Maximum number of recommendations to return (default: 50)"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return listRecommendationsHandler(ctx, req, logger)
		},
	}
}

// RecommendationListItem is a simplified view for listing
type RecommendationListItem struct {
	ID                 string                         `json:"id"`
	SourceName         string                         `json:"source_name"`
	Category           partner.RecommendationCategory `json:"category"`
	Severity           partner.RecommendationSeverity `json:"severity"`
	Status             partner.RecommendationStatus   `json:"status"`
	Title              string                         `json:"title"`
	AffectedResources  int                            `json:"affected_resources"`
	ManagedByTerraform bool                           `json:"managed_by_terraform"`
	EstimatedSavings   *partner.CostSavings           `json:"estimated_savings,omitempty"`
}

// ListRecommendationsResponse is the response from list_recommendations
type ListRecommendationsResponse struct {
	Success         bool                           `json:"success"`
	Recommendations []RecommendationListItem       `json:"recommendations"`
	Total           int                            `json:"total"`
	Summary         *partner.RecommendationSummary `json:"summary"`
}

func listRecommendationsHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Parse filter parameters
	limit := 50
	if limitRaw, ok := request.GetArguments()["limit"]; ok {
		if limitFloat, ok := limitRaw.(float64); ok {
			limit = int(limitFloat)
		}
	}

	filters := partner.RecommendationFilters{
		SourceID: request.GetString("source_id", ""),
		Limit:    limit,
	}

	if category := request.GetString("category", ""); category != "" {
		filters.Category = partner.RecommendationCategory(category)
	}

	if severity := request.GetString("severity", ""); severity != "" {
		filters.Severity = partner.RecommendationSeverity(severity)
	}

	if status := request.GetString("status", ""); status != "" {
		filters.Status = partner.RecommendationStatus(status)
	}

	// Handle managed_only filter (only show recommendations linked to Terraform)
	if raw, ok := request.GetArguments()["managed_only"]; ok {
		if managedOnly, ok := raw.(bool); ok {
			filters.HasTerraformLink = &managedOnly
		}
	}

	// Get recommendation registry
	registry := client.GetOrCreateRecommendationRegistry(session.SessionID())

	// List recommendations with filters
	recommendations := registry.List(filters)

	// Convert to list items
	items := make([]RecommendationListItem, 0, len(recommendations))
	for _, rec := range recommendations {
		managedByTF := false
		for _, res := range rec.AffectedResources {
			if res.TerraformAddress != "" {
				managedByTF = true
				break
			}
		}

		items = append(items, RecommendationListItem{
			ID:                 rec.ID,
			SourceName:         rec.SourceName,
			Category:           rec.Category,
			Severity:           rec.Severity,
			Status:             rec.Status,
			Title:              rec.Title,
			AffectedResources:  len(rec.AffectedResources),
			ManagedByTerraform: managedByTF,
			EstimatedSavings:   rec.EstimatedSavings,
		})
	}

	// Get summary
	summary := registry.GetSummary()

	response := ListRecommendationsResponse{
		Success:         true,
		Recommendations: items,
		Total:           len(items),
		Summary:         summary,
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
