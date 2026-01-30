// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// ResourceRegistry provides in-memory storage for partner resource mappings.
// It is session-scoped and provides thread-safe operations.
type ResourceRegistry struct {
	mu sync.RWMutex

	// Primary index: partner ID -> resource
	byPartnerID map[PartnerResourceID]*PartnerResource

	// Secondary index: terraform address (with workspace) -> partner ID
	// Key format: "org/workspace/address"
	byTFAddress map[string]PartnerResourceID

	// Workspace index: workspace -> list of partner IDs
	// Key format: "org/workspace"
	byWorkspace map[string][]PartnerResourceID
}

// NewResourceRegistry creates a new empty resource registry
func NewResourceRegistry() *ResourceRegistry {
	return &ResourceRegistry{
		byPartnerID: make(map[PartnerResourceID]*PartnerResource),
		byTFAddress: make(map[string]PartnerResourceID),
		byWorkspace: make(map[string][]PartnerResourceID),
	}
}

// Register adds or updates a resource mapping
func (r *ResourceRegistry) Register(mapping ResourceMapping) (*PartnerResource, error) {
	if mapping.PartnerID == "" {
		return nil, fmt.Errorf("partner_id is required")
	}
	if mapping.TerraformAddress == "" {
		return nil, fmt.Errorf("terraform_address is required")
	}
	if mapping.Workspace.Organization == "" || mapping.Workspace.Workspace == "" {
		return nil, fmt.Errorf("workspace organization and name are required")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	// Extract resource type from address
	resourceType := extractResourceType(mapping.TerraformAddress)

	// Create the partner resource
	resource := &PartnerResource{
		PartnerID:        mapping.PartnerID,
		TerraformAddress: mapping.TerraformAddress,
		Workspace:        mapping.Workspace,
		ResourceType:     resourceType,
		DisplayName:      mapping.DisplayName,
		Metadata:         mapping.Metadata,
		RegisteredAt:     time.Now(),
	}

	// Check if this partner ID already exists (update case)
	if existing, exists := r.byPartnerID[mapping.PartnerID]; exists {
		// Remove old TF address index
		oldTFKey := tfAddressKey(existing.Workspace, existing.TerraformAddress)
		delete(r.byTFAddress, oldTFKey)

		// Remove from old workspace index if workspace changed
		if existing.Workspace != mapping.Workspace {
			r.removeFromWorkspaceIndex(existing.Workspace, mapping.PartnerID)
		}
	}

	// Store in primary index
	r.byPartnerID[mapping.PartnerID] = resource

	// Store in TF address index
	tfKey := tfAddressKey(mapping.Workspace, mapping.TerraformAddress)
	r.byTFAddress[tfKey] = mapping.PartnerID

	// Store in workspace index
	wsKey := workspaceKey(mapping.Workspace)
	if !r.isInWorkspaceIndex(wsKey, mapping.PartnerID) {
		r.byWorkspace[wsKey] = append(r.byWorkspace[wsKey], mapping.PartnerID)
	}

	return resource, nil
}

// RegisterBulk registers multiple resources atomically
func (r *ResourceRegistry) RegisterBulk(mappings []ResourceMapping) *BulkRegistrationResult {
	result := &BulkRegistrationResult{
		Successful: make([]PartnerResourceID, 0, len(mappings)),
		Failed:     make([]RegistrationError, 0),
	}

	for _, mapping := range mappings {
		_, err := r.Register(mapping)
		if err != nil {
			result.Failed = append(result.Failed, RegistrationError{
				PartnerID: mapping.PartnerID,
				Error:     err.Error(),
			})
		} else {
			result.Successful = append(result.Successful, mapping.PartnerID)
		}
	}

	return result
}

// GetByPartnerID retrieves a resource by partner ID
func (r *ResourceRegistry) GetByPartnerID(id PartnerResourceID) (*PartnerResource, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	resource, exists := r.byPartnerID[id]
	if !exists {
		return nil, false
	}

	// Return a copy to prevent external modification
	copy := *resource
	return &copy, true
}

// GetByTerraformAddress retrieves a resource by TF address and workspace
func (r *ResourceRegistry) GetByTerraformAddress(workspace WorkspaceRef, address TerraformAddress) (*PartnerResource, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	tfKey := tfAddressKey(workspace, address)
	partnerID, exists := r.byTFAddress[tfKey]
	if !exists {
		return nil, false
	}

	resource, exists := r.byPartnerID[partnerID]
	if !exists {
		return nil, false
	}

	// Return a copy
	copy := *resource
	return &copy, true
}

// ListByWorkspace returns all resources in a workspace
func (r *ResourceRegistry) ListByWorkspace(workspace WorkspaceRef) []*PartnerResource {
	r.mu.RLock()
	defer r.mu.RUnlock()

	wsKey := workspaceKey(workspace)
	partnerIDs, exists := r.byWorkspace[wsKey]
	if !exists {
		return nil
	}

	resources := make([]*PartnerResource, 0, len(partnerIDs))
	for _, id := range partnerIDs {
		if resource, exists := r.byPartnerID[id]; exists {
			copy := *resource
			resources = append(resources, &copy)
		}
	}

	return resources
}

// ListAll returns all registered resources
func (r *ResourceRegistry) ListAll() []*PartnerResource {
	r.mu.RLock()
	defer r.mu.RUnlock()

	resources := make([]*PartnerResource, 0, len(r.byPartnerID))
	for _, resource := range r.byPartnerID {
		copy := *resource
		resources = append(resources, &copy)
	}

	return resources
}

// Remove removes a resource from the registry
func (r *ResourceRegistry) Remove(id PartnerResourceID) bool {
	r.mu.Lock()
	defer r.mu.Unlock()

	resource, exists := r.byPartnerID[id]
	if !exists {
		return false
	}

	// Remove from primary index
	delete(r.byPartnerID, id)

	// Remove from TF address index
	tfKey := tfAddressKey(resource.Workspace, resource.TerraformAddress)
	delete(r.byTFAddress, tfKey)

	// Remove from workspace index
	r.removeFromWorkspaceIndex(resource.Workspace, id)

	return true
}

// Clear removes all resources from the registry
func (r *ResourceRegistry) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.byPartnerID = make(map[PartnerResourceID]*PartnerResource)
	r.byTFAddress = make(map[string]PartnerResourceID)
	r.byWorkspace = make(map[string][]PartnerResourceID)
}

