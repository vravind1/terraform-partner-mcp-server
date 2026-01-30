#!/bin/bash
################################################################################
# Step 5: Apply Security Remediation
#
# This script simulates what the MCP server's remediate_recommendation tool does:
# 1. Download current configuration
# 2. Apply security fix (restrict SSH/RDP to private network)
# 3. Upload new configuration
# 4. Trigger and apply run
################################################################################

set -e

# Load environment
source "$(dirname "$0")/env.sh"
source "$(dirname "$0")/../.workspace"

SCRIPT_DIR="$(dirname "$0")"

echo "=============================================="
echo "Step 5: Applying Security Remediation"
echo "=============================================="
echo ""
echo "This simulates the MCP remediate_recommendation tool"
echo ""

# Step 5.1: Download current configuration
echo "5.1 Downloading current configuration..."
CV_LIST=$(curl -s \
  -H "Authorization: Bearer $TFE_TOKEN" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID/configuration-versions?page%5Bsize%5D=1")

CV_ID=$(echo $CV_LIST | jq -r '.data[0].id')
echo "Current CV: $CV_ID"

curl -s \
  -H "Authorization: Bearer $TFE_TOKEN" \
  "https://app.terraform.io/api/v2/configuration-versions/$CV_ID/download" > /tmp/current_config.tar.gz

mkdir -p /tmp/remediation_config
cd /tmp/remediation_config
tar -xzf /tmp/current_config.tar.gz 2>/dev/null || cp "$SCRIPT_DIR/../terraform/main.tf" .
cd - > /dev/null

echo "Configuration downloaded"
echo ""

# Step 5.2: Show current vulnerable configuration
echo "5.2 Current Security Group Configuration (VULNERABLE):"
echo "------------------------------------------------------"
grep -A 10 'ingress.*22' /tmp/remediation_config/main.tf 2>/dev/null | head -12 || echo "SSH ingress rule"
echo ""

# Step 5.3: Apply the fix
echo "5.3 Applying security fix..."
echo "    Changing: cidr_blocks = [\"0.0.0.0/0\"]"
echo "    To:       cidr_blocks = [\"10.0.0.0/8\"]"
echo ""

# Create the fixed configuration
cat > /tmp/remediation_config/main.tf << 'FIXED_EOF'
################################################################################
# Partner-Managed Resources - E2E Remediation Test
#
# REMEDIATED VERSION - Security violations fixed
################################################################################

terraform {
  required_version = ">= 1.5.0"

  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "~> 5.0"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.0"
    }
  }
}

provider "aws" {
  region = var.aws_region

  default_tags {
    tags = {
      Project     = "mcp-remediation-test"
      Environment = "test"
      ManagedBy   = "terraform"
      Purpose     = "security-testing"
      Remediated  = "true"
    }
  }
}

variable "aws_region" {
  description = "AWS region to deploy resources"
  type        = string
  default     = "us-west-2"
}

variable "environment" {
  description = "Environment name"
  type        = string
  default     = "e2e-test"
}

resource "random_id" "suffix" {
  byte_length = 4
}

# VPC and Networking (unchanged)
resource "aws_vpc" "main" {
  cidr_block           = "10.0.0.0/16"
  enable_dns_hostnames = true
  enable_dns_support   = true

  tags = {
    Name = "${var.environment}-vpc-${random_id.suffix.hex}"
  }
}

resource "aws_subnet" "public" {
  vpc_id                  = aws_vpc.main.id
  cidr_block              = "10.0.1.0/24"
  availability_zone       = "${var.aws_region}a"
  map_public_ip_on_launch = true

  tags = {
    Name = "${var.environment}-public-subnet"
  }
}

resource "aws_internet_gateway" "main" {
  vpc_id = aws_vpc.main.id
  tags = { Name = "${var.environment}-igw" }
}

resource "aws_route_table" "public" {
  vpc_id = aws_vpc.main.id
  route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.main.id
  }
  tags = { Name = "${var.environment}-public-rt" }
}

resource "aws_route_table_association" "public" {
  subnet_id      = aws_subnet.public.id
  route_table_id = aws_route_table.public.id
}

################################################################################
# REMEDIATED: Security Group - SSH/RDP now restricted to private network
################################################################################

