// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package sources

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/computeoptimizer"
	"github.com/aws/aws-sdk-go-v2/service/computeoptimizer/types"
	"github.com/hashicorp/terraform-mcp-server/pkg/partner"
)

// AWSComputeOptimizerSource implements RecommendationSource for AWS Compute Optimizer
type AWSComputeOptimizerSource struct {
	partner.BaseSource

	client        *computeoptimizer.Client
	region        string
	resourceTypes []string // ec2, ebs, lambda, asg
	accountIDs    []string // Optional: filter by account IDs
}

// AWSComputeOptimizerConfig holds configuration for creating the source
type AWSComputeOptimizerConfig struct {
	// Region is the AWS region to query (required)
	Region string

	// ResourceTypes to fetch recommendations for (ec2, ebs, lambda, asg)
	// Empty means all types
	ResourceTypes []string

	// AccountIDs to filter recommendations (optional)
	AccountIDs []string

	// AWS credentials (optional - uses default chain if not provided)
	AccessKeyID     string
	SecretAccessKey string
	SessionToken    string
}

// NewAWSComputeOptimizerSource creates a new AWS Compute Optimizer source
func NewAWSComputeOptimizerSource(ctx context.Context, cfg AWSComputeOptimizerConfig) (*AWSComputeOptimizerSource, error) {
	if cfg.Region == "" {
		return nil, fmt.Errorf("aws_region is required")
	}

	// Build AWS config options
	var opts []func(*config.LoadOptions) error
	opts = append(opts, config.WithRegion(cfg.Region))

	// Use explicit credentials if provided
	if cfg.AccessKeyID != "" && cfg.SecretAccessKey != "" {
		opts = append(opts, config.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(
				cfg.AccessKeyID,
				cfg.SecretAccessKey,
				cfg.SessionToken,
			),
		))
	}

	// Load AWS config
	awsCfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to load AWS config: %w", err)
	}

	client := computeoptimizer.NewFromConfig(awsCfg)

	// Default to all resource types if none specified
	resourceTypes := cfg.ResourceTypes
	if len(resourceTypes) == 0 {
		resourceTypes = []string{"ec2", "ebs", "lambda", "asg"}
	}

	source := &AWSComputeOptimizerSource{
		client:        client,
		region:        cfg.Region,
		resourceTypes: resourceTypes,
		accountIDs:    cfg.AccountIDs,
	}

	// Initialize base fields using setters
	source.BaseSource.SetID("aws-compute-optimizer-" + cfg.Region)
	source.BaseSource.SetName("AWS Compute Optimizer (" + cfg.Region + ")")
	source.BaseSource.SetSourceType(partner.SourceTypeAWSComputeOptimizer)
	source.BaseSource.SetCategories([]partner.RecommendationCategory{
		partner.CategoryCostOptimization,
		partner.CategoryPerformance,
	})
	source.BaseSource.SetConfigured(true)

	return source, nil
}

// ValidateConfig validates the AWS configuration by making a test API call
func (s *AWSComputeOptimizerSource) ValidateConfig(ctx context.Context) error {
	// Try to get enrollment status to validate credentials
	_, err := s.client.GetEnrollmentStatus(ctx, &computeoptimizer.GetEnrollmentStatusInput{})
	if err != nil {
		return fmt.Errorf("failed to validate AWS credentials: %w", err)
	}
	return nil
}

// Sync fetches all recommendations from AWS Compute Optimizer
func (s *AWSComputeOptimizerSource) Sync(ctx context.Context) ([]partner.Recommendation, error) {
	var recommendations []partner.Recommendation

	for _, resourceType := range s.resourceTypes {
		var recs []partner.Recommendation
		var err error

		switch resourceType {
		case "ec2":
			recs, err = s.fetchEC2Recommendations(ctx)
		case "ebs":
			recs, err = s.fetchEBSRecommendations(ctx)
		case "lambda":
			recs, err = s.fetchLambdaRecommendations(ctx)
		case "asg":
			recs, err = s.fetchASGRecommendations(ctx)
		}

		if err != nil {
			s.SetLastSync(time.Now(), err)
			return nil, err
		}

		recommendations = append(recommendations, recs...)
	}

	s.SetLastSync(time.Now(), nil)
	return recommendations, nil
}

