// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/hashicorp/go-tfe"
)

// StateParser handles fetching and parsing Terraform state from TFE/TFC
type StateParser struct {
	tfeClient *tfe.Client
}

// NewStateParser creates a new state parser with the given TFE client
func NewStateParser(client *tfe.Client) *StateParser {
	return &StateParser{tfeClient: client}
}

// FetchCurrentState retrieves and parses the current state for a workspace
func (p *StateParser) FetchCurrentState(ctx context.Context, workspace WorkspaceRef) (*TerraformState, error) {
	// 1. Get workspace by org/name
	ws, err := p.tfeClient.Workspaces.Read(ctx, workspace.Organization, workspace.Workspace)
	if err != nil {
		return nil, fmt.Errorf("failed to read workspace '%s/%s': %w", workspace.Organization, workspace.Workspace, err)
	}

	// 2. Get current state version
	stateVersion, err := p.tfeClient.StateVersions.ReadCurrent(ctx, ws.ID)
	if err != nil {
		return nil, fmt.Errorf("failed to read current state version: %w", err)
	}

	if stateVersion.DownloadURL == "" {
		return nil, fmt.Errorf("no state download URL available - workspace may not have any state")
	}

	// 3. Download state content
	stateData, err := p.tfeClient.StateVersions.Download(ctx, stateVersion.DownloadURL)
	if err != nil {
		return nil, fmt.Errorf("failed to download state: %w", err)
	}

	// 4. Parse JSON state
	var state TerraformState
	if err := json.Unmarshal(stateData, &state); err != nil {
		return nil, fmt.Errorf("failed to parse state JSON: %w", err)
	}

	return &state, nil
}

// GetResourceState extracts a specific resource's state by address
func (p *StateParser) GetResourceState(state *TerraformState, address TerraformAddress) (*ResourceState, error) {
	parsed, err := ParseResourceAddress(address)
	if err != nil {
		return nil, fmt.Errorf("failed to parse address '%s': %w", address, err)
	}

	for _, resource := range state.Resources {
		// Check if module matches
		resourceModule := resource.Module
		if resourceModule == "" {
			resourceModule = "" // root module
		}

		if !moduleMatches(parsed.ModulePath, resourceModule) {
			continue
		}

		// Check type and name
		if resource.Type != parsed.ResourceType || resource.Name != parsed.ResourceName {
			continue
		}

		// Find the matching instance
		for _, instance := range resource.Instances {
			if indexMatches(parsed.Index, instance.IndexKey) {
				// Convert dependencies to TerraformAddress
				deps := make([]TerraformAddress, 0, len(instance.Dependencies))
				for _, dep := range instance.Dependencies {
					deps = append(deps, TerraformAddress(dep))
				}

				return &ResourceState{
					Address:      address,
					Type:         resource.Type,
					Name:         resource.Name,
					ProviderName: resource.Provider,
					Mode:         resource.Mode,
					Index:        instance.IndexKey,
					Attributes:   instance.Attributes,
					Dependencies: deps,
				}, nil
			}
		}
	}

	return nil, fmt.Errorf("resource '%s' not found in state", address)
}

// ListAllResources returns all resources in the state as ResourceState objects
func (p *StateParser) ListAllResources(state *TerraformState) []ResourceState {
	var resources []ResourceState

	for _, resource := range state.Resources {
		for _, instance := range resource.Instances {
			// Build the full address
			addr := buildResourceAddress(resource.Module, resource.Type, resource.Name, instance.IndexKey)

			// Convert dependencies
			deps := make([]TerraformAddress, 0, len(instance.Dependencies))
			for _, dep := range instance.Dependencies {
				deps = append(deps, TerraformAddress(dep))
			}

			resources = append(resources, ResourceState{
				Address:      TerraformAddress(addr),
				Type:         resource.Type,
				Name:         resource.Name,
				ProviderName: resource.Provider,
				Mode:         resource.Mode,
				Index:        instance.IndexKey,
				Attributes:   instance.Attributes,
				Dependencies: deps,
			})
		}
	}

	return resources
}

