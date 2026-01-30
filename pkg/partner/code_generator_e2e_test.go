// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"strings"
	"testing"
)

// TestCodeGenerator_E2E_SecurityGroup tests the code generator against the actual
// E2E test Terraform configuration from test-e2e-remediation/terraform/main.tf
func TestCodeGenerator_E2E_SecurityGroup(t *testing.T) {
	generator := NewCodeGenerator()

	// This is the exact security group configuration from test-e2e-remediation/terraform/main.tf
	e2eConfig := `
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
`

	// Test 1: Fix SSH (EC2.19 finding)
	t.Run("Fix_SSH_EC2.19", func(t *testing.T) {
		rec := &Recommendation{
			ID:          "rec-ec2-19-ssh",
			CheckID:     "EC2.19",
			Title:       "Security groups should not allow unrestricted access to ports with high risk - SSH (port 22)",
			Description: "SSH port 22 is open to 0.0.0.0/0",
			Severity:    SeverityHigh,
			Category:    CategorySecurity,
			SourceName:  "AWS Security Hub",
			AffectedResources: []AffectedResource{
				{
					CloudResourceID:  "arn:aws:ec2:us-west-2:123456789:security-group/sg-123",
					ResourceType:     "aws_security_group",
					TerraformAddress: "aws_security_group.vulnerable_sg",
				},
			},
		}

		fix, err := generator.GenerateFix(rec, []byte(e2eConfig), nil)
		if err != nil {
			t.Fatalf("GenerateFix failed: %v", err)
		}

		// Verify SSH ingress was fixed
		if !strings.Contains(fix.ModifiedContent, `cidr_blocks = ["10.0.0.0/8"]`) {
			t.Errorf("Expected SSH cidr_blocks to be changed to 10.0.0.0/8")
		}

		// Verify RDP ingress was NOT changed (should still have 0.0.0.0/0)
		// Count occurrences of 0.0.0.0/0 - should have decreased by 1
		originalCount := strings.Count(e2eConfig, `["0.0.0.0/0"]`)
		modifiedCount := strings.Count(fix.ModifiedContent, `["0.0.0.0/0"]`)

		// We expect one less occurrence of 0.0.0.0/0 (SSH changed, RDP and HTTP unchanged)
		if modifiedCount != originalCount-1 {
			t.Errorf("Expected %d occurrences of 0.0.0.0/0 (SSH changed), got %d. Original: %d",
				originalCount-1, modifiedCount, originalCount)
		}

		// Verify HTTP port 80 was NOT changed
		if !strings.Contains(fix.ModifiedContent, "from_port   = 80") {
			t.Error("HTTP ingress block should still exist")
		}

		t.Logf("Modified config:\n%s", fix.ModifiedContent)
	})

	// Test 2: Fix RDP (EC2.18 finding)
	t.Run("Fix_RDP_EC2.18", func(t *testing.T) {
		rec := &Recommendation{
			ID:          "rec-ec2-18-rdp",
			CheckID:     "EC2.18",
			Title:       "Security groups should not allow unrestricted access to ports with high risk - RDP (port 3389)",
			Description: "RDP port 3389 is open to 0.0.0.0/0",
			Severity:    SeverityHigh,
			Category:    CategorySecurity,
			SourceName:  "AWS Security Hub",
			AffectedResources: []AffectedResource{
				{
					CloudResourceID:  "arn:aws:ec2:us-west-2:123456789:security-group/sg-123",
					ResourceType:     "aws_security_group",
					TerraformAddress: "aws_security_group.vulnerable_sg",
				},
			},
		}

		fix, err := generator.GenerateFix(rec, []byte(e2eConfig), nil)
		if err != nil {
			t.Fatalf("GenerateFix failed: %v", err)
		}

		// Verify RDP ingress was fixed (check that 10.0.0.0/8 appears)
		if !strings.Contains(fix.ModifiedContent, "10.0.0.0/8") {
			t.Errorf("Expected RDP cidr_blocks to be changed to 10.0.0.0/8")
		}

		t.Logf("Modified config:\n%s", fix.ModifiedContent)
	})

	// Test 3: Fix with custom CIDR
	t.Run("Fix_SSH_Custom_CIDR", func(t *testing.T) {
		rec := &Recommendation{
			ID:          "rec-ec2-19-custom",
			CheckID:     "EC2.19",
			Title:       "Security groups should not allow unrestricted access - SSH",
			Severity:    SeverityHigh,
			Category:    CategorySecurity,
			SourceName:  "AWS Security Hub",
			AffectedResources: []AffectedResource{
				{
					CloudResourceID:  "arn:aws:ec2:us-west-2:123456789:security-group/sg-123",
					ResourceType:     "aws_security_group",
					TerraformAddress: "aws_security_group.vulnerable_sg",
				},
			},
		}

		// Provide custom CIDR via userInput
		userInput := map[string]string{
			"allowed_cidr": "192.168.1.0/24",
		}

		fix, err := generator.GenerateFix(rec, []byte(e2eConfig), userInput)
		if err != nil {
			t.Fatalf("GenerateFix failed: %v", err)
		}

		// Verify custom CIDR was used
		if !strings.Contains(fix.ModifiedContent, "192.168.1.0/24") {
			t.Errorf("Expected custom CIDR 192.168.1.0/24 to be used")
		}

		t.Logf("Modified config with custom CIDR:\n%s", fix.ModifiedContent)
	})
}

