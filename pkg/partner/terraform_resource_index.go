// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
)

// TerraformResourceIndex maps cloud resource IDs to their Terraform addresses.
// This enables automatic matching of AWS recommendations to Terraform-managed resources.
type TerraformResourceIndex struct {
	mu sync.RWMutex

	// resourceMap: cloudResourceID (ARN) -> TerraformResourceInfo
	resourceMap map[string]*TerraformResourceInfo

	// workspaces that have been indexed
	indexedWorkspaces map[string]bool // "org/workspace" -> true
}

// TerraformResourceInfo contains the Terraform mapping for a cloud resource
type TerraformResourceInfo struct {
	// CloudResourceID is the cloud provider ID (ARN, Azure Resource ID, etc.)
	CloudResourceID string `json:"cloud_resource_id"`

	// TerraformAddress is the resource address in Terraform (e.g., aws_instance.web)
	TerraformAddress TerraformAddress `json:"terraform_address"`

	// Workspace reference
	Workspace WorkspaceRef `json:"workspace"`

	// ResourceType is the Terraform resource type (e.g., aws_instance)
	ResourceType string `json:"resource_type"`

	// ResourceName is the Terraform resource name (e.g., web)
	ResourceName string `json:"resource_name"`

	// Module is the module path if the resource is in a module
	Module string `json:"module,omitempty"`
}

// NewTerraformResourceIndex creates a new index
func NewTerraformResourceIndex() *TerraformResourceIndex {
	return &TerraformResourceIndex{
		resourceMap:       make(map[string]*TerraformResourceInfo),
		indexedWorkspaces: make(map[string]bool),
	}
}

// IndexWorkspaceState parses Terraform state and indexes all resources
func (idx *TerraformResourceIndex) IndexWorkspaceState(org, workspace string, stateJSON []byte) error {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	// Parse the state using the TerraformState type from types.go
	var state TerraformState
	if err := json.Unmarshal(stateJSON, &state); err != nil {
		return fmt.Errorf("failed to parse terraform state: %w", err)
	}

	wsRef := WorkspaceRef{
		Organization: org,
		Workspace:    workspace,
	}

	// Index resources from the state
	// TerraformState.Resources is []TerraformResource from types.go
	for _, resource := range state.Resources {
		// Skip data sources
		if resource.Mode == "data" {
			continue
		}

		// resource.Instances is []ResourceInstance from types.go
		for _, instance := range resource.Instances {
			// Extract the cloud resource ID from attributes
			cloudID := extractCloudResourceID(resource.Type, instance.Attributes)
			if cloudID == "" {
				continue
			}

			// Build the Terraform address
			var addr string
			if resource.Module != "" {
				addr = fmt.Sprintf("%s.%s.%s", resource.Module, resource.Type, resource.Name)
			} else {
				addr = fmt.Sprintf("%s.%s", resource.Type, resource.Name)
			}

			// Handle indexed resources (count/for_each)
			if instance.IndexKey != nil {
				switch v := instance.IndexKey.(type) {
				case float64:
					addr = fmt.Sprintf("%s[%d]", addr, int(v))
				case string:
					addr = fmt.Sprintf("%s[\"%s\"]", addr, v)
				}
			}

			info := &TerraformResourceInfo{
				CloudResourceID:  cloudID,
				TerraformAddress: TerraformAddress(addr),
				Workspace:        wsRef,
				ResourceType:     resource.Type,
				ResourceName:     resource.Name,
				Module:           resource.Module,
			}

			idx.resourceMap[cloudID] = info

			// Also index by alternative IDs (some resources have multiple identifiers)
			altIDs := extractAlternativeIDs(resource.Type, instance.Attributes)
			for _, altID := range altIDs {
				if altID != cloudID {
					idx.resourceMap[altID] = info
				}
			}
		}
	}

	// Mark workspace as indexed
	wsKey := fmt.Sprintf("%s/%s", org, workspace)
	idx.indexedWorkspaces[wsKey] = true

	return nil
}

// Lookup finds the Terraform info for a cloud resource ID
func (idx *TerraformResourceIndex) Lookup(cloudResourceID string) *TerraformResourceInfo {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	return idx.resourceMap[cloudResourceID]
}

// LookupByARN tries to find a resource by ARN, handling ARN variations
func (idx *TerraformResourceIndex) LookupByARN(arn string) *TerraformResourceInfo {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	// Direct lookup
	if info := idx.resourceMap[arn]; info != nil {
		return info
	}

	// Try extracting resource ID from ARN and looking up by that
	// ARN format: arn:aws:service:region:account:resource-type/resource-id
	// or: arn:aws:service:region:account:resource-type:resource-id
	parts := strings.Split(arn, ":")
	if len(parts) >= 6 {
		resourcePart := strings.Join(parts[5:], ":")
		// Try with just the resource ID part
		if strings.Contains(resourcePart, "/") {
			resourceID := resourcePart[strings.LastIndex(resourcePart, "/")+1:]
			if info := idx.resourceMap[resourceID]; info != nil {
				return info
			}
		}
	}

	return nil
}

