// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package sources

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/securityhub"
	"github.com/aws/aws-sdk-go-v2/service/securityhub/types"
	"github.com/hashicorp/terraform-mcp-server/pkg/partner"
)

// AWSSecurityHubConfig holds configuration for Security Hub source
type AWSSecurityHubConfig struct {
	Region          string
	AccessKeyID     string
	SecretAccessKey string
	// Filter options
	SeverityFilter []string // CRITICAL, HIGH, MEDIUM, LOW, INFORMATIONAL
	StatusFilter   []string // NEW, NOTIFIED, RESOLVED, SUPPRESSED
	ProductFilter  []string // Filter by product ARN patterns (e.g., "aws/securityhub", "aws/guardduty")
}

// AWSSecurityHubSource implements RecommendationSource for AWS Security Hub
type AWSSecurityHubSource struct {
	partner.BaseSource
	client         *securityhub.Client
	region         string
	severityFilter []string
	statusFilter   []string
	productFilter  []string
}

// NewAWSSecurityHubSource creates a new Security Hub recommendation source
func NewAWSSecurityHubSource(ctx context.Context, cfg AWSSecurityHubConfig) (*AWSSecurityHubSource, error) {
	// Build AWS config
	var awsCfg aws.Config
	var err error

	if cfg.AccessKeyID != "" && cfg.SecretAccessKey != "" {
		// Use provided credentials
		awsCfg, err = config.LoadDefaultConfig(ctx,
			config.WithRegion(cfg.Region),
			config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
				cfg.AccessKeyID,
				cfg.SecretAccessKey,
				"",
			)),
		)
	} else {
		// Use default credential chain (env vars, IAM role, etc.)
		awsCfg, err = config.LoadDefaultConfig(ctx,
			config.WithRegion(cfg.Region),
		)
	}

	if err != nil {
		return nil, fmt.Errorf("failed to load AWS config: %w", err)
	}

	client := securityhub.NewFromConfig(awsCfg)

	source := &AWSSecurityHubSource{
		client:         client,
		region:         cfg.Region,
		severityFilter: cfg.SeverityFilter,
		statusFilter:   cfg.StatusFilter,
		productFilter:  cfg.ProductFilter,
	}

	// Set base source properties
	source.SetID("aws-security-hub-" + cfg.Region)
	source.SetName("AWS Security Hub (" + cfg.Region + ")")
	source.SetSourceType(partner.SourceTypeAWSSecurityHub)
	source.SetCategories([]partner.RecommendationCategory{
		partner.CategorySecurity,
		partner.CategoryCompliance,
	})
	source.SetConfigured(true)

	return source, nil
}

// ValidateConfig checks if the AWS credentials and Security Hub are accessible
func (s *AWSSecurityHubSource) ValidateConfig(ctx context.Context) error {
	// Try to describe hub to validate access
	_, err := s.client.DescribeHub(ctx, &securityhub.DescribeHubInput{})
	if err != nil {
		return fmt.Errorf("failed to access Security Hub: %w", err)
	}
	return nil
}

// Sync fetches security findings from AWS Security Hub
func (s *AWSSecurityHubSource) Sync(ctx context.Context) ([]partner.Recommendation, error) {
	var recommendations []partner.Recommendation

	// Build filters
	filters := &types.AwsSecurityFindingFilters{}

	// Filter by severity if specified
	if len(s.severityFilter) > 0 {
		var severityFilters []types.StringFilter
		for _, sev := range s.severityFilter {
			severityFilters = append(severityFilters, types.StringFilter{
				Value:      aws.String(sev),
				Comparison: types.StringFilterComparisonEquals,
			})
		}
		filters.SeverityLabel = severityFilters
	}

	// Filter by workflow status if specified
	if len(s.statusFilter) > 0 {
		var statusFilters []types.StringFilter
		for _, status := range s.statusFilter {
			statusFilters = append(statusFilters, types.StringFilter{
				Value:      aws.String(status),
				Comparison: types.StringFilterComparisonEquals,
			})
		}
		filters.WorkflowStatus = statusFilters
	} else {
		// Default: only show active findings (NEW, NOTIFIED)
		filters.WorkflowStatus = []types.StringFilter{
			{Value: aws.String("NEW"), Comparison: types.StringFilterComparisonEquals},
			{Value: aws.String("NOTIFIED"), Comparison: types.StringFilterComparisonEquals},
		}
	}

	// Filter by record state (only active findings)
	filters.RecordState = []types.StringFilter{
		{Value: aws.String("ACTIVE"), Comparison: types.StringFilterComparisonEquals},
	}

	// Paginate through findings
	var nextToken *string
	maxResults := int32(100)

	for {
		input := &securityhub.GetFindingsInput{
			Filters:    filters,
			MaxResults: &maxResults,
			NextToken:  nextToken,
		}

		output, err := s.client.GetFindings(ctx, input)
		if err != nil {
			s.SetLastError(err)
			return nil, fmt.Errorf("failed to get Security Hub findings: %w", err)
		}

		// Convert findings to recommendations
		for _, finding := range output.Findings {
			rec := s.convertFindingToRecommendation(finding)
			recommendations = append(recommendations, rec)
		}

		nextToken = output.NextToken
		if nextToken == nil {
			break
		}
	}

	now := time.Now()
	s.SetLastSyncTime(&now)
	s.SetLastError(nil)

	return recommendations, nil
}

