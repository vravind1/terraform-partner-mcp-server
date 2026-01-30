// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// CodeChange represents a suggested code change
type CodeChange struct {
	FilePath     string `json:"file_path"`
	ResourceType string `json:"resource_type"`
	ResourceName string `json:"resource_name"`
	Attribute    string `json:"attribute"`
	OldValue     string `json:"old_value"`
	NewValue     string `json:"new_value"`
	Description  string `json:"description"`
	LineHint     string `json:"line_hint,omitempty"` // Hint for which line to look for

	// Additional context for nested block modifications
	BlockType    string            `json:"block_type,omitempty"`    // e.g., "ingress", "egress"
	BlockMatcher map[string]string `json:"block_matcher,omitempty"` // e.g., {"from_port": "22"} to find specific block
}

// GeneratedFix contains the complete fix information
type GeneratedFix struct {
	Recommendation  *Recommendation `json:"recommendation"`
	Changes         []CodeChange    `json:"changes"`
	ModifiedContent string          `json:"modified_content,omitempty"`
	PRTitle         string          `json:"pr_title"`
	PRBody          string          `json:"pr_body"`
	BranchName      string          `json:"branch_name"`
	CommitMessage   string          `json:"commit_message"`
}

// CodeGenerator generates code fixes for recommendations
type CodeGenerator struct{}

// NewCodeGenerator creates a new code generator
func NewCodeGenerator() *CodeGenerator {
	return &CodeGenerator{}
}

// GenerateFix generates a fix for a recommendation
func (g *CodeGenerator) GenerateFix(rec *Recommendation, fileContent []byte, userInput map[string]string) (*GeneratedFix, error) {
	if rec == nil {
		return nil, fmt.Errorf("recommendation is nil")
	}

	fix := &GeneratedFix{
		Recommendation: rec,
		Changes:        []CodeChange{},
	}

	// Generate changes based on recommendation type and check
	changes := g.generateChangesForRecommendation(rec, userInput)
	fix.Changes = changes

	// Apply changes to file content if provided
	if len(fileContent) > 0 && len(changes) > 0 {
		modified, err := g.applyChanges(string(fileContent), changes)
		if err != nil {
			// Log error but don't fail - return original with changes documented
			fix.ModifiedContent = string(fileContent)
		} else {
			fix.ModifiedContent = modified
		}
	}

	// Generate PR metadata
	fix.BranchName = g.generateBranchName(rec)
	fix.PRTitle = g.generatePRTitle(rec)
	fix.PRBody = g.generatePRBody(rec, changes)
	fix.CommitMessage = g.generateCommitMessage(rec)

	return fix, nil
}

