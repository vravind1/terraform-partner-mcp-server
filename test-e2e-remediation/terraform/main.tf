################################################################################
# Partner-Managed Resources - E2E Remediation Test
#
# This configuration creates intentional security violations to test:
# - AWS Security Hub finding detection
# - MCP Server recommendation sync
# - Automated remediation workflow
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
    }
  }
}

################################################################################
# Variables
################################################################################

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

################################################################################
# Random suffix for unique naming
################################################################################

resource "random_id" "suffix" {
  byte_length = 4
}

################################################################################
# VPC and Networking
################################################################################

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

  tags = {
    Name = "${var.environment}-igw"
  }
}

resource "aws_route_table" "public" {
  vpc_id = aws_vpc.main.id

  route {
    cidr_block = "0.0.0.0/0"
    gateway_id = aws_internet_gateway.main.id
  }

  tags = {
    Name = "${var.environment}-public-rt"
  }
}

resource "aws_route_table_association" "public" {
  subnet_id      = aws_subnet.public.id
  route_table_id = aws_route_table.public.id
}

################################################################################
# SECURITY VIOLATION 1: Security Group with SSH/RDP open to world
#
# This will trigger:
# - Security Hub: EC2.18, EC2.19 (unrestricted SSH/RDP)
# - Inspector: Network reachability findings
################################################################################

resource "aws_security_group" "vulnerable_sg" {
  name        = "${var.environment}-vulnerable-sg-${random_id.suffix.hex}"
  description = "INTENTIONALLY VULNERABLE - SSH and RDP open to world for testing"
  vpc_id      = aws_vpc.main.id

  # VIOLATION: SSH open to 0.0.0.0/0 - will trigger Security Hub finding
  ingress {
    description = "SSH from anywhere - SECURITY VIOLATION"
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  # VIOLATION: RDP open to 0.0.0.0/0 - will trigger Security Hub finding
  ingress {
    description = "RDP from anywhere - SECURITY VIOLATION"
    from_port   = 3389
    to_port     = 3389
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  # HTTP - typically allowed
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
    SecurityStatus  = "VULNERABLE"
    ViolationType   = "unrestricted-ssh-rdp"
  }
}

################################################################################
# SECURITY VIOLATION 2: S3 Bucket without encryption or versioning
#
# This will trigger:
# - Security Hub: S3.4 (encryption), S3.14 (versioning)
# - Security Hub: S3.1, S3.2, S3.3 (public access)
################################################################################

resource "aws_s3_bucket" "vulnerable_bucket" {
  bucket = "${var.environment}-vulnerable-bucket-${random_id.suffix.hex}"

  tags = {
    Name           = "${var.environment}-vulnerable-bucket"
    SecurityStatus = "VULNERABLE"
    ViolationType  = "no-encryption-no-versioning"
  }
}

# VIOLATION: Versioning disabled
resource "aws_s3_bucket_versioning" "vulnerable" {
  bucket = aws_s3_bucket.vulnerable_bucket.id
  versioning_configuration {
    status = "Disabled"
  }
}

# VIOLATION: Public access not blocked
resource "aws_s3_bucket_public_access_block" "vulnerable" {
  bucket = aws_s3_bucket.vulnerable_bucket.id

  block_public_acls       = false
  block_public_policy     = false
  ignore_public_acls      = false
  restrict_public_buckets = false
}

# NOTE: Intentionally NOT adding encryption configuration
# This will trigger S3.4 finding

################################################################################
# SECURITY VIOLATION 3: Unencrypted EBS Volume
#
# This will trigger:
# - Security Hub: EC2.3 (EBS encryption)
################################################################################

resource "aws_ebs_volume" "unencrypted" {
  availability_zone = "${var.aws_region}a"
  size              = 10
  type              = "gp3"
  encrypted         = false  # VIOLATION: EBS not encrypted

  tags = {
    Name           = "${var.environment}-unencrypted-ebs"
    SecurityStatus = "VULNERABLE"
    ViolationType  = "unencrypted-ebs"
  }
}

################################################################################
# SECURITY VIOLATION 4: SNS Topic without encryption
#
# This will trigger:
# - Security Hub: SNS.1 (encryption)
################################################################################

resource "aws_sns_topic" "unencrypted" {
  name = "${var.environment}-unencrypted-topic-${random_id.suffix.hex}"
  # VIOLATION: No KMS encryption configured

  tags = {
    Name           = "${var.environment}-unencrypted-sns"
    SecurityStatus = "VULNERABLE"
    ViolationType  = "unencrypted-sns"
  }
}

################################################################################
# SECURITY VIOLATION 5: SQS Queue without encryption
#
# This will trigger:
# - Security Hub: SQS.1 (encryption)
################################################################################

resource "aws_sqs_queue" "unencrypted" {
  name = "${var.environment}-unencrypted-queue-${random_id.suffix.hex}"
  # VIOLATION: No encryption configured

  tags = {
    Name           = "${var.environment}-unencrypted-sqs"
    SecurityStatus = "VULNERABLE"
    ViolationType  = "unencrypted-sqs"
  }
}

################################################################################
# Outputs - Used for verification and remediation
################################################################################

output "vpc_id" {
  description = "VPC ID"
  value       = aws_vpc.main.id
}

output "security_group_id" {
  description = "Vulnerable security group ID"
  value       = aws_security_group.vulnerable_sg.id
}

output "security_group_arn" {
  description = "Vulnerable security group ARN"
  value       = aws_security_group.vulnerable_sg.arn
}

output "s3_bucket_name" {
  description = "Vulnerable S3 bucket name"
  value       = aws_s3_bucket.vulnerable_bucket.id
}

output "s3_bucket_arn" {
  description = "Vulnerable S3 bucket ARN"
  value       = aws_s3_bucket.vulnerable_bucket.arn
}

output "ebs_volume_id" {
  description = "Unencrypted EBS volume ID"
  value       = aws_ebs_volume.unencrypted.id
}

output "ebs_volume_arn" {
  description = "Unencrypted EBS volume ARN"
  value       = aws_ebs_volume.unencrypted.arn
}

output "sns_topic_arn" {
  description = "Unencrypted SNS topic ARN"
  value       = aws_sns_topic.unencrypted.arn
}

output "sqs_queue_url" {
  description = "Unencrypted SQS queue URL"
  value       = aws_sqs_queue.unencrypted.url
}

output "sqs_queue_arn" {
  description = "Unencrypted SQS queue ARN"
  value       = aws_sqs_queue.unencrypted.arn
}

output "random_suffix" {
  description = "Random suffix used for unique naming"
  value       = random_id.suffix.hex
}
