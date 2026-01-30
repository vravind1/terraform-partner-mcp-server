// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"time"
)

// PartnerResourceID is a unique identifier from the partner system
type PartnerResourceID string

// TerraformAddress represents a Terraform resource address (e.g., "aws_instance.web")
type TerraformAddress string

// WorkspaceRef identifies a TFE workspace
type WorkspaceRef struct {
	Organization string `json:"organization"`
	Workspace    string `json:"workspace"`
}

// PartnerResource represents a partner's view of a managed resource
type PartnerResource struct {
	// Partner-assigned identifier
	PartnerID PartnerResourceID `json:"partner_id"`

	// Terraform resource address (e.g., "module.vpc.aws_subnet.private[0]")
	TerraformAddress TerraformAddress `json:"terraform_address"`

	// TFE workspace location
	Workspace WorkspaceRef `json:"workspace"`

	// Resource type (e.g., "aws_instance", "azurerm_virtual_machine")
	ResourceType string `json:"resource_type"`

	// Human-readable display name
	DisplayName string `json:"display_name,omitempty"`

	// Partner-defined metadata
	Metadata map[string]interface{} `json:"metadata,omitempty"`

	// Registration timestamp
	RegisteredAt time.Time `json:"registered_at"`
}

// ResourceMapping represents the mapping between partner ID and Terraform address
// Used as input for registration
type ResourceMapping struct {
	PartnerID        PartnerResourceID      `json:"partner_id"`
	TerraformAddress TerraformAddress       `json:"terraform_address"`
	Workspace        WorkspaceRef           `json:"workspace"`
	DisplayName      string                 `json:"display_name,omitempty"`
	Metadata         map[string]interface{} `json:"metadata,omitempty"`
}

// ResourceState represents the current state of a Terraform resource
type ResourceState struct {
	Address      TerraformAddress       `json:"address"`
	Type         string                 `json:"type"`
	Name         string                 `json:"name"`
	ProviderName string                 `json:"provider_name"`
	Mode         string                 `json:"mode"`            // "managed" or "data"
	Index        interface{}            `json:"index,omitempty"` // for count/for_each
	Attributes   map[string]interface{} `json:"attributes"`
	Dependencies []TerraformAddress     `json:"dependencies,omitempty"`
}

// ResolvedResource combines partner info with current Terraform state
type ResolvedResource struct {
	PartnerResource
	CurrentState *ResourceState `json:"current_state,omitempty"`
	StateError   string         `json:"state_error,omitempty"`
	LastUpdated  time.Time      `json:"last_updated"`
}

// DriftStatus represents drift detection results for a resource
type DriftStatus struct {
	PartnerID        PartnerResourceID `json:"partner_id"`
	TerraformAddress TerraformAddress  `json:"terraform_address"`
	HasDrift         bool              `json:"has_drift"`
	DriftDetails     *DriftDetails     `json:"drift_details,omitempty"`
	CheckedAt        time.Time         `json:"checked_at"`
	Error            string            `json:"error,omitempty"`
}

// DriftDetails provides specifics about detected drift
type DriftDetails struct {
	// Changed attributes (current vs expected)
	Changes []AttributeChange `json:"changes,omitempty"`

	// Resource was destroyed
	Destroyed bool `json:"destroyed,omitempty"`

	// Resource needs to be recreated
	RequiresRecreation bool `json:"requires_recreation,omitempty"`
}

// AttributeChange represents a single attribute drift
type AttributeChange struct {
	Path     string      `json:"path"`
	Expected interface{} `json:"expected,omitempty"`
	Actual   interface{} `json:"actual,omitempty"`
	Action   string      `json:"action"` // "update", "add", "remove"
}

// RemediationPreview represents the preview of remediation changes
type RemediationPreview struct {
	RunID             string           `json:"run_id"`
	RunURL            string           `json:"run_url"`
	Status            string           `json:"status"`
	AffectedResources []ResourceChange `json:"affected_resources"`
	PlanSummary       PlanSummary      `json:"plan_summary"`
}

// ResourceChange represents a planned change to a resource
type ResourceChange struct {
	PartnerID        PartnerResourceID `json:"partner_id,omitempty"`
	TerraformAddress TerraformAddress  `json:"terraform_address"`
	Action           string            `json:"action"` // "create", "update", "destroy", "replace", "no-op"
	Changes          []AttributeChange `json:"changes,omitempty"`
}

// PlanSummary provides high-level counts of planned changes
type PlanSummary struct {
	ToCreate  int `json:"to_create"`
	ToUpdate  int `json:"to_update"`
	ToDestroy int `json:"to_destroy"`
	ToReplace int `json:"to_replace"`
	NoOp      int `json:"no_op"`
}

// RemediationResult represents the result of applying remediation
type RemediationResult struct {
	RunID     string    `json:"run_id"`
	RunURL    string    `json:"run_url"`
	Status    string    `json:"status"`
	AppliedAt time.Time `json:"applied_at"`
	Message   string    `json:"message"`
}

// BulkRegistrationResult contains results of a bulk registration
type BulkRegistrationResult struct {
	Successful []PartnerResourceID `json:"successful"`
	Failed     []RegistrationError `json:"failed"`
}

// RegistrationError represents a failed registration
type RegistrationError struct {
	PartnerID PartnerResourceID `json:"partner_id"`
	Error     string            `json:"error"`
}

// TerraformState represents the structure of Terraform state JSON
type TerraformState struct {
	Version          int                  `json:"version"`
	TerraformVersion string               `json:"terraform_version"`
	Serial           int64                `json:"serial"`
	Lineage          string               `json:"lineage"`
	Outputs          map[string]Output    `json:"outputs"`
	Resources        []TerraformResource  `json:"resources"`
}

// Output represents a Terraform output in state
type Output struct {
	Value     interface{} `json:"value"`
	Type      interface{} `json:"type"`
	Sensitive bool        `json:"sensitive"`
}

// TerraformResource represents a resource in Terraform state
type TerraformResource struct {
	Mode      string              `json:"mode"` // "managed" or "data"
	Type      string              `json:"type"`
	Name      string              `json:"name"`
	Provider  string              `json:"provider"`
	Instances []ResourceInstance  `json:"instances"`
	Module    string              `json:"module,omitempty"`
}

// ResourceInstance represents a resource instance in state
type ResourceInstance struct {
	IndexKey            interface{}            `json:"index_key,omitempty"`
	SchemaVersion       int                    `json:"schema_version"`
	Attributes          map[string]interface{} `json:"attributes"`
	SensitiveAttributes []string               `json:"sensitive_attributes,omitempty"`
	Private             string                 `json:"private,omitempty"`
	Dependencies        []string               `json:"dependencies,omitempty"`
}

// ParsedAddress represents a parsed Terraform resource address
type ParsedAddress struct {
	ModulePath   string
	ResourceType string
	ResourceName string
	Index        interface{} // can be int or string
}