// GetRecommendation fetches a specific recommendation by ID
func (s *AWSComputeOptimizerSource) GetRecommendation(ctx context.Context, recommendationID string) (*partner.Recommendation, error) {
	// AWS Compute Optimizer doesn't have a direct "get by ID" API
	// We'd need to re-fetch and filter, or cache
	return nil, fmt.Errorf("GetRecommendation not implemented - use Sync and filter")
}

// fetchEC2Recommendations fetches EC2 instance recommendations
func (s *AWSComputeOptimizerSource) fetchEC2Recommendations(ctx context.Context) ([]partner.Recommendation, error) {
	var recommendations []partner.Recommendation

	input := &computeoptimizer.GetEC2InstanceRecommendationsInput{}
	if len(s.accountIDs) > 0 {
		input.AccountIds = s.accountIDs
	}

	// Manual pagination
	for {
		output, err := s.client.GetEC2InstanceRecommendations(ctx, input)
		if err != nil {
			return nil, fmt.Errorf("failed to get EC2 recommendations: %w", err)
		}

		for _, rec := range output.InstanceRecommendations {
			recommendation := s.convertEC2Recommendation(rec)
			if recommendation != nil {
				recommendations = append(recommendations, *recommendation)
			}
		}

		if output.NextToken == nil {
			break
		}
		input.NextToken = output.NextToken
	}

	return recommendations, nil
}

// convertEC2Recommendation converts an AWS EC2 recommendation to our format
func (s *AWSComputeOptimizerSource) convertEC2Recommendation(rec types.InstanceRecommendation) *partner.Recommendation {
	if rec.InstanceArn == nil {
		return nil
	}

	// Skip if optimized
	if rec.Finding == types.FindingOptimized {
		return nil
	}

	instanceARN := *rec.InstanceArn
	instanceID := extractResourceIDFromARN(instanceARN)
	region := extractRegionFromARN(instanceARN)

	// Determine severity based on finding
	severity := s.findingToSeverity(rec.Finding)

	// Build title
	currentType := ""
	if rec.CurrentInstanceType != nil {
		currentType = string(*rec.CurrentInstanceType)
	}
	title := fmt.Sprintf("EC2 instance %s is %s", instanceID, string(rec.Finding))

	// Build description and find best recommendation option
	var description string
	var estimatedSavings *partner.CostSavings
	var recommendedType string

	if len(rec.RecommendationOptions) > 0 {
		bestOption := rec.RecommendationOptions[0]
		if bestOption.InstanceType != nil {
			recommendedType = string(*bestOption.InstanceType)
		}

		if bestOption.SavingsOpportunity != nil {
			if bestOption.SavingsOpportunity.EstimatedMonthlySavings != nil {
				estimatedSavings = &partner.CostSavings{
					EstimatedMonthlySavings: bestOption.SavingsOpportunity.EstimatedMonthlySavings.Value,
					Currency:                string(bestOption.SavingsOpportunity.EstimatedMonthlySavings.Currency),
					SavingsPercentage:       bestOption.SavingsOpportunity.SavingsOpportunityPercentage,
				}
			}
		}

		description = fmt.Sprintf("Instance %s (type: %s) can be optimized to %s",
			instanceID, currentType, recommendedType)

		if estimatedSavings != nil {
			description += fmt.Sprintf(". Estimated monthly savings: $%.2f (%0.1f%%)",
				estimatedSavings.EstimatedMonthlySavings, estimatedSavings.SavingsPercentage)
		}
	}

	// Build affected resource
	affectedResource := partner.AffectedResource{
		CloudResourceID: instanceARN,
		ResourceType:    "aws_instance",
		Region:          region,
		Status:          string(rec.Finding),
		CurrentConfig: map[string]interface{}{
			"instance_type": currentType,
		},
		RecommendedConfig: map[string]interface{}{
			"instance_type": recommendedType,
		},
	}

	// Build remediation guidance
	remediation := &partner.RemediationGuidance{
		Summary: fmt.Sprintf("Change instance type from %s to %s", currentType, recommendedType),
		Steps: []string{
			"Stop the EC2 instance (if running)",
			fmt.Sprintf("Change instance type to %s", recommendedType),
			"Start the instance",
		},
		TerraformFix: fmt.Sprintf(`# Update the instance_type in your Terraform configuration
resource "aws_instance" "example" {
  # ... other configuration ...
  instance_type = "%s"  # Changed from %s
}`, recommendedType, currentType),
		RequiresDowntime: true,
		RiskLevel:        "low",
	}

	return &partner.Recommendation{
		ID:                fmt.Sprintf("co-ec2-%s", instanceID),
		SourceID:          s.ID(),
		SourceType:        partner.SourceTypeAWSComputeOptimizer,
		SourceName:        s.Name(),
		Category:          partner.CategoryCostOptimization,
		Severity:          severity,
		Status:            partner.StatusOpen,
		Title:             title,
		Description:       description,
		AffectedResources: []partner.AffectedResource{affectedResource},
		Remediation:       remediation,
		EstimatedSavings:  estimatedSavings,
		CurrentConfig: map[string]interface{}{
			"instance_type": currentType,
		},
		RecommendedConfig: map[string]interface{}{
			"instance_type": recommendedType,
		},
		Metadata: map[string]interface{}{
			"finding":          string(rec.Finding),
			"finding_reasons":  rec.FindingReasonCodes,
			"instance_arn":     instanceARN,
			"current_type":     currentType,
			"recommended_type": recommendedType,
		},
	}
}

