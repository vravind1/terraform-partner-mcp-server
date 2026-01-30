#!/bin/bash
################################################################################
# Step 7: Cleanup
#
# This script destroys all test infrastructure and deletes the workspace
################################################################################

set -e

# Load environment
source "$(dirname "$0")/env.sh"
source "$(dirname "$0")/../.workspace"

echo "=============================================="
echo "Step 7: Cleanup"
echo "=============================================="
echo ""
echo "Workspace: $WORKSPACE_NAME ($WORKSPACE_ID)"
echo ""

read -p "Are you sure you want to destroy all resources and delete the workspace? (y/N) " -n 1 -r
echo ""

if [[ ! $REPLY =~ ^[Yy]$ ]]; then
  echo "Cleanup cancelled."
  exit 0
fi

# Create destroy run
echo "Creating destroy run..."
DESTROY_RESPONSE=$(curl -s -X POST \
  -H "Authorization: Bearer $TFE_TOKEN" \
  -H "Content-Type: application/vnd.api+json" \
  "https://app.terraform.io/api/v2/runs" \
  -d "{
    \"data\": {
      \"type\": \"runs\",
      \"attributes\": {
        \"is-destroy\": true,
        \"message\": \"E2E Test Cleanup: Destroying all test resources\"
      },
      \"relationships\": {
        \"workspace\": {
          \"data\": {
            \"type\": \"workspaces\",
            \"id\": \"$WORKSPACE_ID\"
          }
        }
      }
    }
  }")

DESTROY_RUN_ID=$(echo $DESTROY_RESPONSE | jq -r '.data.id')
echo "Destroy Run ID: $DESTROY_RUN_ID"
echo ""

# Wait for plan
echo "Waiting for destroy plan..."
sleep 10

for i in {1..30}; do
  STATUS=$(curl -s \
    -H "Authorization: Bearer $TFE_TOKEN" \
    "https://app.terraform.io/api/v2/runs/$DESTROY_RUN_ID" | jq -r '.data.attributes.status')

  echo "  Status: $STATUS"

  if [ "$STATUS" = "planned" ] || [ "$STATUS" = "cost_estimated" ]; then
    break
  elif [ "$STATUS" = "errored" ] || [ "$STATUS" = "canceled" ]; then
    echo "ERROR: Destroy plan failed"
    exit 1
  fi
  sleep 3
done

# Apply destroy
echo ""
echo "Applying destroy..."
curl -s -X POST \
  -H "Authorization: Bearer $TFE_TOKEN" \
  -H "Content-Type: application/vnd.api+json" \
  "https://app.terraform.io/api/v2/runs/$DESTROY_RUN_ID/actions/apply" \
  -d '{"comment": "Cleanup: Destroying E2E test resources"}' > /dev/null

# Wait for destroy
echo "Waiting for destroy to complete..."
while true; do
  STATUS=$(curl -s \
    -H "Authorization: Bearer $TFE_TOKEN" \
    "https://app.terraform.io/api/v2/runs/$DESTROY_RUN_ID" | jq -r '.data.attributes.status')

  echo "  Status: $STATUS"

  if [ "$STATUS" = "applied" ]; then
    echo "Resources destroyed!"
    break
  elif [ "$STATUS" = "errored" ]; then
    echo "WARNING: Destroy may have failed. Check workspace."
    break
  fi
  sleep 3
done

echo ""
echo "Deleting workspace..."
curl -s -X DELETE \
  -H "Authorization: Bearer $TFE_TOKEN" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID"

echo "Workspace deleted!"

# Clean up local files
rm -f "$(dirname "$0")/../.workspace"
rm -f "$(dirname "$0")/../.findings.json"

echo ""
echo "=============================================="
echo "Cleanup Complete!"
echo "=============================================="
echo ""
echo "All test resources have been destroyed."
echo "The workspace has been deleted."