// GetResourcesByType returns all resources of a specific type
func (p *StateParser) GetResourcesByType(state *TerraformState, resourceType string) []ResourceState {
	var resources []ResourceState

	for _, resource := range state.Resources {
		if resource.Type != resourceType {
			continue
		}

		for _, instance := range resource.Instances {
			addr := buildResourceAddress(resource.Module, resource.Type, resource.Name, instance.IndexKey)

			deps := make([]TerraformAddress, 0, len(instance.Dependencies))
			for _, dep := range instance.Dependencies {
				deps = append(deps, TerraformAddress(dep))
			}

			resources = append(resources, ResourceState{
				Address:      TerraformAddress(addr),
				Type:         resource.Type,
				Name:         resource.Name,
				ProviderName: resource.Provider,
				Mode:         resource.Mode,
				Index:        instance.IndexKey,
				Attributes:   instance.Attributes,
				Dependencies: deps,
			})
		}
	}

	return resources
}

// ParseResourceAddress parses a Terraform resource address into its components
// Supports formats:
//   - resource_type.name
//   - resource_type.name[0]
//   - resource_type.name["key"]
//   - module.name.resource_type.name
//   - module.name.module.subname.resource_type.name[0]
func ParseResourceAddress(addr TerraformAddress) (*ParsedAddress, error) {
	addrStr := string(addr)
	if addrStr == "" {
		return nil, fmt.Errorf("empty address")
	}

	// Extract index if present
	var index interface{}
	indexRegex := regexp.MustCompile(`\[([^\]]+)\]$`)
	if matches := indexRegex.FindStringSubmatch(addrStr); len(matches) > 1 {
		indexStr := matches[1]
		// Remove the index from the address for further parsing
		addrStr = addrStr[:len(addrStr)-len(matches[0])]

		// Try to parse as integer
		if i, err := strconv.Atoi(indexStr); err == nil {
			index = i
		} else {
			// It's a string key (remove quotes if present)
			index = strings.Trim(indexStr, `"'`)
		}
	}

	parts := strings.Split(addrStr, ".")
	if len(parts) < 2 {
		return nil, fmt.Errorf("invalid address format: need at least type.name")
	}

	// Find where the module path ends and resource starts
	// Module paths are: module.name[.module.name...]
	// Resource is: type.name
	var moduleParts []string
	var resourceType, resourceName string

	i := 0
	for i < len(parts)-1 {
		if parts[i] == "module" && i+1 < len(parts) {
			moduleParts = append(moduleParts, parts[i], parts[i+1])
			i += 2
		} else {
			break
		}
	}

	// Remaining should be type.name
	remaining := parts[i:]
	if len(remaining) < 2 {
		return nil, fmt.Errorf("invalid address: missing resource type or name")
	}

	resourceType = remaining[0]
	resourceName = remaining[1]

	// If there are more parts after type.name, it might be a nested path
	// For now, we just use the last two parts
	if len(remaining) > 2 {
		resourceType = remaining[len(remaining)-2]
		resourceName = remaining[len(remaining)-1]
	}

	modulePath := ""
	if len(moduleParts) > 0 {
		modulePath = strings.Join(moduleParts, ".")
	}

	return &ParsedAddress{
		ModulePath:   modulePath,
		ResourceType: resourceType,
		ResourceName: resourceName,
		Index:        index,
	}, nil
}

// Helper functions

func moduleMatches(parsed string, actual string) bool {
	// Both empty = root module
	if parsed == "" && actual == "" {
		return true
	}
	return parsed == actual
}

func indexMatches(parsed interface{}, actual interface{}) bool {
	// Both nil = no index (single instance)
	if parsed == nil && actual == nil {
		return true
	}
	// One is nil but not the other
	if parsed == nil || actual == nil {
		// If parsed is nil, we match any index
		if parsed == nil {
			return true
		}
		return false
	}
	// Compare values
	return fmt.Sprintf("%v", parsed) == fmt.Sprintf("%v", actual)
}

func buildResourceAddress(module, resourceType, resourceName string, index interface{}) string {
	var addr string
	if module != "" {
		addr = module + "."
	}
	addr += resourceType + "." + resourceName

	if index != nil {
		switch v := index.(type) {
		case int:
			addr += fmt.Sprintf("[%d]", v)
		case float64:
			addr += fmt.Sprintf("[%d]", int(v))
		case string:
			addr += fmt.Sprintf("[%q]", v)
		default:
			addr += fmt.Sprintf("[%v]", v)
		}
	}

	return addr
}