// fetchEBSRecommendations fetches EBS volume recommendations
func (s *AWSComputeOptimizerSource) fetchEBSRecommendations(ctx context.Context) ([]partner.Recommendation, error) {
	var recommendations []partner.Recommendation

	input := &computeoptimizer.GetEBSVolumeRecommendationsInput{}
	if len(s.accountIDs) > 0 {
		input.AccountIds = s.accountIDs
	}

	// Manual pagination
	for {
		output, err := s.client.GetEBSVolumeRecommendations(ctx, input)
		if err != nil {
			return nil, fmt.Errorf("failed to get EBS recommendations: %w", err)
		}

		for _, rec := range output.VolumeRecommendations {
			recommendation := s.convertEBSRecommendation(rec)
			if recommendation != nil {
				recommendations = append(recommendations, *recommendation)
			}
		}

		if output.NextToken == nil {
			break
		}
		input.NextToken = output.NextToken
	}

	return recommendations, nil
}

// convertEBSRecommendation converts an AWS EBS recommendation to our format
func (s *AWSComputeOptimizerSource) convertEBSRecommendation(rec types.VolumeRecommendation) *partner.Recommendation {
	if rec.VolumeArn == nil {
		return nil
	}

	// Skip if optimized
	if rec.Finding == types.EBSFindingOptimized {
		return nil
	}

	volumeARN := *rec.VolumeArn
	volumeID := extractResourceIDFromARN(volumeARN)
	region := extractRegionFromARN(volumeARN)

	severity := partner.SeverityMedium
	if rec.Finding == types.EBSFindingNotOptimized {
		severity = partner.SeverityHigh
	}

	// Get current configuration
	currentType := ""
	currentSize := int32(0)
	if rec.CurrentConfiguration != nil {
		if rec.CurrentConfiguration.VolumeType != nil {
			currentType = *rec.CurrentConfiguration.VolumeType
		}
		currentSize = rec.CurrentConfiguration.VolumeSize
	}

	title := fmt.Sprintf("EBS volume %s can be optimized", volumeID)

	var description string
	var estimatedSavings *partner.CostSavings
	var recommendedType string
	var recommendedSize int32

	if len(rec.VolumeRecommendationOptions) > 0 {
		bestOption := rec.VolumeRecommendationOptions[0]
		if bestOption.Configuration != nil {
			if bestOption.Configuration.VolumeType != nil {
				recommendedType = *bestOption.Configuration.VolumeType
			}
			recommendedSize = bestOption.Configuration.VolumeSize
		}

		if bestOption.SavingsOpportunity != nil && bestOption.SavingsOpportunity.EstimatedMonthlySavings != nil {
			estimatedSavings = &partner.CostSavings{
				EstimatedMonthlySavings: bestOption.SavingsOpportunity.EstimatedMonthlySavings.Value,
				Currency:                string(bestOption.SavingsOpportunity.EstimatedMonthlySavings.Currency),
				SavingsPercentage:       bestOption.SavingsOpportunity.SavingsOpportunityPercentage,
			}
		}

		description = fmt.Sprintf("Volume %s (type: %s, size: %dGB) can be optimized to type: %s, size: %dGB",
			volumeID, currentType, currentSize, recommendedType, recommendedSize)
	}

	affectedResource := partner.AffectedResource{
		CloudResourceID: volumeARN,
		ResourceType:    "aws_ebs_volume",
		Region:          region,
		Status:          string(rec.Finding),
		CurrentConfig: map[string]interface{}{
			"volume_type": currentType,
			"size":        currentSize,
		},
		RecommendedConfig: map[string]interface{}{
			"volume_type": recommendedType,
			"size":        recommendedSize,
		},
	}

	remediation := &partner.RemediationGuidance{
		Summary: fmt.Sprintf("Change volume type from %s to %s", currentType, recommendedType),
		Steps: []string{
			"Create a snapshot of the volume (recommended)",
			"Modify the volume type",
			"Wait for modification to complete",
		},
		TerraformFix: fmt.Sprintf(`resource "aws_ebs_volume" "example" {
  # ... other configuration ...
  type = "%s"  # Changed from %s
  size = %d    # Recommended size
}`, recommendedType, currentType, recommendedSize),
		RequiresDowntime: false,
		RiskLevel:        "low",
	}

	return &partner.Recommendation{
		ID:                fmt.Sprintf("co-ebs-%s", volumeID),
		SourceID:          s.ID(),
		SourceType:        partner.SourceTypeAWSComputeOptimizer,
		SourceName:        s.Name(),
		Category:          partner.CategoryCostOptimization,
		Severity:          severity,
		Status:            partner.StatusOpen,
		Title:             title,
		Description:       description,
		AffectedResources: []partner.AffectedResource{affectedResource},
		Remediation:       remediation,
		EstimatedSavings:  estimatedSavings,
	}
}

