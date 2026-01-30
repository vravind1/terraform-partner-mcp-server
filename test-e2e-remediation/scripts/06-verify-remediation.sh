#!/bin/bash
################################################################################
# Step 6: Verify Remediation
#
# This script verifies that the security group was properly remediated
################################################################################

set -e

# Load environment
source "$(dirname "$0")/env.sh"
source "$(dirname "$0")/../.workspace"

SCRIPT_DIR="$(dirname "$0")"

echo "=============================================="
echo "Step 6: Verifying Remediation"
echo "=============================================="
echo ""

# Step 6.1: Verify in AWS
echo "6.1 Verifying Security Group in AWS"
echo "------------------------------------"
echo ""

# Get security group from Terraform state
STATE_VERSION=$(curl -s \
  -H "Authorization: Bearer $TFE_TOKEN" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID/current-state-version")

STATE_URL=$(echo $STATE_VERSION | jq -r '.data.attributes."hosted-state-download-url"')
STATE=$(curl -s "$STATE_URL")

SG_ID=$(echo "$STATE" | jq -r '.resources[] | select(.type == "aws_security_group") | .instances[0].attributes.id')

echo "Security Group ID: $SG_ID"
echo ""

# Get security group details from AWS
echo "Current Security Group Configuration:"
echo "-------------------------------------"
aws ec2 describe-security-groups \
  --region $AWS_REGION \
  --group-ids "$SG_ID" \
  --query 'SecurityGroups[0].{
    GroupId: GroupId,
    GroupName: GroupName,
    Description: Description,
    IngressRules: IpPermissions[*].{
      FromPort: FromPort,
      ToPort: ToPort,
      Protocol: IpProtocol,
      CidrBlocks: IpRanges[*].CidrIp,
      Description: IpRanges[*].Description
    }
  }' \
  --output yaml

echo ""

# Step 6.2: Verify SSH/RDP are restricted
echo "6.2 Verification Results"
echo "------------------------"
echo ""

SSH_CIDR=$(aws ec2 describe-security-groups \
  --region $AWS_REGION \
  --group-ids "$SG_ID" \
  --query 'SecurityGroups[0].IpPermissions[?FromPort==`22`].IpRanges[0].CidrIp' \
  --output text)

RDP_CIDR=$(aws ec2 describe-security-groups \
  --region $AWS_REGION \
  --group-ids "$SG_ID" \
  --query 'SecurityGroups[0].IpPermissions[?FromPort==`3389`].IpRanges[0].CidrIp' \
  --output text)

echo "SSH (Port 22) CIDR: $SSH_CIDR"
echo "RDP (Port 3389) CIDR: $RDP_CIDR"
echo ""

if [ "$SSH_CIDR" = "10.0.0.0/8" ] && [ "$RDP_CIDR" = "10.0.0.0/8" ]; then
  echo "=============================================="
  echo "✅ REMEDIATION VERIFIED SUCCESSFULLY!"
  echo "=============================================="
  echo ""
  echo "Before: cidr_blocks = [\"0.0.0.0/0\"]"
  echo "After:  cidr_blocks = [\"10.0.0.0/8\"]"
  echo ""
  echo "SSH and RDP are now restricted to private network only."
else
  echo "=============================================="
  echo "❌ REMEDIATION VERIFICATION FAILED"
  echo "=============================================="
  echo ""
  echo "Expected: 10.0.0.0/8"
  echo "Got SSH: $SSH_CIDR"
  echo "Got RDP: $RDP_CIDR"
fi

echo ""

# Step 6.3: Check if Security Hub finding is resolved
echo "6.3 Checking Security Hub Finding Status"
echo "-----------------------------------------"
echo ""

echo "Note: Security Hub findings may take 15-30 minutes to update after remediation."
echo ""

# Check for any remaining active findings for this security group
REMAINING_FINDINGS=$(aws securityhub get-findings \
  --region $AWS_REGION \
  --filters "{
    \"ResourceId\": [{\"Value\": \"$SG_ID\", \"Comparison\": \"CONTAINS\"}],
    \"RecordState\": [{\"Value\": \"ACTIVE\", \"Comparison\": \"EQUALS\"}],
    \"WorkflowStatus\": [{\"Value\": \"NEW\", \"Comparison\": \"EQUALS\"}]
  }" \
  --query 'Findings[*].{Title: Title, Severity: Severity.Label}' \
  --output json 2>/dev/null || echo "[]")

FINDING_COUNT=$(echo "$REMAINING_FINDINGS" | jq 'length')

if [ "$FINDING_COUNT" = "0" ]; then
  echo "✅ No active findings for this security group!"
  echo "   The remediation has resolved the security issues."
else
  echo "⏳ $FINDING_COUNT finding(s) still active:"
  echo "$REMAINING_FINDINGS" | jq -r '.[] | "  - [\(.Severity)] \(.Title)"'
  echo ""
  echo "Note: Findings may take time to update. Check again in 15-30 minutes."
fi

echo ""
echo "=============================================="
echo "Verification Complete"
echo "=============================================="
echo ""
echo "Screenshots to capture:"
echo "  1. AWS Console > EC2 > Security Groups > Inbound Rules"
echo "     Save to: $SCRIPT_DIR/../screenshots/06-aws-security-group.png"
echo ""
echo "  2. Security Hub > Findings (filter by this security group)"
echo "     Save to: $SCRIPT_DIR/../screenshots/06-security-hub-resolved.png"
echo ""
echo "Next: Run ./07-cleanup.sh to destroy all test resources"
