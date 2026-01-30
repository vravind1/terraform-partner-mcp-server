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

// ListRecommendationSources creates a tool to list available and configured recommendation sources
func ListRecommendationSources(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("list_recommendation_sources",
			mcp.WithDescription(`List available and configured recommendation sources.

This tool shows:
- All available recommendation source types (AWS Security Hub, Compute Optimizer, Trusted Advisor)
- Which sources are currently configured for this session
- The status of each configured source (last sync time, recommendation count)

Use this to understand what sources are available and their current state.`),
			mcp.WithTitleAnnotation("List recommendation sources"),
			mcp.WithReadOnlyHintAnnotation(true),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithBoolean("include_available",
				mcp.Description("Include list of all available source types (default: true)"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return listRecommendationSourcesHandler(ctx, req, logger)
		},
	}
}

// ListRecommendationSourcesResponse is the response from list_recommendation_sources
type ListRecommendationSourcesResponse struct {
	Success           bool                        `json:"success"`
	AvailableSources  []*partner.SourceInfo       `json:"available_sources,omitempty"`
	ConfiguredSources []*partner.SourceSyncStatus `json:"configured_sources"`
	TotalConfigured   int                         `json:"total_configured"`
}

func listRecommendationSourcesHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	includeAvailable := request.GetBool("include_available", true)

	// Get recommendation registry
	registry := client.GetOrCreateRecommendationRegistry(session.SessionID())

	response := ListRecommendationSourcesResponse{
		Success:           true,
		ConfiguredSources: make([]*partner.SourceSyncStatus, 0),
	}

	// Include available source types if requested
	if includeAvailable {
		response.AvailableSources = partner.ListAvailableSources()
	}

	// Get configured sources status
	sources := registry.ListSources()
	for _, source := range sources {
		status := source.SyncStatus()
		response.ConfiguredSources = append(response.ConfiguredSources, status)
	}

	response.TotalConfigured = len(response.ConfiguredSources)

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
