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

// ConfigureAWSRecommendations creates a tool to configure AWS Compute Optimizer as a recommendation source
func ConfigureAWSRecommendations(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("configure_aws_recommendations",
			mcp.WithDescription(`Configure AWS Compute Optimizer as a recommendation source.

AWS Compute Optimizer provides FREE right-sizing recommendations for:
- EC2 instances (over/under provisioned)
- EBS volumes (type and size optimization)
- Lambda functions (memory optimization)
- Auto Scaling groups (instance type optimization)

Prerequisites:
- AWS credentials (via environment variables or IAM role)
- Compute Optimizer enabled in your AWS account

After configuring, use sync_recommendations to fetch recommendations.`),
			mcp.WithTitleAnnotation("Configure AWS Compute Optimizer"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(false),
			mcp.WithString("aws_region",
				mcp.Required(),
				mcp.Description("AWS region to fetch recommendations from (e.g., us-west-2)"),
			),
			mcp.WithArray("resource_types",
				mcp.Description("Resource types to fetch: ec2, ebs, lambda, asg (default: all)"),
			),
			mcp.WithString("aws_access_key_id",
				mcp.Description("AWS access key ID (optional - uses default credentials if not provided)"),
			),
			mcp.WithString("aws_secret_access_key",
				mcp.Description("AWS secret access key (optional - uses default credentials if not provided)"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return configureAWSRecommendationsHandler(ctx, req, logger)
		},
	}
}

// ConfigureAWSRecommendationsResponse is the response from configure_aws_recommendations
type ConfigureAWSRecommendationsResponse struct {
	Success       bool     `json:"success"`
	SourceID      string   `json:"source_id"`
	SourceName    string   `json:"source_name"`
	Region        string   `json:"region"`
	ResourceTypes []string `json:"resource_types"`
	Message       string   `json:"message"`
}

func configureAWSRecommendationsHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Parse required parameters
	awsRegion, err := request.RequireString("aws_region")
	if err != nil {
		return ToolError(logger, "missing required input: aws_region", err)
	}

	// Parse optional parameters
	var resourceTypes []string
	if raw, ok := request.GetArguments()["resource_types"]; ok {
		jsonBytes, _ := json.Marshal(raw)
		json.Unmarshal(jsonBytes, &resourceTypes)
	}

	awsAccessKeyID := request.GetString("aws_access_key_id", "")
	awsSecretAccessKey := request.GetString("aws_secret_access_key", "")

	// Create the AWS Compute Optimizer source
	cfg := sources.AWSComputeOptimizerConfig{
		Region:          awsRegion,
		ResourceTypes:   resourceTypes,
		AccessKeyID:     awsAccessKeyID,
		SecretAccessKey: awsSecretAccessKey,
	}

	source, err := sources.NewAWSComputeOptimizerSource(ctx, cfg)
	if err != nil {
		return ToolErrorf(logger, "failed to configure AWS Compute Optimizer: %v", err)
	}

	// Validate the configuration
	if err := source.ValidateConfig(ctx); err != nil {
		logger.WithError(err).Warn("AWS credentials validation failed - source configured but may not work")
		// Don't fail - credentials might be valid but Compute Optimizer not enabled
	}

	// Register the source
	registry := client.GetOrCreateRecommendationRegistry(session.SessionID())
	if err := registry.RegisterSource(source); err != nil {
		return ToolError(logger, "failed to register source", err)
	}

	// Get the actual resource types configured
	configuredTypes := resourceTypes
	if len(configuredTypes) == 0 {
		configuredTypes = []string{"ec2", "ebs", "lambda", "asg"}
	}

	response := ConfigureAWSRecommendationsResponse{
		Success:       true,
		SourceID:      source.ID(),
		SourceName:    source.Name(),
		Region:        awsRegion,
		ResourceTypes: configuredTypes,
		Message:       "AWS Compute Optimizer configured successfully. Use sync_recommendations to fetch recommendations.",
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}
