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

// RegisterResources creates a tool to bulk register partner resource mappings
func RegisterResources(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("register_resources",
			mcp.WithDescription(`Bulk register partner resource mappings to Terraform resources.

This tool allows partners to register their own resource identifiers and map them
to Terraform resource addresses in specific workspaces. Once registered, these
mappings can be used with other partner tools to resolve, monitor, and remediate
resources without needing to know Terraform internals.

Each mapping requires:
- partner_id: Your unique identifier for the resource
- terraform_address: The Terraform resource address (e.g., "aws_instance.web")
- workspace: The organization and workspace where the resource is managed`),
			mcp.WithTitleAnnotation("Register partner resource mappings"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithArray("mappings",
				mcp.Required(),
				mcp.Description("Array of resource mappings to register"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return registerResourcesHandler(ctx, req, logger)
		},
	}
}

// MappingInput represents the JSON input structure for a resource mapping
type MappingInput struct {
	PartnerID        string                 `json:"partner_id"`
	TerraformAddress string                 `json:"terraform_address"`
	Workspace        WorkspaceInput         `json:"workspace"`
	DisplayName      string                 `json:"display_name,omitempty"`
	Metadata         map[string]interface{} `json:"metadata,omitempty"`
}

// WorkspaceInput represents the workspace reference in the input
type WorkspaceInput struct {
	Organization string `json:"organization"`
	Workspace    string `json:"workspace"`
}

// RegisterResourcesResponse is the response from register_resources
type RegisterResourcesResponse struct {
	Success         bool                            `json:"success"`
	RegisteredCount int                             `json:"registered_count"`
	Results         *partner.BulkRegistrationResult `json:"results"`
}

func registerResourcesHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	// Get session for registry access
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Get or create partner registry for this session
	registry := client.GetOrCreatePartnerRegistry(session.SessionID())
	if registry == nil {
		return ToolError(logger, "failed to get partner registry", nil)
	}

	// Extract mappings array using GetArguments()
	mappingsRaw, ok := request.GetArguments()["mappings"]
	if !ok {
		return ToolError(logger, "missing required input: mappings", nil)
	}

	// Convert to JSON and back to parse the array
	mappingsJSON, err := json.Marshal(mappingsRaw)
	if err != nil {
		return ToolError(logger, "failed to parse mappings", err)
	}

	var inputMappings []MappingInput
	if err := json.Unmarshal(mappingsJSON, &inputMappings); err != nil {
		return ToolError(logger, "failed to parse mappings array", err)
	}

	if len(inputMappings) == 0 {
		return ToolErrorf(logger, "mappings array is empty")
	}

	// Convert to partner.ResourceMapping
	mappings := make([]partner.ResourceMapping, 0, len(inputMappings))
	for _, input := range inputMappings {
		mappings = append(mappings, partner.ResourceMapping{
			PartnerID:        partner.PartnerResourceID(input.PartnerID),
			TerraformAddress: partner.TerraformAddress(input.TerraformAddress),
			Workspace: partner.WorkspaceRef{
				Organization: input.Workspace.Organization,
				Workspace:    input.Workspace.Workspace,
			},
			DisplayName: input.DisplayName,
			Metadata:    input.Metadata,
		})
	}

	// Register all mappings
	result := registry.RegisterBulk(mappings)

	response := RegisterResourcesResponse{
		Success:         len(result.Failed) == 0,
		RegisteredCount: len(result.Successful),
		Results:         result,
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
