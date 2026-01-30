# E2E Remediation Test

This directory contains everything needed to test the Partner-Managed Resources MCP server's end-to-end remediation workflow.

## Overview

```
┌─────────────────────────────────────────────────────────────────────────────┐
│                         E2E TEST WORKFLOW                                    │
├─────────────────────────────────────────────────────────────────────────────┤
│                                                                              │
│  Step 1: Setup          Step 2: Deploy         Step 3: Wait                 │
│  ┌─────────────┐       ┌─────────────┐       ┌─────────────┐               │
│  │ Create HCP  │──────▶│ Upload TF   │──────▶│ Security    │               │
│  │ Workspace   │       │ Config &    │       │ Hub scans   │               │
│  │ + AWS Creds │       │ Apply       │       │ resources   │               │
│  └─────────────┘       └─────────────┘       └─────────────┘               │
│                                                     │                       │
│                                                     ▼                       │
│  Step 6: Verify        Step 5: Remediate     Step 4: Check                 │
│  ┌─────────────┐       ┌─────────────┐       ┌─────────────┐               │
│  │ Confirm SG  │◀──────│ Upload fix  │◀──────│ View        │               │
│  │ is fixed    │       │ & apply     │       │ findings    │               │
│  │ in AWS      │       │ run         │       │ in CLI/MCP  │               │
│  └─────────────┘       └─────────────┘       └─────────────┘               │
│                                                                              │
└─────────────────────────────────────────────────────────────────────────────┘
```

## Directory Structure

```
test-e2e-remediation/
├── README.md                 # This file
├── terraform/
│   └── main.tf              # Terraform config with intentional violations
├── scripts/
│   ├── env.sh.template      # Environment variables template
│   ├── 01-setup-workspace.sh
│   ├── 02-deploy-infrastructure.sh
│   ├── 03-check-findings.sh
│   ├── 04-test-mcp-cli.sh
│   ├── 05-apply-remediation.sh
│   ├── 06-verify-remediation.sh
│   ├── 07-cleanup.sh
│   ├── mcp-stdio-test.sh    # MCP CLI basic test (no Claude Desktop)
│   └── mcp-full-test.py     # MCP CLI full workflow test
├── docs/
│   └── test-results.md      # Document your test results here
└── screenshots/
    └── (save your screenshots here)
```

## Prerequisites

1. **HCP Terraform Account** with a valid organization
2. **AWS Account** with Security Hub and Inspector enabled
3. **AWS CLI** installed and configured
4. **jq** installed for JSON processing
5. **curl** installed

## Quick Start

### 1. Configure Environment

```bash
cd test-e2e-remediation/scripts
cp env.sh.template env.sh

# Edit env.sh with your credentials:
# - TFE_TOKEN: Your HCP Terraform token
# - TFE_ORG: Your HCP Terraform organization
# - AWS_ACCESS_KEY_ID: Your AWS access key
# - AWS_SECRET_ACCESS_KEY: Your AWS secret key
# - AWS_REGION: Target AWS region (default: us-west-2)

chmod +x *.sh
```

### 2. Run the Test

```bash
# Step 1: Create workspace
./01-setup-workspace.sh

# Step 2: Deploy vulnerable infrastructure
./02-deploy-infrastructure.sh

# Step 3: Wait and check for findings (may need to wait 15-60 minutes)
./03-check-findings.sh

# Step 4: Test MCP CLI functionality
./04-test-mcp-cli.sh

# Step 5: Apply remediation
./05-apply-remediation.sh

# Step 6: Verify the fix
./06-verify-remediation.sh

# Step 7: Cleanup (when done)
./07-cleanup.sh
```

## Security Violations Created

| Resource | Violation | Security Hub Check |
|----------|-----------|-------------------|
| Security Group | SSH (22) open to 0.0.0.0/0 | EC2.18, EC2.19 |
| Security Group | RDP (3389) open to 0.0.0.0/0 | EC2.18, EC2.19 |
| S3 Bucket | No encryption | S3.4 |
| S3 Bucket | Versioning disabled | S3.14 |
| S3 Bucket | Public access not blocked | S3.1, S3.2, S3.3 |
| EBS Volume | Not encrypted | EC2.3 |
| SNS Topic | Not encrypted | SNS.1 |
| SQS Queue | Not encrypted | SQS.1 |

