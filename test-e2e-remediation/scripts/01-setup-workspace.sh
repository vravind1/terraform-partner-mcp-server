#!/bin/bash
################################################################################
# Step 1: Setup HCP Terraform Workspace
#
# This script creates a new workspace and configures AWS credentials
################################################################################

set -e

# Load environment
source "$(dirname "$0")/env.sh"

echo "=============================================="
echo "Step 1: Creating HCP Terraform Workspace"
echo "=============================================="

WORKSPACE_NAME="e2e-remediation-test-$(date +%Y%m%d-%H%M%S)"

echo "Organization: $TFE_ORG"
echo "Workspace: $WORKSPACE_NAME"
echo ""

# Create workspace
echo "Creating workspace..."
WORKSPACE_RESPONSE=$(curl -s -X POST \
  -H "Authorization: Bearer $TFE_TOKEN" \
  -H "Content-Type: application/vnd.api+json" \
  "https://app.terraform.io/api/v2/organizations/$TFE_ORG/workspaces" \
  -d "{
    \"data\": {
      \"type\": \"workspaces\",
      \"attributes\": {
        \"name\": \"$WORKSPACE_NAME\",
        \"execution-mode\": \"remote\",
        \"auto-apply\": false,
        \"terraform-version\": \"1.6.0\",
        \"description\": \"E2E Remediation Test - Security violations for MCP testing\"
      }
    }
  }")

WORKSPACE_ID=$(echo $WORKSPACE_RESPONSE | jq -r '.data.id')

if [ "$WORKSPACE_ID" == "null" ] || [ -z "$WORKSPACE_ID" ]; then
  echo "ERROR: Failed to create workspace"
  echo $WORKSPACE_RESPONSE | jq .
  exit 1
fi

echo "Workspace created: $WORKSPACE_ID"

# Save workspace info
echo "WORKSPACE_NAME=$WORKSPACE_NAME" > "$(dirname "$0")/../.workspace"
echo "WORKSPACE_ID=$WORKSPACE_ID" >> "$(dirname "$0")/../.workspace"

echo ""
echo "Setting AWS credentials as workspace variables..."

# AWS_ACCESS_KEY_ID
curl -s -X POST \
  -H "Authorization: Bearer $TFE_TOKEN" \
  -H "Content-Type: application/vnd.api+json" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID/vars" \
  -d "{
    \"data\": {
      \"type\": \"vars\",
      \"attributes\": {
        \"key\": \"AWS_ACCESS_KEY_ID\",
        \"value\": \"$AWS_ACCESS_KEY_ID\",
        \"category\": \"env\",
        \"sensitive\": false
      }
    }
  }" > /dev/null

echo "  AWS_ACCESS_KEY_ID: Set"

# AWS_SECRET_ACCESS_KEY
curl -s -X POST \
  -H "Authorization: Bearer $TFE_TOKEN" \
  -H "Content-Type: application/vnd.api+json" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID/vars" \
  -d "{
    \"data\": {
      \"type\": \"vars\",
      \"attributes\": {
        \"key\": \"AWS_SECRET_ACCESS_KEY\",
        \"value\": \"$AWS_SECRET_ACCESS_KEY\",
        \"category\": \"env\",
        \"sensitive\": true
      }
    }
  }" > /dev/null

echo "  AWS_SECRET_ACCESS_KEY: Set (sensitive)"

# AWS_REGION
curl -s -X POST \
  -H "Authorization: Bearer $TFE_TOKEN" \
  -H "Content-Type: application/vnd.api+json" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID/vars" \
  -d "{
    \"data\": {
      \"type\": \"vars\",
      \"attributes\": {
        \"key\": \"AWS_REGION\",
        \"value\": \"$AWS_REGION\",
        \"category\": \"env\",
        \"sensitive\": false
      }
    }
  }" > /dev/null

echo "  AWS_REGION: Set ($AWS_REGION)"

echo ""
echo "=============================================="
echo "Workspace Setup Complete!"
echo "=============================================="
echo ""
echo "Workspace URL: https://app.terraform.io/app/$TFE_ORG/workspaces/$WORKSPACE_NAME"
echo ""
echo "Next: Run ./02-deploy-infrastructure.sh"