// generateChangesForRecommendation generates specific changes based on the recommendation
func (g *CodeGenerator) generateChangesForRecommendation(rec *Recommendation, userInput map[string]string) []CodeChange {
	var changes []CodeChange

	// Get the affected resource
	if len(rec.AffectedResources) == 0 {
		return changes
	}

	resource := rec.AffectedResources[0]
	checkID := strings.ToLower(rec.CheckID)
	title := strings.ToLower(rec.Title)

	// Security Group - SSH open to world (EC2.19)
	if strings.Contains(checkID, "ec2.19") || (strings.Contains(title, "ssh") && strings.Contains(title, "0.0.0.0/0")) {
		newCIDR := userInput["allowed_cidr"]
		if newCIDR == "" {
			newCIDR = "10.0.0.0/8" // Default to private network
		}

		changes = append(changes, CodeChange{
			ResourceType: resource.ResourceType,
			ResourceName: extractResourceName(string(resource.TerraformAddress)),
			Attribute:    "cidr_blocks",
			OldValue:     `["0.0.0.0/0"]`,
			NewValue:     newCIDR,
			Description:  fmt.Sprintf("Restrict SSH access from 0.0.0.0/0 to %s", newCIDR),
			BlockType:    "ingress",
			BlockMatcher: map[string]string{"from_port": "22"},
		})
	}

	// Security Group - RDP open to world (EC2.18)
	if strings.Contains(checkID, "ec2.18") || (strings.Contains(title, "rdp") && strings.Contains(title, "0.0.0.0/0")) {
		newCIDR := userInput["allowed_cidr"]
		if newCIDR == "" {
			newCIDR = "10.0.0.0/8" // Default to private network
		}

		changes = append(changes, CodeChange{
			ResourceType: resource.ResourceType,
			ResourceName: extractResourceName(string(resource.TerraformAddress)),
			Attribute:    "cidr_blocks",
			OldValue:     `["0.0.0.0/0"]`,
			NewValue:     newCIDR,
			Description:  fmt.Sprintf("Restrict RDP access from 0.0.0.0/0 to %s", newCIDR),
			BlockType:    "ingress",
			BlockMatcher: map[string]string{"from_port": "3389"},
		})
	}

	// Generic unrestricted access (fallback for other security group findings)
	if (strings.Contains(title, "unrestricted") || strings.Contains(title, "0.0.0.0/0")) &&
		resource.ResourceType == "aws_security_group" &&
		len(changes) == 0 {
		newCIDR := userInput["allowed_cidr"]
		if newCIDR == "" {
			newCIDR = "10.0.0.0/8"
		}

		changes = append(changes, CodeChange{
			ResourceType: resource.ResourceType,
			ResourceName: extractResourceName(string(resource.TerraformAddress)),
			Attribute:    "cidr_blocks",
			OldValue:     `["0.0.0.0/0"]`,
			NewValue:     newCIDR,
			Description:  fmt.Sprintf("Restrict access from 0.0.0.0/0 to %s", newCIDR),
			BlockType:    "ingress",
		})
	}

	// EBS/EC2 - Encryption not enabled
	if strings.Contains(checkID, "ec2.3") || strings.Contains(checkID, "ec2.7") ||
		strings.Contains(title, "encrypt") {

		changes = append(changes, CodeChange{
			ResourceType: resource.ResourceType,
			ResourceName: extractResourceName(string(resource.TerraformAddress)),
			Attribute:    "encrypted",
			OldValue:     "false",
			NewValue:     "true",
			Description:  "Enable encryption at rest",
		})
	}

	// S3 - Versioning not enabled
	if strings.Contains(checkID, "s3.14") || strings.Contains(title, "versioning") {
		changes = append(changes, CodeChange{
			ResourceType: "aws_s3_bucket_versioning",
			ResourceName: extractResourceName(string(resource.TerraformAddress)),
			Attribute:    "status",
			OldValue:     `"Disabled"`,
			NewValue:     "Enabled",
			Description:  "Enable bucket versioning",
			BlockType:    "versioning_configuration",
		})
	}

	// EC2 - IMDSv2 not required
	if strings.Contains(checkID, "ec2.8") || strings.Contains(title, "imdsv2") ||
		strings.Contains(title, "instance metadata") {
		changes = append(changes, CodeChange{
			ResourceType: resource.ResourceType,
			ResourceName: extractResourceName(string(resource.TerraformAddress)),
			Attribute:    "http_tokens",
			OldValue:     `"optional"`,
			NewValue:     "required",
			Description:  "Require IMDSv2 for instance metadata",
			BlockType:    "metadata_options",
		})
	}

	// EC2 - Instance type (right-sizing)
	if strings.Contains(title, "oversized") || strings.Contains(title, "right-siz") ||
		rec.Category == CategoryCostOptimization {
		if rec.RecommendedConfig != nil {
			if newType, ok := rec.RecommendedConfig["instance_type"].(string); ok {
				oldType := "unknown"
				if rec.CurrentConfig != nil {
					if ot, ok := rec.CurrentConfig["instance_type"].(string); ok {
						oldType = ot
					}
				}
				changes = append(changes, CodeChange{
					ResourceType: resource.ResourceType,
					ResourceName: extractResourceName(string(resource.TerraformAddress)),
					Attribute:    "instance_type",
					OldValue:     oldType,
					NewValue:     newType,
					Description:  fmt.Sprintf("Right-size instance from %s to %s", oldType, newType),
				})
			}
		}
	}

	return changes
}