## Testing with Claude Desktop (MCP)

After deploying infrastructure and waiting for findings, you can test the full workflow using Claude Desktop.

### Step 1: Configure Claude Desktop

**macOS**: Edit `~/.config/claude/claude_desktop_config.json`
**Windows**: Edit `%APPDATA%\Claude\claude_desktop_config.json`

```json
{
  "mcpServers": {
    "terraform": {
      "command": "/absolute/path/to/cc-partner-managed-resources/terraform-mcp-server",
      "args": ["--toolsets=partner,terraform"],
      "env": {
        "TFE_TOKEN": "your-hcp-terraform-token",
        "TFE_ADDRESS": "https://app.terraform.io",
        "AWS_ACCESS_KEY_ID": "your-aws-access-key",
        "AWS_SECRET_ACCESS_KEY": "your-aws-secret-key",
        "AWS_REGION": "us-west-2",
        "ENABLE_TF_OPERATIONS": "true"
      }
    }
  }
}
```

### Step 2: Restart Claude Desktop

After saving the config, fully quit and restart Claude Desktop for changes to take effect.

### Step 3: Verify Connection

Start a new conversation and ask:
```
"What MCP tools do you have available for Terraform?"
```

Claude should list the partner tools including `configure_aws_security_hub`, `sync_recommendations`, etc.

### Step 4: Test the Workflow

Use these prompts in order:

**1. Configure the recommendation source:**
```
"Configure AWS Security Hub for my account in us-west-2 region"
```

**2. Sync findings with auto-discovery (provide your org name):**
```
"Sync security recommendations for organization 'your-org'"
```

This automatically:
- Discovers all workspaces in your org
- Parses Terraform state to extract resource ARNs
- Links findings to matching Terraform resources

**3. View findings (already linked!):**
```
"Show me all HIGH severity security recommendations"
```

**4. Get details on a specific finding:**
```
"Tell me more about the SSH security group finding"
```

**5. Apply remediation (no manual linking needed!):**
```
"Remediate this finding by applying the fix through Terraform"
```

> **Note:** Manual linking via `link_recommendation_resource` is only needed if auto-discovery didn't match a resource (e.g., ARN format not recognized).

### Expected Claude Desktop Conversation

```
┌────────────────────────────────────────────────────────────────────────┐
│ User: Configure AWS Security Hub for my account in us-west-2          │
├────────────────────────────────────────────────────────────────────────┤
│ Claude: I'll configure AWS Security Hub as a recommendation source.   │
│                                                                        │
│ ✓ Configured AWS Security Hub (us-west-2)                             │
│   Source ID: aws-security-hub-us-west-2                               │
│   Categories: security                                                 │
├────────────────────────────────────────────────────────────────────────┤
│ User: Sync security recommendations for organization 'my-org'          │
├────────────────────────────────────────────────────────────────────────┤
│ Claude: I'll sync findings and auto-link to your Terraform resources. │
│                                                                        │
│ ✓ Synced 20 recommendations from AWS Security Hub                     │
│ ✓ Indexed 3 workspaces with 12 resources                              │
│ ✓ Auto-linked 2 recommendations to Terraform                          │
├────────────────────────────────────────────────────────────────────────┤
│ User: Show me HIGH severity findings                                   │
├────────────────────────────────────────────────────────────────────────┤
│ Claude: Here are the HIGH severity security findings:                  │
│                                                                        │
│ 1. [HIGH] EC2.19 - SSH open to 0.0.0.0/0                              │
│    Resource: sg-096b4ac3e0159bed6                                     │
│    🔗 Terraform: aws_security_group.vulnerable_sg  ← Auto-linked!     │
│                                                                        │
│ 2. [HIGH] EC2.18 - RDP open to 0.0.0.0/0                              │
│    Resource: sg-096b4ac3e0159bed6                                     │
│    🔗 Terraform: aws_security_group.vulnerable_sg  ← Auto-linked!     │
├────────────────────────────────────────────────────────────────────────┤
│ User: Remediate the SSH finding                                        │
├────────────────────────────────────────────────────────────────────────┤
│ Claude: I'll apply the remediation through Terraform.                  │
│                                                                        │
│ ✓ Remediation applied!                                                 │
│   Run ID: run-wQvXTgsbk9MXQd5r                                        │
│   Status: applied                                                      │
│   Change: SSH CIDR 0.0.0.0/0 → 10.0.0.0/8                             │
│                                                                        │
│ The security group now only allows SSH from private networks.          │
└────────────────────────────────────────────────────────────────────────┘
```