// convertFindingToRecommendation transforms a Security Hub finding to our recommendation format
func (s *AWSSecurityHubSource) convertFindingToRecommendation(finding types.AwsSecurityFinding) partner.Recommendation {
	rec := partner.Recommendation{
		ID:         generateSecurityHubRecID(*finding.Id),
		SourceID:   s.ID(),
		SourceType: partner.SourceTypeAWSSecurityHub,
		SourceName: s.Name(),
		Category:   partner.CategorySecurity,
		SyncedAt:   time.Now(),
		Metadata:   make(map[string]interface{}),
	}

	// Set check info
	if finding.GeneratorId != nil {
		rec.CheckID = *finding.GeneratorId
	}
	if finding.Title != nil {
		rec.CheckName = *finding.Title
		rec.Title = *finding.Title
	}
	if finding.Description != nil {
		rec.Description = *finding.Description
	}

	// Map severity
	rec.Severity = s.mapSeverity(finding.Severity)

	// Map status from workflow status
	rec.Status = s.mapWorkflowStatus(finding.Workflow)

	// Determine category based on finding type
	if finding.Types != nil && len(finding.Types) > 0 {
		rec.Category = s.determineCategory(finding.Types)
	}

	// Extract affected resources
	if finding.Resources != nil {
		for _, resource := range finding.Resources {
			affected := partner.AffectedResource{
				Status:  "warning",
				Details: make(map[string]string),
			}

			if resource.Id != nil {
				affected.CloudResourceID = *resource.Id
			}
			if resource.Type != nil {
				affected.ResourceType = s.mapResourceType(*resource.Type)
			}
			if resource.Region != nil {
				affected.Region = *resource.Region
			}

			// Add resource details
			if resource.Tags != nil {
				for k, v := range resource.Tags {
					affected.Details["tag:"+k] = v
				}
			}

			rec.AffectedResources = append(rec.AffectedResources, affected)
		}
	}

	// Extract remediation guidance
	if finding.Remediation != nil {
		rec.Remediation = &partner.RemediationGuidance{}

		if finding.Remediation.Recommendation != nil {
			if finding.Remediation.Recommendation.Text != nil {
				rec.Remediation.Summary = *finding.Remediation.Recommendation.Text
			}
			if finding.Remediation.Recommendation.Url != nil {
				rec.Remediation.DocURL = *finding.Remediation.Recommendation.Url
			}
		}
	}

	// Store additional metadata
	if finding.ProductArn != nil {
		rec.Metadata["product_arn"] = *finding.ProductArn
	}
	if finding.AwsAccountId != nil {
		rec.Metadata["aws_account_id"] = *finding.AwsAccountId
	}
	if finding.Region != nil {
		rec.Metadata["region"] = *finding.Region
	}
	if finding.CompanyName != nil {
		rec.Metadata["company_name"] = *finding.CompanyName
	}
	if finding.ProductName != nil {
		rec.Metadata["product_name"] = *finding.ProductName
	}
	if finding.Compliance != nil && finding.Compliance.Status != "" {
		rec.Metadata["compliance_status"] = string(finding.Compliance.Status)
	}

	return rec
}

// mapSeverity converts Security Hub severity to our severity levels
func (s *AWSSecurityHubSource) mapSeverity(severity *types.Severity) partner.RecommendationSeverity {
	if severity == nil {
		return partner.SeverityInfo
	}

	switch severity.Label {
	case types.SeverityLabelCritical:
		return partner.SeverityCritical
	case types.SeverityLabelHigh:
		return partner.SeverityHigh
	case types.SeverityLabelMedium:
		return partner.SeverityMedium
	case types.SeverityLabelLow:
		return partner.SeverityLow
	case types.SeverityLabelInformational:
		return partner.SeverityInfo
	default:
		return partner.SeverityInfo
	}
}

// mapWorkflowStatus converts Security Hub workflow status to our status
func (s *AWSSecurityHubSource) mapWorkflowStatus(workflow *types.Workflow) partner.RecommendationStatus {
	if workflow == nil {
		return partner.StatusOpen
	}

	switch workflow.Status {
	case types.WorkflowStatusNew, types.WorkflowStatusNotified:
		return partner.StatusOpen
	case types.WorkflowStatusSuppressed:
		return partner.StatusSuppressed
	case types.WorkflowStatusResolved:
		return partner.StatusResolved
	default:
		return partner.StatusOpen
	}
}

