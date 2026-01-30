// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-mcp-server/pkg/client"
	"github.com/hashicorp/terraform-mcp-server/pkg/partner"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	log "github.com/sirupsen/logrus"
)

// SyncRecommendations creates a tool to sync recommendations from configured sources
func SyncRecommendations(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("sync_recommendations",
			mcp.WithDescription(`Sync recommendations from configured sources and auto-link to Terraform.

This tool fetches recommendations and automatically matches them to resources
managed by HCP Terraform. Specify how to discover workspaces:

WORKSPACE SELECTION (pick one):
- terraform_org: Scan ALL workspaces in the org (based on token access)
- terraform_org + terraform_project: Scan workspaces in a specific project
- workspaces: Explicit list of workspaces to scan

The sync will:
1. Discover/index resources from HCP Terraform workspaces
2. Fetch recommendations from configured AWS sources
3. Auto-link recommendations to Terraform resources (by matching ARNs)
4. Filter to show only managed resources with managed_only=true

Examples:
- Scan entire org: sync_recommendations(terraform_org: "my-org")
- Scan project: sync_recommendations(terraform_org: "my-org", terraform_project: "infrastructure")
- Explicit: sync_recommendations(workspaces: [{"org": "my-org", "workspace": "prod"}])`),
			mcp.WithTitleAnnotation("Sync recommendations from sources"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithString("source_id",
				mcp.Description("Specific source ID to sync (optional - syncs all if not provided)"),
			),
			mcp.WithString("terraform_org",
				mcp.Description("HCP Terraform organization - scans all accessible workspaces"),
			),
			mcp.WithString("terraform_project",
				mcp.Description("HCP Terraform project name - filters workspaces to this project (requires terraform_org)"),
			),
			mcp.WithArray("workspaces",
				mcp.Description("Explicit workspace list. Format: [{\"org\": \"org-name\", \"workspace\": \"ws-name\"}]"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return syncRecommendationsHandler(ctx, req, logger)
		},
	}
}

// WorkspaceFilter represents a workspace to scan
type WorkspaceFilter struct {
	Org       string `json:"org"`
	Workspace string `json:"workspace"`
}

// SyncRecommendationsResponse is the response from sync_recommendations
type SyncRecommendationsResponse struct {
	Success           bool                           `json:"success"`
	Results           []*partner.SyncResult          `json:"results"`
	Summary           *partner.RecommendationSummary `json:"summary"`
	WorkspacesIndexed int                            `json:"workspaces_indexed"`
	WorkspacesScanned []string                       `json:"workspaces_scanned,omitempty"`
	ResourcesIndexed  int                            `json:"resources_indexed"`
	AutoLinked        int                            `json:"auto_linked"`
	Message           string                         `json:"message,omitempty"`
}

func syncRecommendationsHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	sourceID := request.GetString("source_id", "")
	terraformOrg := request.GetString("terraform_org", "")
	terraformProject := request.GetString("terraform_project", "")

	// Parse explicit workspace filters
	var workspaces []WorkspaceFilter
	if raw, ok := request.GetArguments()["workspaces"]; ok {
		jsonBytes, _ := json.Marshal(raw)
		if err := json.Unmarshal(jsonBytes, &workspaces); err != nil {
			logger.WithError(err).Warn("Failed to parse workspaces parameter")
		}
	}

	// Get recommendation registry
	registry := client.GetOrCreateRecommendationRegistry(session.SessionID())

	// Check if any sources are configured
	sources := registry.ListSources()
	if len(sources) == 0 {
		return ToolErrorf(logger, "no recommendation sources configured. Use configure_aws_recommendations or configure_aws_security_hub first.")
	}

	// Index Terraform workspaces
	workspacesIndexed := 0
	resourcesIndexed := 0
	workspacesScanned := []string{}

	// Get TFE client if we need to scan workspaces
	var tfeClient *tfe.Client
	var tfeErr error
	if terraformOrg != "" || len(workspaces) > 0 {
		tfeClient, tfeErr = client.GetTfeClientFromContext(ctx, logger)
		if tfeErr != nil {
			logger.WithError(tfeErr).Warn("Failed to get TFE client for workspace indexing")
		}
	}

	// If terraform_org is provided, discover workspaces automatically
	if terraformOrg != "" && tfeClient != nil {
		discoveredWorkspaces, err := discoverWorkspaces(ctx, tfeClient, terraformOrg, terraformProject, logger)
		if err != nil {
			logger.WithError(err).Warn("Failed to discover workspaces")
		} else {
			// Add discovered workspaces to the list
			for _, ws := range discoveredWorkspaces {
				workspaces = append(workspaces, WorkspaceFilter{
					Org:       terraformOrg,
					Workspace: ws,
				})
			}
			logger.WithFields(log.Fields{
				"org":        terraformOrg,
				"project":    terraformProject,
				"discovered": len(discoveredWorkspaces),
			}).Info("Discovered workspaces from HCP Terraform")
		}
	}

	// Index each workspace
	if tfeClient != nil && len(workspaces) > 0 {
		for _, ws := range workspaces {
			if ws.Org == "" || ws.Workspace == "" {
				continue
			}

			// Fetch current state version
			stateJSON, err := fetchWorkspaceState(ctx, tfeClient, ws.Org, ws.Workspace, logger)
			if err != nil {
				logger.WithFields(log.Fields{
					"org":       ws.Org,
					"workspace": ws.Workspace,
				}).WithError(err).Warn("Failed to fetch workspace state")
				continue
			}

			// Index the state
			if err := registry.IndexWorkspaceState(ws.Org, ws.Workspace, stateJSON); err != nil {
				logger.WithError(err).Warn("Failed to index workspace state")
				continue
			}

			workspacesIndexed++
			workspacesScanned = append(workspacesScanned, fmt.Sprintf("%s/%s", ws.Org, ws.Workspace))
			logger.WithFields(log.Fields{
				"org":       ws.Org,
				"workspace": ws.Workspace,
			}).Debug("Indexed workspace state")
		}

		resourcesIndexed = registry.GetTerraformResourceIndex().Count()
	}

	// Sync recommendations
	var results []*partner.SyncResult

	if sourceID != "" {
		// Sync specific source
		result, err := registry.SyncSource(ctx, sourceID)
		if err != nil {
			return ToolErrorf(logger, "failed to sync source '%s': %v", sourceID, err)
		}
		results = []*partner.SyncResult{result}
	} else {
		// Sync all sources
		var err error
		results, err = registry.SyncAll(ctx)
		if err != nil {
			return ToolError(logger, "failed to sync sources", err)
		}
	}

	// Auto-link recommendations to Terraform resources
	autoLinked := 0
	if resourcesIndexed > 0 {
		// Get all recommendations and try to auto-link
		allRecs := registry.List(partner.RecommendationFilters{})
		for _, rec := range allRecs {
			linked := registry.AutoLinkRecommendation(rec)
			if linked > 0 {
				// Re-store to update indexes
				registry.StoreRecommendation(rec)
				autoLinked++
			}
		}
	}

	// Get updated summary
	summary := registry.GetSummary()

	// Check for any failures
	allSuccess := true
	for _, result := range results {
		if !result.Success {
			allSuccess = false
			break
		}
	}

	// Build message
	var message string
	if workspacesIndexed > 0 {
		message = fmt.Sprintf("Synced %d recommendations. Scanned %d workspaces with %d resources. Auto-linked %d recommendations to Terraform.",
			summary.Total, workspacesIndexed, resourcesIndexed, autoLinked)
		if autoLinked > 0 {
			message += " Use managed_only=true to see only actionable recommendations."
		}
	} else if terraformOrg != "" || len(workspaces) > 0 {
		message = fmt.Sprintf("Synced %d recommendations. Could not index any workspaces - check TFE token permissions.",
			summary.Total)
	} else {
		message = fmt.Sprintf("Synced %d recommendations. Provide 'terraform_org' or 'workspaces' to enable auto-linking.",
			summary.Total)
	}

	response := SyncRecommendationsResponse{
		Success:           allSuccess,
		Results:           results,
		Summary:           summary,
		WorkspacesIndexed: workspacesIndexed,
		WorkspacesScanned: workspacesScanned,
		ResourcesIndexed:  resourcesIndexed,
		AutoLinked:        autoLinked,
		Message:           message,
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}

// discoverWorkspaces lists all workspaces the token has access to
func discoverWorkspaces(ctx context.Context, tfeClient *tfe.Client, org, project string, logger *log.Logger) ([]string, error) {
	var workspaceNames []string

	// List options
	listOpts := &tfe.WorkspaceListOptions{
		ListOptions: tfe.ListOptions{
			PageSize: 100,
		},
	}

	// If project is specified, we need to get the project ID first
	if project != "" {
		projects, err := tfeClient.Projects.List(ctx, org, &tfe.ProjectListOptions{
			Name: project,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to find project '%s': %w", project, err)
		}
		if len(projects.Items) == 0 {
			return nil, fmt.Errorf("project '%s' not found", project)
		}
		// Filter by project
		listOpts.ProjectID = projects.Items[0].ID
	}

	// Paginate through all workspaces
	for {
		workspaceList, err := tfeClient.Workspaces.List(ctx, org, listOpts)
		if err != nil {
			return nil, fmt.Errorf("failed to list workspaces: %w", err)
		}

		for _, ws := range workspaceList.Items {
			workspaceNames = append(workspaceNames, ws.Name)
		}

		// Check for more pages
		if workspaceList.CurrentPage >= workspaceList.TotalPages {
			break
		}
		listOpts.PageNumber = workspaceList.NextPage
	}

	return workspaceNames, nil
}

// fetchWorkspaceState fetches the current state from a workspace
func fetchWorkspaceState(ctx context.Context, tfeClient *tfe.Client, org, workspace string, logger *log.Logger) ([]byte, error) {
	// Read the workspace to get its ID
	ws, err := tfeClient.Workspaces.Read(ctx, org, workspace)
	if err != nil {
		return nil, fmt.Errorf("failed to read workspace: %w", err)
	}

	// Get the current state version
	sv, err := tfeClient.StateVersions.ReadCurrentWithOptions(ctx, ws.ID, &tfe.StateVersionCurrentOptions{
		Include: []tfe.StateVersionIncludeOpt{},
	})
	if err != nil {
		return nil, fmt.Errorf("failed to read current state version: %w", err)
	}

	if sv.DownloadURL == "" {
		return nil, fmt.Errorf("no state available for workspace")
	}

	// Download the state
	stateBytes, err := tfeClient.StateVersions.Download(ctx, sv.DownloadURL)
	if err != nil {
		return nil, fmt.Errorf("failed to download state: %w", err)
	}

	return stateBytes, nil
}