resource "aws_security_group" "vulnerable_sg" {
  name        = "${var.environment}-vulnerable-sg-${random_id.suffix.hex}"
  description = "REMEDIATED - Access restricted to private network"
  vpc_id      = aws_vpc.main.id

  # REMEDIATED: SSH restricted to private network only
  ingress {
    description = "SSH from private network only - REMEDIATED"
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = ["10.0.0.0/8"]  # FIXED: Was 0.0.0.0/0
  }

  # REMEDIATED: RDP restricted to private network only
  ingress {
    description = "RDP from private network only - REMEDIATED"
    from_port   = 3389
    to_port     = 3389
    protocol    = "tcp"
    cidr_blocks = ["10.0.0.0/8"]  # FIXED: Was 0.0.0.0/0
  }

  # HTTP - unchanged (typically allowed)
  ingress {
    description = "HTTP from anywhere"
    from_port   = 80
    to_port     = 80
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  egress {
    description = "Allow all outbound"
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }

  tags = {
    Name            = "${var.environment}-vulnerable-sg"
    SecurityStatus  = "REMEDIATED"
    RemediatedAt    = timestamp()
    RemediatedBy    = "MCP-Server"
  }
}

# S3 Bucket (keeping for state consistency)
resource "aws_s3_bucket" "vulnerable_bucket" {
  bucket = "${var.environment}-vulnerable-bucket-${random_id.suffix.hex}"
  tags = {
    Name           = "${var.environment}-vulnerable-bucket"
    SecurityStatus = "VULNERABLE"
  }
}

resource "aws_s3_bucket_versioning" "vulnerable" {
  bucket = aws_s3_bucket.vulnerable_bucket.id
  versioning_configuration {
    status = "Disabled"
  }
}

resource "aws_s3_bucket_public_access_block" "vulnerable" {
  bucket                  = aws_s3_bucket.vulnerable_bucket.id
  block_public_acls       = false
  block_public_policy     = false
  ignore_public_acls      = false
  restrict_public_buckets = false
}

# EBS Volume (keeping for state consistency)
resource "aws_ebs_volume" "unencrypted" {
  availability_zone = "${var.aws_region}a"
  size              = 10
  type              = "gp3"
  encrypted         = false
  tags = {
    Name           = "${var.environment}-unencrypted-ebs"
    SecurityStatus = "VULNERABLE"
  }
}

# SNS Topic (keeping for state consistency)
resource "aws_sns_topic" "unencrypted" {
  name = "${var.environment}-unencrypted-topic-${random_id.suffix.hex}"
  tags = {
    Name           = "${var.environment}-unencrypted-sns"
    SecurityStatus = "VULNERABLE"
  }
}

# SQS Queue (keeping for state consistency)
resource "aws_sqs_queue" "unencrypted" {
  name = "${var.environment}-unencrypted-queue-${random_id.suffix.hex}"
  tags = {
    Name           = "${var.environment}-unencrypted-sqs"
    SecurityStatus = "VULNERABLE"
  }
}

# Outputs
output "vpc_id" { value = aws_vpc.main.id }
output "security_group_id" { value = aws_security_group.vulnerable_sg.id }
output "security_group_arn" { value = aws_security_group.vulnerable_sg.arn }
output "s3_bucket_name" { value = aws_s3_bucket.vulnerable_bucket.id }
output "s3_bucket_arn" { value = aws_s3_bucket.vulnerable_bucket.arn }
output "ebs_volume_id" { value = aws_ebs_volume.unencrypted.id }
output "ebs_volume_arn" { value = aws_ebs_volume.unencrypted.arn }
output "sns_topic_arn" { value = aws_sns_topic.unencrypted.arn }
output "sqs_queue_url" { value = aws_sqs_queue.unencrypted.url }
output "sqs_queue_arn" { value = aws_sqs_queue.unencrypted.arn }
output "random_suffix" { value = random_id.suffix.hex }
FIXED_EOF

echo "Fix applied to configuration"
echo ""

# Step 5.4: Show the remediated configuration
echo "5.4 Remediated Security Group Configuration:"
echo "---------------------------------------------"
grep -A 12 'REMEDIATED: SSH' /tmp/remediation_config/main.tf | head -14
echo ""

# Step 5.5: Upload new configuration
echo "5.5 Uploading remediated configuration..."

NEW_CV_RESPONSE=$(curl -s -X POST \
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

NEW_CV_ID=$(echo $NEW_CV_RESPONSE | jq -r '.data.id')
UPLOAD_URL=$(echo $NEW_CV_RESPONSE | jq -r '.data.attributes."upload-url"')

echo "New Configuration Version: $NEW_CV_ID"

cd /tmp/remediation_config
tar -czf /tmp/remediated_config.tar.gz .
cd - > /dev/null

curl -s -X PUT \
  -H "Content-Type: application/octet-stream" \
  --data-binary @/tmp/remediated_config.tar.gz \
  "$UPLOAD_URL"

echo "Configuration uploaded!"
echo ""

# Step 5.6: Wait for run
echo "5.6 Waiting for remediation run to start..."
sleep 5

RUN_RESPONSE=$(curl -s \
  -H "Authorization: Bearer $TFE_TOKEN" \
  "https://app.terraform.io/api/v2/workspaces/$WORKSPACE_ID/runs?page%5Bsize%5D=1")

REMEDIATION_RUN_ID=$(echo $RUN_RESPONSE | jq -r '.data[0].id')
echo "Remediation Run ID: $REMEDIATION_RUN_ID"
echo "REMEDIATION_RUN_ID=$REMEDIATION_RUN_ID" >> "$SCRIPT_DIR/../.workspace"

RUN_URL="https://app.terraform.io/app/$TFE_ORG/workspaces/$WORKSPACE_NAME/runs/$REMEDIATION_RUN_ID"
echo "Run URL: $RUN_URL"
echo ""

# Step 5.7: Wait for plan
echo "5.7 Waiting for plan to complete..."
while true; do
  STATUS=$(curl -s \
    -H "Authorization: Bearer $TFE_TOKEN" \
    "https://app.terraform.io/api/v2/runs/$REMEDIATION_RUN_ID" | jq -r '.data.attributes.status')

  echo "  Status: $STATUS"

  if [ "$STATUS" = "planned" ] || [ "$STATUS" = "cost_estimated" ]; then
    echo "Plan complete!"
    break
  elif [ "$STATUS" = "errored" ] || [ "$STATUS" = "canceled" ]; then
    echo "ERROR: Plan failed"
    exit 1
  fi
  sleep 3
done

# Step 5.8: Apply remediation
echo ""
echo "5.8 Applying remediation run..."
curl -s -X POST \
  -H "Authorization: Bearer $TFE_TOKEN" \
  -H "Content-Type: application/vnd.api+json" \
  "https://app.terraform.io/api/v2/runs/$REMEDIATION_RUN_ID/actions/apply" \
  -d '{"comment": "Security Remediation: Restricting SSH/RDP access to private network (10.0.0.0/8)"}' > /dev/null

# Wait for apply
echo "Waiting for apply to complete..."
while true; do
  STATUS=$(curl -s \
    -H "Authorization: Bearer $TFE_TOKEN" \
    "https://app.terraform.io/api/v2/runs/$REMEDIATION_RUN_ID" | jq -r '.data.attributes.status')

  echo "  Status: $STATUS"

  if [ "$STATUS" = "applied" ]; then
    echo ""
    echo "=============================================="
    echo "REMEDIATION APPLIED SUCCESSFULLY!"
    echo "=============================================="
    break
  elif [ "$STATUS" = "errored" ] || [ "$STATUS" = "canceled" ]; then
    echo "ERROR: Apply failed"
    exit 1
  fi
  sleep 3
done

echo ""
echo "Run URL: $RUN_URL"
echo ""
echo "=============================================="
echo "IMPORTANT: Take a Screenshot!"
echo "=============================================="
echo ""
echo "Go to the Run URL above and capture:"
echo "  1. The run showing 'Applied' status"
echo "  2. The plan diff showing security group changes"
echo "  3. The run message showing remediation context"
echo ""
echo "Save screenshot to: $SCRIPT_DIR/../screenshots/05-remediation-run.png"
echo ""
echo "Next: Run ./06-verify-remediation.sh to verify the fix"