// applyChanges applies changes to HCL content using hclwrite
func (g *CodeGenerator) applyChanges(content string, changes []CodeChange) (string, error) {
	// Parse the HCL content
	file, diags := hclwrite.ParseConfig([]byte(content), "main.tf", hcl.InitialPos)
	if diags.HasErrors() {
		// Fall back to string replacement if HCL parsing fails
		return g.applyChangesStringFallback(content, changes)
	}

	body := file.Body()

	for _, change := range changes {
		// Find the resource block
		resourceBlock := g.findResourceBlock(body, change.ResourceType, change.ResourceName)
		if resourceBlock == nil {
			// Try without resource name (for cases where name doesn't match exactly)
			resourceBlock = g.findResourceBlockByType(body, change.ResourceType)
		}

		if resourceBlock == nil {
			continue
		}

		// Apply the change
		if change.BlockType != "" {
			// Need to find nested block first
			g.applyNestedBlockChange(resourceBlock.Body(), change)
		} else {
			// Direct attribute on resource
			g.setAttributeValue(resourceBlock.Body(), change.Attribute, change.NewValue)
		}
	}

	return string(file.Bytes()), nil
}

// findResourceBlock finds a resource block by type and name
func (g *CodeGenerator) findResourceBlock(body *hclwrite.Body, resourceType, resourceName string) *hclwrite.Block {
	for _, block := range body.Blocks() {
		if block.Type() == "resource" {
			labels := block.Labels()
			if len(labels) >= 2 && labels[0] == resourceType && labels[1] == resourceName {
				return block
			}
		}
	}
	return nil
}

// findResourceBlockByType finds the first resource block of a given type
func (g *CodeGenerator) findResourceBlockByType(body *hclwrite.Body, resourceType string) *hclwrite.Block {
	for _, block := range body.Blocks() {
		if block.Type() == "resource" {
			labels := block.Labels()
			if len(labels) >= 1 && labels[0] == resourceType {
				return block
			}
		}
	}
	return nil
}

// applyNestedBlockChange applies a change within a nested block
func (g *CodeGenerator) applyNestedBlockChange(body *hclwrite.Body, change CodeChange) {
	// Find matching nested block
	for _, block := range body.Blocks() {
		if block.Type() == change.BlockType {
			// If we have matchers, check them
			if len(change.BlockMatcher) > 0 {
				if g.blockMatchesCriteria(block, change.BlockMatcher) {
					g.setAttributeValue(block.Body(), change.Attribute, change.NewValue)
					return
				}
			} else {
				// No matcher, apply to first matching block type
				g.setAttributeValue(block.Body(), change.Attribute, change.NewValue)
				return
			}
		}
	}

	// If no matching block found, try all blocks of the type (for cases where matcher doesn't work)
	for _, block := range body.Blocks() {
		if block.Type() == change.BlockType {
			// Check if the block has the attribute we want to change
			if block.Body().GetAttribute(change.Attribute) != nil {
				g.setAttributeValue(block.Body(), change.Attribute, change.NewValue)
				return
			}
		}
	}
}

// blockMatchesCriteria checks if a block matches the given criteria
func (g *CodeGenerator) blockMatchesCriteria(block *hclwrite.Block, criteria map[string]string) bool {
	for attrName, expectedValue := range criteria {
		attr := block.Body().GetAttribute(attrName)
		if attr == nil {
			return false
		}
		// Get the attribute value as string and compare
		// hclwrite doesn't have easy value extraction, so we check the tokens
		tokens := attr.Expr().BuildTokens(nil)
		attrStr := string(tokens.Bytes())
		attrStr = strings.TrimSpace(attrStr)

		if !strings.Contains(attrStr, expectedValue) {
			return false
		}
	}
	return true
}

