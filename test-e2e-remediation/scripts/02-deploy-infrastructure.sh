#!/bin/bash
################################################################################
# Step 2: Deploy Vulnerable Infrastructure
#
# This script uploads the Terraform config and deploys the infrastructure
################################################################################

set -e

# Load environment
source "$(dirname "$0")/env.sh"
source "$(dirname "$0")/../.workspace"

SCRIPT_DIR="$(dirname "$0")"
TF_DIR="$SCRIPT_DIR/../terraform"

echo "=============================================="
echo "Step 2: Deploying Vulnerable Infrastructure"
echo "=============================================="
echo ""
echo "Workspace: $WORKSPACE_NAME ($WORKSPACE_ID)"
echo ""

# Create configuration version
echo "Creating configuration version..."
CV_RESPONSE=$(curl -s -X POST \
  -H "Authorization: Bearer $TFE_TOKEN" \
  -H "Content-Type: application/vnd.api+json" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID/configuration-versions" \
  -d '{
    "data": {
      "type": "configuration-versions",
      "attributes": {
        "auto-queue-runs": true
      }
    }
  }')

CV_ID=$(echo $CV_RESPONSE | jq -r '.data.id')
UPLOAD_URL=$(echo $CV_RESPONSE | jq -r '.data.attributes."upload-url"')

echo "Configuration Version: $CV_ID"

# Create tarball
echo "Creating configuration tarball..."
cd "$TF_DIR"
tar -czf /tmp/config.tar.gz .
cd - > /dev/null

# Upload
echo "Uploading configuration..."
curl -s -X PUT \
  -H "Content-Type: application/octet-stream" \
  --data-binary @/tmp/config.tar.gz \
  "$UPLOAD_URL"

echo "Configuration uploaded!"
echo ""

# Wait for run
echo "Waiting for run to start..."
sleep 5

RUN_RESPONSE=$(curl -s \
  -H "Authorization: Bearer $TFE_TOKEN" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID/runs?page%5Bsize%5D=1")

RUN_ID=$(echo $RUN_RESPONSE | jq -r '.data[0].id')
echo "Run ID: $RUN_ID"
echo "RUN_ID=$RUN_ID" >> "$(dirname "$0")/../.workspace"

# Wait for plan
echo ""
echo "Waiting for plan to complete..."
while true; do
  STATUS=$(curl -s \
    -H "Authorization: Bearer $TFE_TOKEN" \
    "https://app.terraform.io/api/v2/runs/$RUN_ID" | jq -r '.data.attributes.status')

  echo "  Status: $STATUS"

  if [ "$STATUS" = "planned" ] || [ "$STATUS" = "cost_estimated" ]; then
    echo "Plan complete!"
    break
  elif [ "$STATUS" = "errored" ] || [ "$STATUS" = "canceled" ]; then
    echo "ERROR: Run failed with status: $STATUS"
    exit 1
  fi

  sleep 5
done

# Apply
echo ""
echo "Applying infrastructure..."
curl -s -X POST \
  -H "Authorization: Bearer $TFE_TOKEN" \
  -H "Content-Type: application/vnd.api+json" \
  "https://app.terraform.io/api/v2/runs/$RUN_ID/actions/apply" \
  -d '{"comment": "Deploying vulnerable infrastructure for E2E testing"}' > /dev/null

# Wait for apply
echo "Waiting for apply to complete..."
while true; do
  STATUS=$(curl -s \
    -H "Authorization: Bearer $TFE_TOKEN" \
    "https://app.terraform.io/api/v2/runs/$RUN_ID" | jq -r '.data.attributes.status')

  echo "  Status: $STATUS"

  if [ "$STATUS" = "applied" ]; then
    echo ""
    echo "=============================================="
    echo "Infrastructure Deployed Successfully!"
    echo "=============================================="
    break
  elif [ "$STATUS" = "errored" ] || [ "$STATUS" = "canceled" ]; then
    echo "ERROR: Apply failed with status: $STATUS"
    exit 1
  fi

  sleep 5
done

# Get outputs
echo ""
echo "Resource Outputs:"
echo "-----------------"

STATE_VERSION=$(curl -s \
  -H "Authorization: Bearer $TFE_TOKEN" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID/current-state-version")

STATE_URL=$(echo $STATE_VERSION | jq -r '.data.attributes."hosted-state-download-url"')
STATE=$(curl -s "$STATE_URL")

echo "$STATE" | jq -r '.outputs | to_entries[] | "  \(.key): \(.value.value)"'

echo ""
echo "Run URL: https://app.terraform.io/app/$TFE_ORG/workspaces/$WORKSPACE_NAME/runs/$RUN_ID"
echo ""
echo "=============================================="
echo "IMPORTANT: Wait for Security Hub findings"
echo "=============================================="
echo ""
echo "Security Hub findings typically appear within:"
echo "  - Inspector (network): 15-30 minutes"
echo "  - Security Hub standards: 1-4 hours"
echo ""
echo "Next: Run ./03-check-findings.sh to monitor for findings"
