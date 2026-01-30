// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"context"
	"time"
)

// RecommendationSource is the interface that all recommendation providers must implement.
// This enables a pluggable architecture where different sources (AWS Compute Optimizer,
// Trusted Advisor, Security Hub, etc.) can be added without changing core logic.
type RecommendationSource interface {
	// Identity methods

	// ID returns the unique identifier for this source instance
	ID() string

	// Name returns a human-readable name for display
	Name() string

	// Type returns the source type (aws_security_hub, aws_compute_optimizer, etc.)
	Type() RecommendationSourceType

	// Categories returns the recommendation categories this source provides
	Categories() []RecommendationCategory

	// Configuration methods

	// IsConfigured returns true if the source has valid configuration
	IsConfigured() bool

	// ValidateConfig checks if the current configuration is valid
	ValidateConfig(ctx context.Context) error

	// Data retrieval methods

	// Sync fetches all recommendations from the source
	// This is the main method for pulling data
	Sync(ctx context.Context) ([]Recommendation, error)

	// GetRecommendation fetches details for a specific recommendation
	GetRecommendation(ctx context.Context, recommendationID string) (*Recommendation, error)

	// Status methods

	// LastSyncTime returns the time of the last successful sync
	LastSyncTime() *time.Time

	// LastError returns the error from the last sync attempt, if any
	LastError() error

	// SyncStatus returns detailed sync status information
	SyncStatus() *SourceSyncStatus
}

// SourceConfig holds configuration for creating a recommendation source
type SourceConfig struct {
	// Type is the source type to create
	Type RecommendationSourceType `json:"type"`

	// Enabled indicates if this source should be active
	Enabled bool `json:"enabled"`

	// Categories to fetch (empty means all supported categories)
	Categories []RecommendationCategory `json:"categories,omitempty"`

	// Config holds source-specific configuration
	// For AWS: region, account_id, etc.
	Config map[string]string `json:"config,omitempty"`
}

// SourceSyncStatus provides detailed information about a source's sync state
type SourceSyncStatus struct {
	// SourceID identifies the source
	SourceID string `json:"source_id"`

	// SourceName is the display name
	SourceName string `json:"source_name"`

	// SourceType is the source type
	SourceType RecommendationSourceType `json:"source_type"`

	// IsConfigured indicates if the source is properly configured
	IsConfigured bool `json:"is_configured"`

	// LastSyncTime is when the last sync occurred
	LastSyncTime *time.Time `json:"last_sync_time,omitempty"`

	// LastSyncSuccess indicates if the last sync was successful
	LastSyncSuccess bool `json:"last_sync_success"`

	// LastSyncError contains the error message if last sync failed
	LastSyncError string `json:"last_sync_error,omitempty"`

	// RecommendationCount is the number of recommendations from this source
	RecommendationCount int `json:"recommendation_count"`

	// SupportedCategories lists all categories this source can provide
	SupportedCategories []RecommendationCategory `json:"supported_categories"`

	// EnabledCategories lists the currently enabled categories
	EnabledCategories []RecommendationCategory `json:"enabled_categories"`
}

// SourceInfo provides metadata about a recommendation source type
type SourceInfo struct {
	// Type is the source type identifier
	Type RecommendationSourceType `json:"type"`

	// Name is a human-readable name
	Name string `json:"name"`

	// Description describes what this source provides
	Description string `json:"description"`

	// SupportedCategories lists all categories this source can provide
	SupportedCategories []RecommendationCategory `json:"supported_categories"`

	// RequiredConfig lists required configuration keys
	RequiredConfig []string `json:"required_config"`

	// OptionalConfig lists optional configuration keys
	OptionalConfig []string `json:"optional_config,omitempty"`

	// RequiresPaidPlan indicates if this source requires a paid subscription
	RequiresPaidPlan bool `json:"requires_paid_plan"`

	// PlanDetails describes what plan is required (if RequiresPaidPlan is true)
	PlanDetails string `json:"plan_details,omitempty"`
}