// setAttributeValue sets an attribute value in the body
func (g *CodeGenerator) setAttributeValue(body *hclwrite.Body, attrName, value string) {
	// Determine the cty value type based on the value content
	var ctyVal cty.Value

	// Handle list values like ["10.0.0.0/8"] or bracket-prefixed values
	if strings.HasPrefix(value, "[") {
		// It's explicitly a list
		listItems := g.parseListValue(value)
		if len(listItems) > 0 {
			ctyVals := make([]cty.Value, len(listItems))
			for i, item := range listItems {
				ctyVals[i] = cty.StringVal(item)
			}
			ctyVal = cty.ListVal(ctyVals)
		} else {
			// Empty list
			ctyVal = cty.ListValEmpty(cty.String)
		}
	} else if value == "true" || value == "false" {
		// Boolean value
		ctyVal = cty.BoolVal(value == "true")
	} else if g.isNumericOnly(value) {
		// Pure numeric value (no slashes, dots that look like CIDR/IP)
		var num int
		fmt.Sscanf(value, "%d", &num)
		ctyVal = cty.NumberIntVal(int64(num))
	} else if strings.Contains(value, "/") || strings.Contains(value, ".") {
		// Looks like CIDR notation or IP - treat as list of strings for cidr_blocks
		if attrName == "cidr_blocks" || attrName == "ipv6_cidr_blocks" || attrName == "prefix_list_ids" {
			ctyVal = cty.ListVal([]cty.Value{cty.StringVal(value)})
		} else {
			ctyVal = cty.StringVal(value)
		}
	} else {
		// String value
		ctyVal = cty.StringVal(value)
	}

	body.SetAttributeValue(attrName, ctyVal)
}

