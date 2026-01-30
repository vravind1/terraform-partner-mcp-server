#!/bin/bash
################################################################################
# Step 4: Test MCP Server via CLI
#
# This script builds and tests the MCP server functionality directly
################################################################################

set -e

# Load environment
source "$(dirname "$0")/env.sh"
source "$(dirname "$0")/../.workspace"

SCRIPT_DIR="$(dirname "$0")"
PROJECT_ROOT="$SCRIPT_DIR/../.."

echo "=============================================="
echo "Step 4: Testing MCP Server CLI Workflow"
echo "=============================================="
echo ""

# Build MCP server
echo "Building MCP server..."
cd "$PROJECT_ROOT"
go build -o /tmp/terraform-mcp-server ./cmd/terraform-mcp-server
echo "Build successful!"
echo ""

# Test 1: Verify workspace access
echo "=============================================="
echo "Test 1: Verify HCP Terraform Access"
echo "=============================================="
echo ""

WORKSPACE_INFO=$(curl -s \
  -H "Authorization: Bearer $TFE_TOKEN" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID")

echo "Workspace: $(echo $WORKSPACE_INFO | jq -r '.data.attributes.name')"
echo "ID: $(echo $WORKSPACE_INFO | jq -r '.data.id')"
echo "Execution Mode: $(echo $WORKSPACE_INFO | jq -r '.data.attributes."execution-mode"')"
echo "VCS Repo: $(echo $WORKSPACE_INFO | jq -r '.data.attributes."vcs-repo".identifier // "None (CLI-driven)"')"
echo ""

# Test 2: Get current state
echo "=============================================="
echo "Test 2: Get Current Terraform State"
echo "=============================================="
echo ""

STATE_VERSION=$(curl -s \
  -H "Authorization: Bearer $TFE_TOKEN" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID/current-state-version")

STATE_URL=$(echo $STATE_VERSION | jq -r '.data.attributes."hosted-state-download-url"')
STATE=$(curl -s "$STATE_URL")

echo "Resources in state:"
echo "$STATE" | jq -r '.resources[] | "  - \(.type).\(.name)"'
echo ""

# Test 3: Check Security Hub for findings related to our resources
echo "=============================================="
echo "Test 3: Query Security Hub Findings"
echo "=============================================="
echo ""

SG_ID=$(echo "$STATE" | jq -r '.resources[] | select(.type == "aws_security_group") | .instances[0].attributes.id')
S3_BUCKET=$(echo "$STATE" | jq -r '.resources[] | select(.type == "aws_s3_bucket") | .instances[0].attributes.id')

echo "Security Group ID: $SG_ID"
echo "S3 Bucket: $S3_BUCKET"
echo ""

echo "Searching for findings related to security group..."
SG_FINDINGS=$(aws securityhub get-findings \
  --region $AWS_REGION \
  --filters "{
    \"ResourceId\": [{\"Value\": \"$SG_ID\", \"Comparison\": \"CONTAINS\"}],
    \"RecordState\": [{\"Value\": \"ACTIVE\", \"Comparison\": \"EQUALS\"}]
  }" \
  --query 'Findings[*].{Title: Title, Severity: Severity.Label, Id: Id}' \
  --output json 2>/dev/null || echo "[]")

echo "Security Group Findings:"
echo "$SG_FINDINGS" | jq -r '.[] | "  - [\(.Severity)] \(.Title)"' 2>/dev/null || echo "  No findings found for this security group"
echo ""

# Save findings for later
echo "$SG_FINDINGS" > "$SCRIPT_DIR/../.findings.json"

# Test 4: Download and display current configuration
echo "=============================================="
echo "Test 4: Current Terraform Configuration"
echo "=============================================="
echo ""

CV_LIST=$(curl -s \
  -H "Authorization: Bearer $TFE_TOKEN" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID/configuration-versions?page%5Bsize%5D=1")

CV_ID=$(echo $CV_LIST | jq -r '.data[0].id')

echo "Current Configuration Version: $CV_ID"
echo ""
echo "Security Group Configuration (current - VULNERABLE):"
echo "-----------------------------------------------------"

# Download and extract current config
curl -s \
  -H "Authorization: Bearer $TFE_TOKEN" \
  "https://app.terraform.io/api/v2/configuration-versions/$CV_ID/download" > /tmp/current_config.tar.gz

mkdir -p /tmp/current_config
cd /tmp/current_config
tar -xzf /tmp/current_config.tar.gz 2>/dev/null || true
cd - > /dev/null

grep -A 30 "resource \"aws_security_group\"" /tmp/current_config/main.tf 2>/dev/null | head -35 || echo "Could not extract configuration"

echo ""
echo "=============================================="
echo "CLI Tests Complete"
echo "=============================================="
echo ""
echo "Next Steps:"
echo "  1. If findings exist: Run ./05-apply-remediation.sh"
echo "  2. Or test via Claude Desktop with MCP server"
echo ""
echo "To test with Claude Desktop:"
echo "  - Ensure claude_desktop_config.json has the correct tokens"
echo "  - Start a conversation and ask Claude to:"
echo "    'Check security recommendations for my Terraform workspaces'"
