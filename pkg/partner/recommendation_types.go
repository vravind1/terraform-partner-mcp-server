// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import "time"

// RecommendationSourceType identifies the type of recommendation source
type RecommendationSourceType string

const (
	// SourceTypeAWSComputeOptimizer is AWS Compute Optimizer (FREE)
	SourceTypeAWSComputeOptimizer RecommendationSourceType = "aws_compute_optimizer"
	// SourceTypeAWSTrustedAdvisor is AWS Trusted Advisor (requires Business/Enterprise support)
	SourceTypeAWSTrustedAdvisor RecommendationSourceType = "aws_trusted_advisor"
	// SourceTypeAWSSecurityHub is AWS Security Hub
	SourceTypeAWSSecurityHub RecommendationSourceType = "aws_security_hub"
)

// RecommendationCategory categorizes recommendations
type RecommendationCategory string

const (
	// CategorySecurity for security-related recommendations
	CategorySecurity RecommendationCategory = "security"
	// CategoryCostOptimization for cost savings recommendations
	CategoryCostOptimization RecommendationCategory = "cost_optimization"
	// CategoryPerformance for performance improvement recommendations
	CategoryPerformance RecommendationCategory = "performance"
	// CategoryFaultTolerance for reliability recommendations
	CategoryFaultTolerance RecommendationCategory = "fault_tolerance"
	// CategoryCompliance for compliance-related recommendations
	CategoryCompliance RecommendationCategory = "compliance"
)

// RecommendationSeverity indicates the urgency of a recommendation
type RecommendationSeverity string

const (
	// SeverityCritical requires immediate attention
	SeverityCritical RecommendationSeverity = "critical"
	// SeverityHigh is high priority
	SeverityHigh RecommendationSeverity = "high"
	// SeverityMedium is medium priority
	SeverityMedium RecommendationSeverity = "medium"
	// SeverityLow is low priority
	SeverityLow RecommendationSeverity = "low"
	// SeverityInfo is informational only
	SeverityInfo RecommendationSeverity = "info"
)

// RecommendationStatus indicates the current state of a recommendation
type RecommendationStatus string

const (
	// StatusOpen means the recommendation has not been addressed
	StatusOpen RecommendationStatus = "open"
	// StatusInProgress means remediation is underway
	StatusInProgress RecommendationStatus = "in_progress"
	// StatusResolved means the recommendation has been fixed
	StatusResolved RecommendationStatus = "resolved"
	// StatusSuppressed means the recommendation was intentionally ignored
	StatusSuppressed RecommendationStatus = "suppressed"
)

// Recommendation represents a finding from any recommendation source
type Recommendation struct {
	// ID is the unique identifier for this recommendation
	ID string `json:"id"`

	// Source information
	SourceID   string                   `json:"source_id"`
	SourceType RecommendationSourceType `json:"source_type"`
	SourceName string                   `json:"source_name"`

	// Original check/rule information from the source
	CheckID   string `json:"check_id,omitempty"`
	CheckName string `json:"check_name,omitempty"`

	// Classification
	Category RecommendationCategory `json:"category"`
	Severity RecommendationSeverity `json:"severity"`
	Status   RecommendationStatus   `json:"status"`

	// Human-readable information
	Title       string `json:"title"`
	Description string `json:"description"`

	// Affected infrastructure
	AffectedResources []AffectedResource `json:"affected_resources"`

	// Remediation guidance
	Remediation *RemediationGuidance `json:"remediation,omitempty"`

	// Cost information (for cost optimization recommendations)
	EstimatedSavings *CostSavings `json:"estimated_savings,omitempty"`

	// Current vs recommended configuration (for right-sizing)
	CurrentConfig     map[string]interface{} `json:"current_config,omitempty"`
	RecommendedConfig map[string]interface{} `json:"recommended_config,omitempty"`

	// Timestamps
	SyncedAt    time.Time  `json:"synced_at"`
	DetectedAt  *time.Time `json:"detected_at,omitempty"`
	ResolvedAt  *time.Time `json:"resolved_at,omitempty"`
	LastUpdated time.Time  `json:"last_updated"`

	// Source-specific metadata
	Metadata map[string]interface{} `json:"metadata,omitempty"`
}

// AffectedResource links a recommendation to infrastructure
type AffectedResource struct {
	// CloudResourceID is the cloud provider's identifier (e.g., ARN, Azure Resource ID)
	CloudResourceID string `json:"cloud_resource_id"`

	// ResourceType is the Terraform resource type (e.g., aws_instance, aws_ebs_volume)
	ResourceType string `json:"resource_type"`

	// Region where the resource is located
	Region string `json:"region,omitempty"`

	// AccountID is the cloud account containing the resource
	AccountID string `json:"account_id,omitempty"`

	// Terraform mapping (populated when linked)
	TerraformAddress TerraformAddress  `json:"terraform_address,omitempty"`
	PartnerID        PartnerResourceID `json:"partner_id,omitempty"`
	Workspace        *WorkspaceRef     `json:"workspace,omitempty"`

	// Status of this specific resource (ok, warning, error)
	Status string `json:"status"`

	// Resource-specific details from the source
	Details map[string]string `json:"details,omitempty"`

	// Current configuration of this resource
	CurrentConfig map[string]interface{} `json:"current_config,omitempty"`

	// Recommended configuration for this resource
	RecommendedConfig map[string]interface{} `json:"recommended_config,omitempty"`
}