// isNumericOnly checks if a string contains only digits
func (g *CodeGenerator) isNumericOnly(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// parseListValue parses a list value string into individual items
func (g *CodeGenerator) parseListValue(value string) []string {
	// Remove brackets and whitespace
	value = strings.TrimPrefix(value, "[")
	value = strings.TrimSuffix(value, "]")
	value = strings.TrimSpace(value)

	if value == "" {
		return nil
	}

	// Split by comma
	parts := strings.Split(value, ",")
	var result []string
	for _, part := range parts {
		part = strings.TrimSpace(part)
		// Remove quotes
		part = strings.Trim(part, `"'`)
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}

// applyChangesStringFallback uses string replacement as a fallback
func (g *CodeGenerator) applyChangesStringFallback(content string, changes []CodeChange) (string, error) {
	modified := content

	for _, change := range changes {
		if change.OldValue != "" && change.NewValue != "" {
			// Format the new value appropriately
			newVal := change.NewValue
			if !strings.HasPrefix(newVal, "[") && !strings.HasPrefix(newVal, `"`) &&
				newVal != "true" && newVal != "false" {
				// It's a plain string that needs quotes
				newVal = fmt.Sprintf(`"%s"`, newVal)
			} else if strings.HasPrefix(newVal, "[") {
				// Already formatted as list
			} else {
				// Format as list if it looks like a CIDR
				if strings.Contains(newVal, "/") && !strings.HasPrefix(newVal, "[") {
					newVal = fmt.Sprintf(`["%s"]`, newVal)
				}
			}
			modified = strings.Replace(modified, change.OldValue, newVal, 1)
		}
	}

	return modified, nil
}

// generateBranchName creates a branch name for the fix
func (g *CodeGenerator) generateBranchName(rec *Recommendation) string {
	// Sanitize the recommendation ID for use in branch name
	id := strings.ToLower(rec.ID)
	id = regexp.MustCompile(`[^a-z0-9-]`).ReplaceAllString(id, "-")
	if len(id) > 20 {
		id = id[:20]
	}

	category := string(rec.Category)
	if len(category) > 10 {
		category = category[:10]
	}

	return fmt.Sprintf("remediation/%s-%s", category, id)
}

// generatePRTitle creates a PR title
func (g *CodeGenerator) generatePRTitle(rec *Recommendation) string {
	severity := strings.ToUpper(string(rec.Severity))
	title := rec.Title
	if len(title) > 60 {
		title = title[:57] + "..."
	}
	return fmt.Sprintf("[%s] %s", severity, title)
}

// generatePRBody creates the PR description
func (g *CodeGenerator) generatePRBody(rec *Recommendation, changes []CodeChange) string {
	var sb strings.Builder

	sb.WriteString("## Security/Cost Remediation\n\n")

	// Recommendation details
	sb.WriteString("### Recommendation\n")
	sb.WriteString(fmt.Sprintf("- **Title:** %s\n", rec.Title))
	sb.WriteString(fmt.Sprintf("- **Severity:** %s\n", rec.Severity))
	sb.WriteString(fmt.Sprintf("- **Category:** %s\n", rec.Category))
	sb.WriteString(fmt.Sprintf("- **Source:** %s\n", rec.SourceName))
	sb.WriteString("\n")

	if rec.Description != "" {
		sb.WriteString("### Description\n")
		sb.WriteString(rec.Description)
		sb.WriteString("\n\n")
	}

	// Affected resources
	sb.WriteString("### Affected Resources\n")
	for _, res := range rec.AffectedResources {
		sb.WriteString(fmt.Sprintf("- `%s`", res.TerraformAddress))
		if res.CloudResourceID != "" {
			sb.WriteString(fmt.Sprintf(" (%s)", res.CloudResourceID))
		}
		sb.WriteString("\n")
	}
	sb.WriteString("\n")

	// Changes
	if len(changes) > 0 {
		sb.WriteString("### Changes Made\n")
		for _, change := range changes {
			sb.WriteString(fmt.Sprintf("- **%s:** %s\n", change.Attribute, change.Description))
			sb.WriteString(fmt.Sprintf("  - Old: `%s`\n", change.OldValue))
			sb.WriteString(fmt.Sprintf("  - New: `%s`\n", change.NewValue))
		}
		sb.WriteString("\n")
	}

	// Remediation guidance
	if rec.Remediation != nil && rec.Remediation.Summary != "" {
		sb.WriteString("### Remediation Guidance\n")
		sb.WriteString(rec.Remediation.Summary)
		sb.WriteString("\n\n")

		if rec.Remediation.DocURL != "" {
			sb.WriteString(fmt.Sprintf("[Documentation](%s)\n\n", rec.Remediation.DocURL))
		}
	}

	// Cost savings
	if rec.EstimatedSavings != nil && rec.EstimatedSavings.EstimatedMonthlySavings > 0 {
		sb.WriteString("### Estimated Savings\n")
		sb.WriteString(fmt.Sprintf("**$%.2f/month** (%s)\n\n",
			rec.EstimatedSavings.EstimatedMonthlySavings,
			rec.EstimatedSavings.Currency))
	}

	sb.WriteString("---\n")
	sb.WriteString("*Auto-generated by Terraform MCP Server*\n")

	return sb.String()
}

// generateCommitMessage creates a commit message
func (g *CodeGenerator) generateCommitMessage(rec *Recommendation) string {
	category := string(rec.Category)
	title := rec.Title
	if len(title) > 50 {
		title = title[:47] + "..."
	}

	return fmt.Sprintf("fix(%s): %s\n\nRemediation for %s recommendation.\nSource: %s\nSeverity: %s",
		category, title, rec.Category, rec.SourceName, rec.Severity)
}

// extractResourceName extracts the resource name from a Terraform address
func extractResourceName(address string) string {
	// address format: resource_type.name or module.x.resource_type.name
	parts := strings.Split(address, ".")
	if len(parts) >= 2 {
		return parts[len(parts)-1]
	}
	return address
}

// GetChangeDescription returns a human-readable description of changes
func (g *CodeGenerator) GetChangeDescription(changes []CodeChange) string {
	if len(changes) == 0 {
		return "No specific code changes identified"
	}

	var descriptions []string
	for _, change := range changes {
		descriptions = append(descriptions, fmt.Sprintf("• %s: %s", change.Attribute, change.Description))
	}

	return strings.Join(descriptions, "\n")
}
