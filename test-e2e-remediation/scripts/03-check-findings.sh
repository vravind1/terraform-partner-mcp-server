#!/bin/bash
################################################################################
# Step 3: Check for Security Findings
#
# This script monitors AWS Security Hub for findings related to our resources
################################################################################

set -e

# Load environment
source "$(dirname "$0")/env.sh"
source "$(dirname "$0")/../.workspace" 2>/dev/null || true

echo "=============================================="
echo "Step 3: Checking Security Hub Findings"
echo "=============================================="
echo ""

# Check Security Hub status
echo "Security Hub Status:"
echo "--------------------"
aws securityhub describe-hub --region $AWS_REGION 2>/dev/null | jq '{
  HubArn: .HubArn,
  SubscribedAt: .SubscribedAt,
  AutoEnableControls: .AutoEnableControls
}' || echo "Security Hub may not be enabled in this region"

echo ""
echo "=============================================="
echo "Checking for Security Group Findings (SSH/RDP)"
echo "=============================================="
echo ""

aws securityhub get-findings \
  --region $AWS_REGION \
  --filters '{
    "ResourceType": [{"Value": "AwsEc2SecurityGroup", "Comparison": "EQUALS"}],
    "RecordState": [{"Value": "ACTIVE", "Comparison": "EQUALS"}],
    "WorkflowStatus": [{"Value": "NEW", "Comparison": "EQUALS"}]
  }' \
  --max-items 10 \
  --query 'Findings[*].{
    Title: Title,
    Severity: Severity.Label,
    ResourceId: Resources[0].Id,
    Status: Workflow.Status,
    CreatedAt: CreatedAt
  }' \
  --output table 2>/dev/null || echo "No security group findings yet"

echo ""
echo "=============================================="
echo "Checking for S3 Bucket Findings"
echo "=============================================="
echo ""

aws securityhub get-findings \
  --region $AWS_REGION \
  --filters '{
    "ResourceType": [{"Value": "AwsS3Bucket", "Comparison": "EQUALS"}],
    "RecordState": [{"Value": "ACTIVE", "Comparison": "EQUALS"}],
    "WorkflowStatus": [{"Value": "NEW", "Comparison": "EQUALS"}]
  }' \
  --max-items 10 \
  --query 'Findings[*].{
    Title: Title,
    Severity: Severity.Label,
    ResourceId: Resources[0].Id,
    Status: Workflow.Status
  }' \
  --output table 2>/dev/null || echo "No S3 findings yet"

echo ""
echo "=============================================="
echo "Checking for EBS Volume Findings"
echo "=============================================="
echo ""

aws securityhub get-findings \
  --region $AWS_REGION \
  --filters '{
    "ResourceType": [{"Value": "AwsEc2Volume", "Comparison": "EQUALS"}],
    "RecordState": [{"Value": "ACTIVE", "Comparison": "EQUALS"}]
  }' \
  --max-items 10 \
  --query 'Findings[*].{
    Title: Title,
    Severity: Severity.Label,
    ResourceId: Resources[0].Id
  }' \
  --output table 2>/dev/null || echo "No EBS findings yet"

echo ""
echo "=============================================="
echo "All Active Findings Summary"
echo "=============================================="
echo ""

TOTAL_FINDINGS=$(aws securityhub get-findings \
  --region $AWS_REGION \
  --filters '{
    "RecordState": [{"Value": "ACTIVE", "Comparison": "EQUALS"}],
    "WorkflowStatus": [{"Value": "NEW", "Comparison": "EQUALS"}]
  }' \
  --query 'length(Findings)' \
  --output text 2>/dev/null || echo "0")

echo "Total active findings: $TOTAL_FINDINGS"
echo ""

if [ "$TOTAL_FINDINGS" -gt 0 ]; then
  echo "Findings are available! You can now:"
  echo "  1. Test via CLI: Run ./04-test-mcp-cli.sh"
  echo "  2. Test via Claude Desktop with MCP server"
else
  echo "No findings yet. Security Hub may need more time."
  echo ""
  echo "Tips to speed up finding detection:"
  echo "  1. Force AWS Config rule evaluation:"
  echo "     aws configservice start-config-rules-evaluation --config-rule-names \$(aws configservice describe-config-rules --query 'ConfigRules[?contains(ConfigRuleName, \`securityhub\`)].ConfigRuleName' --output text)"
  echo ""
  echo "  2. Check Inspector status:"
  echo "     aws inspector2 batch-get-account-status --region $AWS_REGION"
  echo ""
  echo "  3. Re-run this script in 15-30 minutes"
fi