// IsWorkspaceIndexed checks if a workspace has been indexed
func (idx *TerraformResourceIndex) IsWorkspaceIndexed(org, workspace string) bool {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	wsKey := fmt.Sprintf("%s/%s", org, workspace)
	return idx.indexedWorkspaces[wsKey]
}

// GetIndexedWorkspaces returns the list of indexed workspaces
func (idx *TerraformResourceIndex) GetIndexedWorkspaces() []WorkspaceRef {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	workspaces := make([]WorkspaceRef, 0, len(idx.indexedWorkspaces))
	for wsKey := range idx.indexedWorkspaces {
		parts := strings.SplitN(wsKey, "/", 2)
		if len(parts) == 2 {
			workspaces = append(workspaces, WorkspaceRef{
				Organization: parts[0],
				Workspace:    parts[1],
			})
		}
	}
	return workspaces
}

// Count returns the number of indexed resources
func (idx *TerraformResourceIndex) Count() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return len(idx.resourceMap)
}

// Clear removes all indexed data
func (idx *TerraformResourceIndex) Clear() {
	idx.mu.Lock()
	defer idx.mu.Unlock()

	idx.resourceMap = make(map[string]*TerraformResourceInfo)
	idx.indexedWorkspaces = make(map[string]bool)
}

// Note: TerraformState, TerraformResource, and ResourceInstance types
// are defined in types.go and reused here for state parsing.

// extractCloudResourceID extracts the cloud resource ID from Terraform state attributes
func extractCloudResourceID(resourceType string, attrs map[string]interface{}) string {
	// Common attribute names for resource IDs
	idFields := []string{"arn", "id"}

	// Resource-specific ID fields
	switch resourceType {
	case "aws_instance":
		idFields = []string{"arn", "id"}
	case "aws_ebs_volume":
		idFields = []string{"arn", "id"}
	case "aws_s3_bucket":
		idFields = []string{"arn", "bucket", "id"}
	case "aws_security_group":
		idFields = []string{"arn", "id"}
	case "aws_lambda_function":
		idFields = []string{"arn", "function_name"}
	case "aws_db_instance":
		idFields = []string{"arn", "id", "identifier"}
	case "aws_iam_role":
		idFields = []string{"arn", "id", "name"}
	case "aws_iam_user":
		idFields = []string{"arn", "id", "name"}
	case "aws_kms_key":
		idFields = []string{"arn", "key_id", "id"}
	case "aws_vpc":
		idFields = []string{"arn", "id"}
	case "aws_subnet":
		idFields = []string{"arn", "id"}
	case "aws_lb", "aws_alb":
		idFields = []string{"arn", "id"}
	case "aws_autoscaling_group":
		idFields = []string{"arn", "id", "name"}
	}

	// Try each field in order
	for _, field := range idFields {
		if val, ok := attrs[field]; ok {
			if strVal, ok := val.(string); ok && strVal != "" {
				return strVal
			}
		}
	}

	return ""
}

// extractAlternativeIDs returns alternative identifiers for a resource
func extractAlternativeIDs(resourceType string, attrs map[string]interface{}) []string {
	var ids []string

	// Add the primary ID if present
	if id, ok := attrs["id"].(string); ok && id != "" {
		ids = append(ids, id)
	}

	// Add ARN if present
	if arn, ok := attrs["arn"].(string); ok && arn != "" {
		ids = append(ids, arn)
	}

	// Resource-specific alternative IDs
	switch resourceType {
	case "aws_instance":
		// EC2 instances might be referenced by instance ID
		if id, ok := attrs["id"].(string); ok && id != "" {
			ids = append(ids, id)
		}
	case "aws_s3_bucket":
		// S3 buckets might be referenced by bucket name
		if bucket, ok := attrs["bucket"].(string); ok && bucket != "" {
			ids = append(ids, bucket)
		}
	case "aws_lambda_function":
		// Lambda might be referenced by function name
		if fn, ok := attrs["function_name"].(string); ok && fn != "" {
			ids = append(ids, fn)
		}
	case "aws_iam_role", "aws_iam_user":
		// IAM resources might be referenced by name
		if name, ok := attrs["name"].(string); ok && name != "" {
			ids = append(ids, name)
		}
	}

	return ids
}