### Troubleshooting Claude Desktop

**MCP Server not connecting:**
- Check that the path to `terraform-mcp-server` is absolute
- Verify the binary exists and is executable
- Check Claude Desktop logs for errors

**Tools not appearing:**
- Ensure `--toolsets=partner,terraform` is in the args
- Restart Claude Desktop completely (quit and reopen)
- Try asking "List your available tools"

**AWS credentials failing:**
- Verify credentials are valid: `aws sts get-caller-identity`
- Check the region matches where your resources are deployed
- Ensure Security Hub is enabled in that region

**Terraform operations failing:**
- Verify `ENABLE_TF_OPERATIONS` is set to `"true"`
- Check that TFE_TOKEN has appropriate permissions
- Ensure the workspace exists and is accessible

## Testing with MCP CLI (No Claude Desktop)

You can test the MCP server directly from the command line without Claude Desktop using the provided test scripts.

### Prerequisites

- Python 3.x installed
- MCP server built (`go build -o terraform-mcp-server ./cmd/terraform-mcp-server`)

### Quick Test (Basic Connectivity)

```bash
cd test-e2e-remediation/scripts
source env.sh
./mcp-stdio-test.sh
```

This runs a basic test that:
- Starts the MCP server
- Initializes a session
- Lists available tools
- Configures Security Hub
- Syncs and lists recommendations

### Full Workflow Test

```bash
cd test-e2e-remediation/scripts
source env.sh
source ../.workspace  # If workspace already created

export SERVER_BIN="../../terraform-mcp-server"
export TFE_ORG="your-org-name"

python3 mcp-full-test.py
```

This runs the complete E2E workflow:

```
┌────────────────────────────────────────────────────────────────────┐
│                    MCP CLI TEST WORKFLOW                            │
├────────────────────────────────────────────────────────────────────┤
│                                                                     │
│  Step 1          Step 2           Step 3          Step 4           │
│  Initialize  →   Configure    →   Sync + Auto  →  List             │
│  MCP Session     Security Hub     Link (w/org)    Recommendations  │
│                                                                     │
│       │                                               │             │
│       ▼                                               ▼             │
│  Step 6          Step 5                                            │
│  Verify      ←   Apply        ←───────────────────Get Details      │
│  in AWS          Remediation                                        │
│                                                                     │
└────────────────────────────────────────────────────────────────────┘
```

> **Note:** When you provide `terraform_org` during sync, resources are auto-linked. No manual linking step needed!

### Example Output

```
══════════════════════════════════════════════════════════════════════
  MCP Full Workflow Test
══════════════════════════════════════════════════════════════════════

✓ Connected to terraform-mcp-server v0.4.0
✓ Configured: AWS Security Hub (us-west-2)
✓ Synced from AWS Security Hub (us-west-2): 20 findings
✓ Found 1 HIGH severity recommendations:
  ▶ [HIGH] EC2.19 Security groups should not allow unrestricted access...
    ID: sh-test-finding

✓ Recommendation details:
  Title: EC2.19 Security groups should not allow unrestricted access...
  Severity: HIGH
  Affected Resources (1):
    • aws_security_group
      ARN: arn:aws:ec2:us-west-2:xxx:security-group/sg-xxx

✓ Linked to workspace:aws_security_group.vulnerable
✓ Remediation applied!
  Run ID: run-xxx
  Run URL: https://app.terraform.io/app/org/workspaces/ws/runs/run-xxx
```

### MCP Tools Available

| Tool | Purpose |
|------|---------|
| `configure_aws_security_hub` | Set up AWS Security Hub as recommendation source |
| `sync_recommendations` | Pull findings + auto-link when `terraform_org` provided |
| `list_recommendations` | Query recommendations with filters |
| `get_recommendation` | Get full details of a specific recommendation |
| `link_recommendation_resource` | Manual linking (only if auto-link missed a resource) |
| `remediate_recommendation` | Preview or apply fix via Terraform |

## Screenshots to Capture

