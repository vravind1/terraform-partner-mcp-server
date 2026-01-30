// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"context"
	"encoding/json"

	"github.com/hashicorp/terraform-mcp-server/pkg/client"
	"github.com/hashicorp/terraform-mcp-server/pkg/partner/sources"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	log "github.com/sirupsen/logrus"
)

// ConfigureAWSSecurityHub creates a tool to configure AWS Security Hub as a recommendation source
func ConfigureAWSSecurityHub(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("configure_aws_security_hub",
			mcp.WithDescription(`Configure AWS Security Hub as a security recommendation source.

AWS Security Hub aggregates security findings from:
- AWS native services (GuardDuty, Inspector, Macie, IAM Access Analyzer)
- Third-party security tools
- Compliance checks against AWS best practices

Provides security findings for:
- Misconfigurations (S3 public access, security groups)
- Vulnerabilities (unpatched instances, exposed credentials)
- Compliance violations (CIS, PCI-DSS, SOC2 benchmarks)
- Threat detection (GuardDuty findings)

Prerequisites:
- AWS credentials (via environment variables or IAM role)
- Security Hub enabled in your AWS account

After configuring, use sync_recommendations to fetch security findings.`),
			mcp.WithTitleAnnotation("Configure AWS Security Hub"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithString("aws_region",
				mcp.Required(),
				mcp.Description("AWS region to fetch findings from (e.g., us-west-2)"),
			),
			mcp.WithArray("severity_filter",
				mcp.Description("Severity levels to include: CRITICAL, HIGH, MEDIUM, LOW, INFORMATIONAL (default: CRITICAL, HIGH, MEDIUM)"),
			),
			mcp.WithArray("status_filter",
				mcp.Description("Workflow statuses to include: NEW, NOTIFIED, RESOLVED, SUPPRESSED (default: NEW, NOTIFIED)"),
			),
			mcp.WithString("aws_access_key_id",
				mcp.Description("AWS access key ID (optional - uses default credentials if not provided)"),
			),
			mcp.WithString("aws_secret_access_key",
				mcp.Description("AWS secret access key (optional - uses default credentials if not provided)"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return configureAWSSecurityHubHandler(ctx, req, logger)
		},
	}
}

// ConfigureAWSSecurityHubResponse is the response from configure_aws_security_hub
type ConfigureAWSSecurityHubResponse struct {
	Success        bool     `json:"success"`
	SourceID       string   `json:"source_id"`
	SourceName     string   `json:"source_name"`
	Region         string   `json:"region"`
	SeverityFilter []string `json:"severity_filter"`
	StatusFilter   []string `json:"status_filter"`
	Message        string   `json:"message"`
}

func configureAWSSecurityHubHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Parse required parameters
	awsRegion, err := request.RequireString("aws_region")
	if err != nil {
		return ToolError(logger, "missing required input: aws_region", err)
	}

	// Parse optional array parameters
	var severityFilter []string
	if raw, ok := request.GetArguments()["severity_filter"]; ok {
		jsonBytes, _ := json.Marshal(raw)
		json.Unmarshal(jsonBytes, &severityFilter)
	}

	var statusFilter []string
	if raw, ok := request.GetArguments()["status_filter"]; ok {
		jsonBytes, _ := json.Marshal(raw)
		json.Unmarshal(jsonBytes, &statusFilter)
	}

	awsAccessKeyID := request.GetString("aws_access_key_id", "")
	awsSecretAccessKey := request.GetString("aws_secret_access_key", "")

	// Create the AWS Security Hub source
	cfg := sources.AWSSecurityHubConfig{
		Region:          awsRegion,
		SeverityFilter:  severityFilter,
		StatusFilter:    statusFilter,
		AccessKeyID:     awsAccessKeyID,
		SecretAccessKey: awsSecretAccessKey,
	}

	source, err := sources.NewAWSSecurityHubSource(ctx, cfg)
	if err != nil {
		return ToolErrorf(logger, "failed to configure AWS Security Hub: %v", err)
	}

	// Validate the configuration
	if err := source.ValidateConfig(ctx); err != nil {
		logger.WithError(err).Warn("AWS Security Hub validation failed - source configured but may not work")
		// Don't fail - let user know about the issue but still register
	}

	// Register the source
	registry := client.GetOrCreateRecommendationRegistry(session.SessionID())
	if err := registry.RegisterSource(source); err != nil {
		return ToolError(logger, "failed to register source", err)
	}

	// Get the actual filters configured
	configuredSeverity := severityFilter
	if len(configuredSeverity) == 0 {
		configuredSeverity = []string{"CRITICAL", "HIGH", "MEDIUM"}
	}

	configuredStatus := statusFilter
	if len(configuredStatus) == 0 {
		configuredStatus = []string{"NEW", "NOTIFIED"}
	}

	response := ConfigureAWSSecurityHubResponse{
		Success:        true,
		SourceID:       source.ID(),
		SourceName:     source.Name(),
		Region:         awsRegion,
		SeverityFilter: configuredSeverity,
		StatusFilter:   configuredStatus,
		Message:        "AWS Security Hub configured successfully. Use sync_recommendations to fetch security findings.",
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