// TestCodeGenerator_E2E_S3Versioning tests fixing S3 versioning
func TestCodeGenerator_E2E_S3Versioning(t *testing.T) {
	generator := NewCodeGenerator()

	// S3 bucket versioning configuration from E2E test
	e2eConfig := `
resource "aws_s3_bucket_versioning" "vulnerable" {
  bucket = aws_s3_bucket.vulnerable_bucket.id
  versioning_configuration {
    status = "Disabled"
  }
}
`

	rec := &Recommendation{
		ID:          "rec-s3-14",
		CheckID:     "S3.14",
		Title:       "S3 buckets should have versioning enabled",
		Description: "Versioning is disabled",
		Severity:    SeverityMedium,
		Category:    CategorySecurity,
		SourceName:  "AWS Security Hub",
		AffectedResources: []AffectedResource{
			{
				CloudResourceID:  "arn:aws:s3:::test-bucket",
				ResourceType:     "aws_s3_bucket_versioning",
				TerraformAddress: "aws_s3_bucket_versioning.vulnerable",
			},
		},
	}

	fix, err := generator.GenerateFix(rec, []byte(e2eConfig), nil)
	if err != nil {
		t.Fatalf("GenerateFix failed: %v", err)
	}

	// Verify versioning was enabled
	if !strings.Contains(fix.ModifiedContent, `"Enabled"`) {
		t.Errorf("Expected versioning status to be changed to Enabled")
	}

	// Verify Disabled was removed
	if strings.Contains(fix.ModifiedContent, `"Disabled"`) {
		t.Errorf("Expected Disabled to be removed")
	}

	t.Logf("Modified config:\n%s", fix.ModifiedContent)
}

// TestCodeGenerator_E2E_EBSEncryption tests fixing EBS encryption
func TestCodeGenerator_E2E_EBSEncryption(t *testing.T) {
	generator := NewCodeGenerator()

	// EBS volume configuration from E2E test
	e2eConfig := `
resource "aws_ebs_volume" "unencrypted" {
  availability_zone = "${var.aws_region}a"
  size              = 10
  type              = "gp3"
  encrypted         = false

  tags = {
    Name           = "${var.environment}-unencrypted-ebs"
    SecurityStatus = "VULNERABLE"
    ViolationType  = "unencrypted-ebs"
  }
}
`

	rec := &Recommendation{
		ID:          "rec-ec2-3",
		CheckID:     "EC2.3",
		Title:       "Attached EBS volumes should be encrypted at rest",
		Description: "EBS volume is not encrypted",
		Severity:    SeverityMedium,
		Category:    CategorySecurity,
		SourceName:  "AWS Security Hub",
		AffectedResources: []AffectedResource{
			{
				CloudResourceID:  "arn:aws:ec2:us-west-2:123456789:volume/vol-123",
				ResourceType:     "aws_ebs_volume",
				TerraformAddress: "aws_ebs_volume.unencrypted",
			},
		},
	}

	fix, err := generator.GenerateFix(rec, []byte(e2eConfig), nil)
	if err != nil {
		t.Fatalf("GenerateFix failed: %v", err)
	}

	// Verify encryption was enabled
	if !strings.Contains(fix.ModifiedContent, "encrypted") || !strings.Contains(fix.ModifiedContent, "true") {
		t.Errorf("Expected encrypted to be changed to true")
	}

	// Verify false was removed
	if strings.Contains(fix.ModifiedContent, "encrypted") && strings.Contains(fix.ModifiedContent, "= false") {
		t.Errorf("Expected 'encrypted = false' to be changed")
	}

	t.Logf("Modified config:\n%s", fix.ModifiedContent)
}

// TestCodeGenerator_E2E_FullConfig tests the generator against the full E2E config
func TestCodeGenerator_E2E_FullConfig(t *testing.T) {
	generator := NewCodeGenerator()

	// Abbreviated version of the full E2E config with multiple resources
	fullConfig := `
terraform {
  required_version = ">= 1.5.0"
}

resource "aws_security_group" "vulnerable_sg" {
  name        = "test-sg"
  description = "Test security group"
  vpc_id      = aws_vpc.main.id

  ingress {
    description = "SSH"
    from_port   = 22
    to_port     = 22
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  ingress {
    description = "RDP"
    from_port   = 3389
    to_port     = 3389
    protocol    = "tcp"
    cidr_blocks = ["0.0.0.0/0"]
  }

  egress {
    from_port   = 0
    to_port     = 0
    protocol    = "-1"
    cidr_blocks = ["0.0.0.0/0"]
  }
}

resource "aws_ebs_volume" "unencrypted" {
  availability_zone = "us-west-2a"
  size              = 10
  encrypted         = false
}
`

	// Test fixing SSH in a multi-resource config
	rec := &Recommendation{
		ID:          "rec-full-test",
		CheckID:     "EC2.19",
		Title:       "SSH unrestricted",
		Severity:    SeverityHigh,
		Category:    CategorySecurity,
		AffectedResources: []AffectedResource{
			{
				ResourceType:     "aws_security_group",
				TerraformAddress: "aws_security_group.vulnerable_sg",
			},
		},
	}

	fix, err := generator.GenerateFix(rec, []byte(fullConfig), nil)
	if err != nil {
		t.Fatalf("GenerateFix failed: %v", err)
	}

	// Verify the terraform block is preserved
	if !strings.Contains(fix.ModifiedContent, "required_version") {
		t.Error("Expected terraform block to be preserved")
	}

	// Verify the EBS resource is preserved unchanged
	if !strings.Contains(fix.ModifiedContent, "aws_ebs_volume") {
		t.Error("Expected EBS resource to be preserved")
	}

	// Verify SSH was fixed
	if !strings.Contains(fix.ModifiedContent, "10.0.0.0/8") {
		t.Error("Expected SSH to be fixed with 10.0.0.0/8")
	}

	t.Logf("Modified full config:\n%s", fix.ModifiedContent)
}