| Step | Screenshot | Description |
|------|------------|-------------|
| 2 | `02-initial-run.png` | HCP Terraform run showing initial deployment |
| 3 | `03-security-findings.png` | Security Hub findings showing violations |
| 4 | `04-mcp-recommendations.png` | Claude Desktop showing synced recommendations |
| 5 | `05-remediation-run.png` | HCP Terraform run showing remediation applied |
| 6 | `06-aws-security-group.png` | AWS Console showing fixed security group |
| 6 | `06-security-hub-resolved.png` | Security Hub showing resolved findings |

## Expected Test Results

### Before Remediation

Security Group Ingress Rules:
```
Port 22 (SSH):  0.0.0.0/0  ← VULNERABLE
Port 3389 (RDP): 0.0.0.0/0  ← VULNERABLE
Port 80 (HTTP): 0.0.0.0/0  ← OK (typically allowed)
```

### After Remediation

Security Group Ingress Rules:
```
Port 22 (SSH):  10.0.0.0/8  ← FIXED (private network only)
Port 3389 (RDP): 10.0.0.0/8  ← FIXED (private network only)
Port 80 (HTTP): 0.0.0.0/0   ← Unchanged
```

## Troubleshooting

### No Security Hub Findings

1. Verify Security Hub is enabled:
   ```bash
   aws securityhub describe-hub --region us-west-2
   ```

2. Verify AWS Config is recording:
   ```bash
   aws configservice describe-configuration-recorder-status
   ```

3. Force re-evaluation:
   ```bash
   aws configservice start-config-rules-evaluation \
     --config-rule-names $(aws configservice describe-config-rules \
     --query 'ConfigRules[?contains(ConfigRuleName, `securityhub`)].ConfigRuleName' \
     --output text)
   ```

### MCP Server Issues

1. Check server builds:
   ```bash
   cd /path/to/cc-partner-managed-resources
   go build ./...
   ```

2. Verify environment variables are set in Claude Desktop config

3. Restart Claude Desktop after config changes

## Cleaning Up

Always run cleanup to avoid ongoing AWS charges:

```bash
./07-cleanup.sh
```

This will:
- Create a destroy run in HCP Terraform
- Wait for all resources to be destroyed
- Delete the workspace

## Verified Test Results (January 29, 2026)

The following test was completed successfully using the MCP CLI test scripts:

### Test Environment

| Component | Value |
|-----------|-------|
| AWS Region | us-west-2 |
| AWS Account | 808198613857 |
| HCP Terraform Org | vishnu-test-org |
| Workspace | e2e-remediation-test-20260129-124949 |
| Security Group | sg-096b4ac3e0159bed6 |

### Test Steps Completed

| Step | Status | Details |
|------|--------|---------|
| 1. Initialize MCP | ✅ Pass | Connected to terraform-mcp-server v0.4.0 |
| 2. Configure Security Hub | ✅ Pass | Source: aws-security-hub-us-west-2 |
| 3. Sync + Auto-Link | ✅ Pass | 20 findings synced, 2 auto-linked to Terraform |
| 4. List Recommendations | ✅ Pass | Found HIGH severity SSH finding (EC2.19) |
| 5. Get Details | ✅ Pass | Full recommendation with ARN, guidance |
| 6. Apply Remediation | ✅ Pass | Run applied successfully (no manual linking!) |
| 7. Verify Fix | ✅ Pass | SSH CIDR changed from 0.0.0.0/0 to 10.0.0.0/8 |

### Security Group Verification

**Before Remediation:**
```
Port 22 (SSH):   0.0.0.0/0  ← VULNERABLE
Port 3389 (RDP): 0.0.0.0/0  ← VULNERABLE
Port 80 (HTTP):  0.0.0.0/0  ← OK
```

**After Remediation:**
```
Port 22 (SSH):   10.0.0.0/8 ← FIXED
Port 3389 (RDP): 0.0.0.0/0  ← Separate finding
Port 80 (HTTP):  0.0.0.0/0  ← Unchanged
```

### Terraform Run

- **Run ID**: run-wQvXTgsbk9MXQd5r
- **Status**: applied
- **Message**: "Remediation for: EC2.19 Security groups should not allow unrestricted access..."

For detailed test results, see [docs/test-results.md](docs/test-results.md)
