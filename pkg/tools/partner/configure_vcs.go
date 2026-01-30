// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/hashicorp/terraform-mcp-server/pkg/client"
	"github.com/hashicorp/terraform-mcp-server/pkg/vcs"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	log "github.com/sirupsen/logrus"
)

// ConfigureVCS creates a tool to configure VCS integration for PR-based remediation
func ConfigureVCS(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("configure_vcs",
			mcp.WithDescription(`Configure VCS (GitHub/GitLab) integration for PR-based remediation.

This enables automatic Pull Request creation for VCS-driven workspaces.
When remediating recommendations in VCS-driven workspaces, the MCP server
will create a PR with the fix instead of directly triggering a run.

Supported providers:
- github: GitHub.com or GitHub Enterprise

Required for VCS-driven workspace remediation.`),
			mcp.WithTitleAnnotation("Configure VCS integration"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithString("provider",
				mcp.Required(),
				mcp.Description("VCS provider: github"),
			),
			mcp.WithString("token",
				mcp.Required(),
				mcp.Description("Personal access token with repo permissions"),
			),
			mcp.WithString("base_url",
				mcp.Description("Base URL for GitHub Enterprise (optional, defaults to github.com)"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return configureVCSHandler(ctx, req, logger)
		},
	}
}

// ConfigureVCSResponse is the response from configure_vcs
type ConfigureVCSResponse struct {
	Success  bool   `json:"success"`
	Provider string `json:"provider"`
	Message  string `json:"message"`
}

func configureVCSHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Parse parameters
	provider, err := request.RequireString("provider")
	if err != nil {
		return ToolError(logger, "missing required input: provider", err)
	}

	token, err := request.RequireString("token")
	if err != nil {
		return ToolError(logger, "missing required input: token", err)
	}

	baseURL := request.GetString("base_url", "")

	// Create VCS client based on provider
	var vcsClient vcs.Client

	switch provider {
	case "github":
		cfg := vcs.GitHubConfig{
			Token:   token,
			BaseURL: baseURL,
		}
		ghClient, err := vcs.NewGitHubClient(cfg)
		if err != nil {
			return ToolErrorf(logger, "failed to create GitHub client: %v", err)
		}
		vcsClient = ghClient

	default:
		return ToolErrorf(logger, "unsupported VCS provider: %s (supported: github)", provider)
	}

	// Store the client for this session
	client.SetVCSClient(session.SessionID(), vcsClient)

	logger.WithFields(log.Fields{
		"provider":   provider,
		"session_id": session.SessionID(),
	}).Info("VCS client configured")

	response := ConfigureVCSResponse{
		Success:  true,
		Provider: provider,
		Message:  fmt.Sprintf("%s integration configured. PR-based remediation is now available for VCS-driven workspaces.", provider),
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