// fetchLambdaRecommendations fetches Lambda function recommendations
func (s *AWSComputeOptimizerSource) fetchLambdaRecommendations(ctx context.Context) ([]partner.Recommendation, error) {
	var recommendations []partner.Recommendation

	input := &computeoptimizer.GetLambdaFunctionRecommendationsInput{}
	if len(s.accountIDs) > 0 {
		input.AccountIds = s.accountIDs
	}

	// Manual pagination
	for {
		output, err := s.client.GetLambdaFunctionRecommendations(ctx, input)
		if err != nil {
			return nil, fmt.Errorf("failed to get Lambda recommendations: %w", err)
		}

		for _, rec := range output.LambdaFunctionRecommendations {
			recommendation := s.convertLambdaRecommendation(rec)
			if recommendation != nil {
				recommendations = append(recommendations, *recommendation)
			}
		}

		if output.NextToken == nil {
			break
		}
		input.NextToken = output.NextToken
	}

	return recommendations, nil
}

// convertLambdaRecommendation converts an AWS Lambda recommendation to our format
func (s *AWSComputeOptimizerSource) convertLambdaRecommendation(rec types.LambdaFunctionRecommendation) *partner.Recommendation {
	if rec.FunctionArn == nil {
		return nil
	}

	// Skip if optimized
	if rec.Finding == types.LambdaFunctionRecommendationFindingOptimized {
		return nil
	}

	functionARN := *rec.FunctionArn
	functionName := extractFunctionNameFromARN(functionARN)
	region := extractRegionFromARN(functionARN)

	severity := partner.SeverityMedium
	if rec.Finding == types.LambdaFunctionRecommendationFindingNotOptimized {
		severity = partner.SeverityHigh
	}

	// Get current memory
	currentMemory := rec.CurrentMemorySize

	title := fmt.Sprintf("Lambda function %s memory can be optimized", functionName)

	var description string
	var estimatedSavings *partner.CostSavings
	var recommendedMemory int32

	if len(rec.MemorySizeRecommendationOptions) > 0 {
		bestOption := rec.MemorySizeRecommendationOptions[0]
		recommendedMemory = bestOption.MemorySize

		if bestOption.SavingsOpportunity != nil && bestOption.SavingsOpportunity.EstimatedMonthlySavings != nil {
			estimatedSavings = &partner.CostSavings{
				EstimatedMonthlySavings: bestOption.SavingsOpportunity.EstimatedMonthlySavings.Value,
				Currency:                string(bestOption.SavingsOpportunity.EstimatedMonthlySavings.Currency),
				SavingsPercentage:       bestOption.SavingsOpportunity.SavingsOpportunityPercentage,
			}
		}

		description = fmt.Sprintf("Function %s (memory: %dMB) can be optimized to %dMB",
			functionName, currentMemory, recommendedMemory)
	}

	affectedResource := partner.AffectedResource{
		CloudResourceID: functionARN,
		ResourceType:    "aws_lambda_function",
		Region:          region,
		Status:          string(rec.Finding),
		CurrentConfig: map[string]interface{}{
			"memory_size": currentMemory,
		},
		RecommendedConfig: map[string]interface{}{
			"memory_size": recommendedMemory,
		},
	}

	remediation := &partner.RemediationGuidance{
		Summary: fmt.Sprintf("Change Lambda memory from %dMB to %dMB", currentMemory, recommendedMemory),
		Steps: []string{
			"Update the function memory configuration",
			"Test the function to ensure it still performs correctly",
		},
		TerraformFix: fmt.Sprintf(`resource "aws_lambda_function" "example" {
  # ... other configuration ...
  memory_size = %d  # Changed from %d
}`, recommendedMemory, currentMemory),
		RequiresDowntime: false,
		RiskLevel:        "low",
	}

	return &partner.Recommendation{
		ID:                fmt.Sprintf("co-lambda-%s", functionName),
		SourceID:          s.ID(),
		SourceType:        partner.SourceTypeAWSComputeOptimizer,
		SourceName:        s.Name(),
		Category:          partner.CategoryCostOptimization,
		Severity:          severity,
		Status:            partner.StatusOpen,
		Title:             title,
		Description:       description,
		AffectedResources: []partner.AffectedResource{affectedResource},
		Remediation:       remediation,
		EstimatedSavings:  estimatedSavings,
	}
}