// GetSourceInfo returns metadata about known source types
func GetSourceInfo(sourceType RecommendationSourceType) *SourceInfo {
	switch sourceType {
	case SourceTypeAWSComputeOptimizer:
		return &SourceInfo{
			Type:        SourceTypeAWSComputeOptimizer,
			Name:        "AWS Compute Optimizer",
			Description: "Provides right-sizing recommendations for EC2 instances, EBS volumes, Lambda functions, and Auto Scaling groups. FREE - no support plan required.",
			SupportedCategories: []RecommendationCategory{
				CategoryCostOptimization,
				CategoryPerformance,
			},
			RequiredConfig:   []string{"aws_region"},
			OptionalConfig:   []string{"resource_types", "account_ids"},
			RequiresPaidPlan: false,
		}
	case SourceTypeAWSTrustedAdvisor:
		return &SourceInfo{
			Type:        SourceTypeAWSTrustedAdvisor,
			Name:        "AWS Trusted Advisor",
			Description: "Provides recommendations across security, cost optimization, performance, fault tolerance, and service limits.",
			SupportedCategories: []RecommendationCategory{
				CategorySecurity,
				CategoryCostOptimization,
				CategoryPerformance,
				CategoryFaultTolerance,
			},
			RequiredConfig:   []string{},
			OptionalConfig:   []string{"categories"},
			RequiresPaidPlan: true,
			PlanDetails:      "Requires AWS Business Support ($29/month minimum) or Enterprise Support",
		}
	case SourceTypeAWSSecurityHub:
		return &SourceInfo{
			Type:        SourceTypeAWSSecurityHub,
			Name:        "AWS Security Hub",
			Description: "Aggregates security findings from AWS services and third-party tools.",
			SupportedCategories: []RecommendationCategory{
				CategorySecurity,
				CategoryCompliance,
			},
			RequiredConfig:   []string{"aws_region"},
			OptionalConfig:   []string{"standards"},
			RequiresPaidPlan: false,
			PlanDetails:      "30-day free trial, then pay-per-finding",
		}
	default:
		return nil
	}
}

// ListAvailableSources returns information about all known source types
func ListAvailableSources() []*SourceInfo {
	return []*SourceInfo{
		GetSourceInfo(SourceTypeAWSComputeOptimizer),
		GetSourceInfo(SourceTypeAWSTrustedAdvisor),
		GetSourceInfo(SourceTypeAWSSecurityHub),
	}
}

// BaseSource provides common functionality for recommendation sources
type BaseSource struct {
	id             string
	name           string
	sourceType     RecommendationSourceType
	categories     []RecommendationCategory
	configured     bool
	lastSync       *time.Time
	lastError      error
	lastSyncResult *SyncResult
}

// ID returns the source ID
func (s *BaseSource) ID() string {
	return s.id
}

// Name returns the source name
func (s *BaseSource) Name() string {
	return s.name
}

// Type returns the source type
func (s *BaseSource) Type() RecommendationSourceType {
	return s.sourceType
}

// Categories returns the enabled categories
func (s *BaseSource) Categories() []RecommendationCategory {
	return s.categories
}

// IsConfigured returns true if the source is configured
func (s *BaseSource) IsConfigured() bool {
	return s.configured
}

// LastSyncTime returns the time of the last sync
func (s *BaseSource) LastSyncTime() *time.Time {
	return s.lastSync
}

// LastError returns the last error
func (s *BaseSource) LastError() error {
	return s.lastError
}

// SetLastSync updates the last sync time and error
func (s *BaseSource) SetLastSync(t time.Time, err error) {
	s.lastSync = &t
	s.lastError = err
}

// SetID sets the source ID
func (s *BaseSource) SetID(id string) {
	s.id = id
}

// SetName sets the source name
func (s *BaseSource) SetName(name string) {
	s.name = name
}

// SetSourceType sets the source type
func (s *BaseSource) SetSourceType(sourceType RecommendationSourceType) {
	s.sourceType = sourceType
}

// SetCategories sets the enabled categories
func (s *BaseSource) SetCategories(categories []RecommendationCategory) {
	s.categories = categories
}

// SetConfigured sets whether the source is configured
func (s *BaseSource) SetConfigured(configured bool) {
	s.configured = configured
}

// SetType sets the source type (alias for SetSourceType)
func (s *BaseSource) SetType(sourceType RecommendationSourceType) {
	s.sourceType = sourceType
}

// SetLastSyncTime sets the last sync time
func (s *BaseSource) SetLastSyncTime(t *time.Time) {
	s.lastSync = t
}

// SetLastError sets the last error
func (s *BaseSource) SetLastError(err error) {
	s.lastError = err
}

// SyncStatus returns the current sync status
func (s *BaseSource) SyncStatus() *SourceSyncStatus {
	status := &SourceSyncStatus{
		SourceID:            s.id,
		SourceName:          s.name,
		SourceType:          s.sourceType,
		IsConfigured:        s.configured,
		LastSyncTime:        s.lastSync,
		SupportedCategories: s.categories,
		EnabledCategories:   s.categories,
	}

	if s.lastError != nil {
		status.LastSyncSuccess = false
		status.LastSyncError = s.lastError.Error()
	} else if s.lastSync != nil {
		status.LastSyncSuccess = true
	}

	return status
}