// determineCategory maps Security Hub finding types to our categories
func (s *AWSSecurityHubSource) determineCategory(findingTypes []string) partner.RecommendationCategory {
	for _, t := range findingTypes {
		lower := strings.ToLower(t)

		// Check for compliance-related findings
		if strings.Contains(lower, "compliance") ||
			strings.Contains(lower, "benchmark") ||
			strings.Contains(lower, "standard") {
			return partner.CategoryCompliance
		}

		// Check for security-related findings
		if strings.Contains(lower, "vulnerability") ||
			strings.Contains(lower, "exposure") ||
			strings.Contains(lower, "misconfiguration") ||
			strings.Contains(lower, "threat") ||
			strings.Contains(lower, "attack") {
			return partner.CategorySecurity
		}
	}

	return partner.CategorySecurity
}

// mapResourceType converts AWS resource types to Terraform-friendly types
func (s *AWSSecurityHubSource) mapResourceType(awsType string) string {
	// Common AWS resource type mappings
	typeMap := map[string]string{
		"AwsEc2Instance":          "aws_instance",
		"AwsEc2SecurityGroup":     "aws_security_group",
		"AwsEc2Volume":            "aws_ebs_volume",
		"AwsEc2Vpc":               "aws_vpc",
		"AwsEc2Subnet":            "aws_subnet",
		"AwsEc2NetworkInterface":  "aws_network_interface",
		"AwsS3Bucket":             "aws_s3_bucket",
		"AwsIamUser":              "aws_iam_user",
		"AwsIamRole":              "aws_iam_role",
		"AwsIamPolicy":            "aws_iam_policy",
		"AwsIamAccessKey":         "aws_iam_access_key",
		"AwsLambdaFunction":       "aws_lambda_function",
		"AwsRdsDbInstance":        "aws_db_instance",
		"AwsRdsDbCluster":         "aws_rds_cluster",
		"AwsKmsKey":               "aws_kms_key",
		"AwsSecretsManagerSecret": "aws_secretsmanager_secret",
		"AwsSqsQueue":             "aws_sqs_queue",
		"AwsSnsSubscription":      "aws_sns_topic_subscription",
		"AwsSnsTopic":             "aws_sns_topic",
		"AwsCloudFrontDistribution": "aws_cloudfront_distribution",
		"AwsElbLoadBalancer":      "aws_elb",
		"AwsElbv2LoadBalancer":    "aws_lb",
		"AwsApiGatewayRestApi":    "aws_api_gateway_rest_api",
		"AwsDynamoDbTable":        "aws_dynamodb_table",
		"AwsElasticsearchDomain":  "aws_elasticsearch_domain",
		"AwsEksCluster":           "aws_eks_cluster",
		"AwsEcsCluster":           "aws_ecs_cluster",
		"AwsEcsService":           "aws_ecs_service",
	}

	if tfType, ok := typeMap[awsType]; ok {
		return tfType
	}

	// Return original type if no mapping found
	return awsType
}

// GetRecommendation fetches a specific finding by ID
func (s *AWSSecurityHubSource) GetRecommendation(ctx context.Context, id string) (*partner.Recommendation, error) {
	// Security Hub findings use ARN-based IDs
	// We need to reconstruct or search for the finding

	input := &securityhub.GetFindingsInput{
		Filters: &types.AwsSecurityFindingFilters{
			Id: []types.StringFilter{
				{
					Value:      aws.String(id),
					Comparison: types.StringFilterComparisonEquals,
				},
			},
		},
		MaxResults: aws.Int32(1),
	}

	output, err := s.client.GetFindings(ctx, input)
	if err != nil {
		return nil, fmt.Errorf("failed to get finding: %w", err)
	}

	if len(output.Findings) == 0 {
		return nil, fmt.Errorf("finding not found: %s", id)
	}

	rec := s.convertFindingToRecommendation(output.Findings[0])
	return &rec, nil
}

// generateSecurityHubRecID creates a stable recommendation ID from the finding ID
func generateSecurityHubRecID(findingID string) string {
	// Security Hub finding IDs are ARN-like and very long
	// Create a shorter, stable ID
	// Example: arn:aws:securityhub:us-west-2:123456789012:finding/12345
	// becomes: sh-12345-<hash>

	parts := strings.Split(findingID, "/")
	if len(parts) > 0 {
		lastPart := parts[len(parts)-1]
		if len(lastPart) > 12 {
			lastPart = lastPart[:12]
		}
		return fmt.Sprintf("sh-%s", lastPart)
	}

	// Fallback: use hash of full ID
	hash := 0
	for _, c := range findingID {
		hash = hash*31 + int(c)
	}
	return fmt.Sprintf("sh-%x", hash&0xFFFFFFFF)
}