// fetchASGRecommendations fetches Auto Scaling Group recommendations
func (s *AWSComputeOptimizerSource) fetchASGRecommendations(ctx context.Context) ([]partner.Recommendation, error) {
	var recommendations []partner.Recommendation

	input := &computeoptimizer.GetAutoScalingGroupRecommendationsInput{}
	if len(s.accountIDs) > 0 {
		input.AccountIds = s.accountIDs
	}

	// Manual pagination
	for {
		output, err := s.client.GetAutoScalingGroupRecommendations(ctx, input)
		if err != nil {
			return nil, fmt.Errorf("failed to get ASG recommendations: %w", err)
		}

		for _, rec := range output.AutoScalingGroupRecommendations {
			recommendation := s.convertASGRecommendation(rec)
			if recommendation != nil {
				recommendations = append(recommendations, *recommendation)
			}
		}

		if output.NextToken == nil {
			break
		}
		input.NextToken = output.NextToken
	}

	return recommendations, nil
}

// convertASGRecommendation converts an AWS ASG recommendation to our format
func (s *AWSComputeOptimizerSource) convertASGRecommendation(rec types.AutoScalingGroupRecommendation) *partner.Recommendation {
	if rec.AutoScalingGroupArn == nil {
		return nil
	}

	// Skip if optimized
	if rec.Finding == types.FindingOptimized {
		return nil
	}

	asgARN := *rec.AutoScalingGroupArn
	asgName := ""
	if rec.AutoScalingGroupName != nil {
		asgName = *rec.AutoScalingGroupName
	}
	region := extractRegionFromARN(asgARN)

	severity := s.findingToSeverity(rec.Finding)

	// Get current configuration
	currentType := ""
	if rec.CurrentConfiguration != nil && rec.CurrentConfiguration.InstanceType != nil {
		currentType = *rec.CurrentConfiguration.InstanceType
	}

	title := fmt.Sprintf("Auto Scaling Group %s can be optimized", asgName)

	var description string
	var estimatedSavings *partner.CostSavings
	var recommendedType string

	if len(rec.RecommendationOptions) > 0 {
		bestOption := rec.RecommendationOptions[0]
		if bestOption.Configuration != nil && bestOption.Configuration.InstanceType != nil {
			recommendedType = *bestOption.Configuration.InstanceType
		}

		if bestOption.SavingsOpportunity != nil && bestOption.SavingsOpportunity.EstimatedMonthlySavings != nil {
			estimatedSavings = &partner.CostSavings{
				EstimatedMonthlySavings: bestOption.SavingsOpportunity.EstimatedMonthlySavings.Value,
				Currency:                string(bestOption.SavingsOpportunity.EstimatedMonthlySavings.Currency),
				SavingsPercentage:       bestOption.SavingsOpportunity.SavingsOpportunityPercentage,
			}
		}

		description = fmt.Sprintf("ASG %s (instance type: %s) can be optimized to %s",
			asgName, currentType, recommendedType)
	}

	affectedResource := partner.AffectedResource{
		CloudResourceID: asgARN,
		ResourceType:    "aws_autoscaling_group",
		Region:          region,
		Status:          string(rec.Finding),
		CurrentConfig: map[string]interface{}{
			"instance_type": currentType,
		},
		RecommendedConfig: map[string]interface{}{
			"instance_type": recommendedType,
		},
	}

	remediation := &partner.RemediationGuidance{
		Summary: fmt.Sprintf("Update ASG to use instance type %s instead of %s", recommendedType, currentType),
		Steps: []string{
			"Update launch template or launch configuration with new instance type",
			"Trigger instance refresh to gradually replace instances",
		},
		TerraformFix: fmt.Sprintf(`# Update the launch template
resource "aws_launch_template" "example" {
  # ... other configuration ...
  instance_type = "%s"  # Changed from %s
}`, recommendedType, currentType),
		RequiresDowntime: false,
		RiskLevel:        "medium",
	}

	return &partner.Recommendation{
		ID:                fmt.Sprintf("co-asg-%s", asgName),
		SourceID:          s.ID(),
		SourceType:        partner.SourceTypeAWSComputeOptimizer,
		SourceName:        s.Name(),
		Category:          partner.CategoryCostOptimization,
		Severity:          severity,
		Status:            partner.StatusOpen,
		Title:             title,
		Description:       description,
		AffectedResources: []partner.AffectedResource{affectedResource},
		Remediation:       remediation,
		EstimatedSavings:  estimatedSavings,
	}
}

// findingToSeverity converts AWS finding to our severity level
func (s *AWSComputeOptimizerSource) findingToSeverity(finding types.Finding) partner.RecommendationSeverity {
	switch finding {
	case types.FindingOverProvisioned:
		return partner.SeverityHigh
	case types.FindingUnderProvisioned:
		return partner.SeverityMedium
	default:
		return partner.SeverityLow
	}
}

// Helper functions

func extractResourceIDFromARN(arn string) string {
	parts := strings.Split(arn, "/")
	if len(parts) > 1 {
		return parts[len(parts)-1]
	}
	// Try colon separator
	parts = strings.Split(arn, ":")
	if len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return arn
}

func extractRegionFromARN(arn string) string {
	parts := strings.Split(arn, ":")
	if len(parts) >= 4 {
		return parts[3]
	}
	return ""
}

func extractFunctionNameFromARN(arn string) string {
	parts := strings.Split(arn, ":")
	if len(parts) >= 7 {
		return parts[6]
	}
	return extractResourceIDFromARN(arn)
}