// Count returns the number of registered resources
func (r *ResourceRegistry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return len(r.byPartnerID)
}

// Helper functions

func workspaceKey(ws WorkspaceRef) string {
	return fmt.Sprintf("%s/%s", ws.Organization, ws.Workspace)
}

func tfAddressKey(ws WorkspaceRef, addr TerraformAddress) string {
	return fmt.Sprintf("%s/%s/%s", ws.Organization, ws.Workspace, addr)
}

func (r *ResourceRegistry) removeFromWorkspaceIndex(ws WorkspaceRef, id PartnerResourceID) {
	wsKey := workspaceKey(ws)
	ids := r.byWorkspace[wsKey]
	for i, existingID := range ids {
		if existingID == id {
			r.byWorkspace[wsKey] = append(ids[:i], ids[i+1:]...)
			break
		}
	}
	// Clean up empty workspace entries
	if len(r.byWorkspace[wsKey]) == 0 {
		delete(r.byWorkspace, wsKey)
	}
}

func (r *ResourceRegistry) isInWorkspaceIndex(wsKey string, id PartnerResourceID) bool {
	ids := r.byWorkspace[wsKey]
	for _, existingID := range ids {
		if existingID == id {
			return true
		}
	}
	return false
}

// extractResourceType extracts the resource type from a Terraform address
// e.g., "aws_instance.web" -> "aws_instance"
// e.g., "module.vpc.aws_subnet.private[0]" -> "aws_subnet"
func extractResourceType(addr TerraformAddress) string {
	addrStr := string(addr)

	// Remove module prefix if present
	parts := strings.Split(addrStr, ".")
	if len(parts) < 2 {
		return ""
	}

	// Find the resource type (comes before the resource name)
	// Handle: resource_type.name, module.name.resource_type.name, etc.
	for i := len(parts) - 2; i >= 0; i-- {
		part := parts[i]
		// Skip "module" and module names
		if part == "module" || (i > 0 && parts[i-1] == "module") {
			continue
		}
		// Skip index notation
		if strings.Contains(part, "[") {
			part = strings.Split(part, "[")[0]
		}
		// Resource types typically contain underscores (aws_instance, azurerm_resource_group)
		if strings.Contains(part, "_") {
			return part
		}
	}

	// Fallback: return the second-to-last part
	lastPart := parts[len(parts)-2]
	if idx := strings.Index(lastPart, "["); idx != -1 {
		lastPart = lastPart[:idx]
	}
	return lastPart
}