// RemediationGuidance provides instructions for fixing a recommendation
type RemediationGuidance struct {
	// Summary is a brief description of the fix
	Summary string `json:"summary"`

	// Steps are ordered instructions for remediation
	Steps []string `json:"steps,omitempty"`

	// TerraformFix is example Terraform code to fix the issue
	TerraformFix string `json:"terraform_fix,omitempty"`

	// ConsoleURL is a direct link to the AWS/Azure/GCP console
	ConsoleURL string `json:"console_url,omitempty"`

	// DocURL is a link to relevant documentation
	DocURL string `json:"doc_url,omitempty"`

	// RiskLevel indicates the risk of applying this remediation
	RiskLevel string `json:"risk_level,omitempty"`

	// RequiresDowntime indicates if remediation requires service interruption
	RequiresDowntime bool `json:"requires_downtime,omitempty"`
}

// CostSavings represents potential cost savings from a recommendation
type CostSavings struct {
	// EstimatedMonthlySavings is the projected monthly savings
	EstimatedMonthlySavings float64 `json:"estimated_monthly_savings"`

	// Currency is the currency code (e.g., USD)
	Currency string `json:"currency"`

	// SavingsPercentage is the percentage reduction
	SavingsPercentage float64 `json:"savings_percentage,omitempty"`

	// CurrentMonthlyCost is the current monthly cost
	CurrentMonthlyCost float64 `json:"current_monthly_cost,omitempty"`

	// ProjectedMonthlyCost is the cost after remediation
	ProjectedMonthlyCost float64 `json:"projected_monthly_cost,omitempty"`
}

// RecommendationFilters for querying recommendations
type RecommendationFilters struct {
	// SourceID filters by recommendation source
	SourceID string `json:"source_id,omitempty"`

	// SourceType filters by source type
	SourceType RecommendationSourceType `json:"source_type,omitempty"`

	// Category filters by recommendation category
	Category RecommendationCategory `json:"category,omitempty"`

	// Severity filters by minimum severity
	Severity RecommendationSeverity `json:"severity,omitempty"`

	// Status filters by recommendation status
	Status RecommendationStatus `json:"status,omitempty"`

	// ResourceType filters by affected resource type
	ResourceType string `json:"resource_type,omitempty"`

	// HasTerraformLink filters to only recommendations linked to Terraform
	HasTerraformLink *bool `json:"has_terraform_link,omitempty"`

	// Limit is the maximum number of results
	Limit int `json:"limit,omitempty"`

	// Offset for pagination
	Offset int `json:"offset,omitempty"`
}

// RecommendationSummary provides aggregate statistics
type RecommendationSummary struct {
	// Total count of recommendations
	Total int `json:"total"`

	// Counts by severity
	BySeverity map[RecommendationSeverity]int `json:"by_severity"`

	// Counts by category
	ByCategory map[RecommendationCategory]int `json:"by_category"`

	// Counts by status
	ByStatus map[RecommendationStatus]int `json:"by_status"`

	// Counts by source
	BySource map[string]int `json:"by_source"`

	// Total estimated monthly savings
	TotalEstimatedSavings float64 `json:"total_estimated_savings"`

	// Currency for savings
	SavingsCurrency string `json:"savings_currency"`

	// Count of recommendations linked to Terraform
	LinkedToTerraform int `json:"linked_to_terraform"`
}

// SyncResult represents the result of syncing recommendations from a source
type SyncResult struct {
	// SourceID identifies the source that was synced
	SourceID string `json:"source_id"`

	// SourceName is the human-readable source name
	SourceName string `json:"source_name"`

	// Success indicates if the sync completed successfully
	Success bool `json:"success"`

	// RecommendationsFound is the total number found
	RecommendationsFound int `json:"recommendations_found"`

	// NewRecommendations is the count of new recommendations
	NewRecommendations int `json:"new_recommendations"`

	// UpdatedRecommendations is the count of updated recommendations
	UpdatedRecommendations int `json:"updated_recommendations"`

	// ResolvedRecommendations is the count now resolved
	ResolvedRecommendations int `json:"resolved_recommendations"`

	// Error message if sync failed
	Error string `json:"error,omitempty"`

	// SyncedAt is when the sync completed
	SyncedAt time.Time `json:"synced_at"`

	// Duration of the sync operation
	DurationMs int64 `json:"duration_ms"`
}
