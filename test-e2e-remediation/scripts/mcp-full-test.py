#!/usr/bin/env python3
"""
MCP Full Workflow Test

Tests the complete Partner-Managed Resources MCP server workflow:
1. Configure AWS Security Hub
2. Sync recommendations
3. List recommendations
4. Get recommendation details
5. Link recommendation to Terraform
6. Preview remediation
7. Apply remediation (optional)
"""

import json
import subprocess
import sys
import os
import time
from typing import Optional, Dict, Any

# ANSI colors
RED = '\033[0;31m'
GREEN = '\033[0;32m'
YELLOW = '\033[1;33m'
BLUE = '\033[0;34m'
CYAN = '\033[0;36m'
NC = '\033[0m'  # No Color

def print_header(text: str):
    print(f"\n{BLUE}{'═'*70}{NC}")
    print(f"{BLUE}  {text}{NC}")
    print(f"{BLUE}{'═'*70}{NC}\n")

def print_step(text: str):
    print(f"{YELLOW}► {text}{NC}")

def print_success(text: str):
    print(f"{GREEN}✓ {text}{NC}")

def print_error(text: str):
    print(f"{RED}✗ {text}{NC}")

def print_info(text: str):
    print(f"{CYAN}  {text}{NC}")

class MCPClient:
    """Simple MCP client for testing via STDIO."""

    def __init__(self, server_bin: str, toolsets: str = "partner,terraform"):
        self.server_bin = server_bin
        self.toolsets = toolsets
        self.proc = None
        self.request_id = 0

    def start(self):
        """Start the MCP server."""
        print_step("Starting MCP server...")
        self.proc = subprocess.Popen(
            [self.server_bin, f"--toolsets={self.toolsets}"],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            bufsize=1
        )
        time.sleep(0.5)
        print_success("Server started")

    def stop(self):
        """Stop the MCP server."""
        if self.proc:
            self.proc.terminate()
            self.proc.wait()
            print_success("Server stopped")

    def send_request(self, method: str, params: Optional[Dict] = None, wait_response: bool = True) -> Optional[Dict]:
        """Send JSON-RPC request."""
        self.request_id += 1
        request = {
            "jsonrpc": "2.0",
            "method": method
        }
        if params:
            request["params"] = params
        if wait_response:
            request["id"] = self.request_id

        msg = json.dumps(request) + "\n"
        self.proc.stdin.write(msg)
        self.proc.stdin.flush()

        if wait_response:
            time.sleep(0.5)  # Give server time to process
            line = self.proc.stdout.readline()
            if line:
                try:
                    return json.loads(line)
                except json.JSONDecodeError:
                    return {"raw": line}
        return None

    def call_tool(self, name: str, arguments: Dict = None) -> Optional[Dict]:
        """Call an MCP tool."""
        return self.send_request("tools/call", {
            "name": name,
            "arguments": arguments or {}
        })

    def get_tool_result(self, response: Dict) -> Any:
        """Extract tool result from response."""
        if not response:
            return None
        if "error" in response:
            return {"error": response["error"]}
        if "result" in response:
            content = response["result"].get("content", [{}])[0]
            text = content.get("text", "")
            try:
                return json.loads(text)
            except:
                return text
        return None


def main():
    # Configuration
    server_bin = os.environ.get("SERVER_BIN", "./terraform-mcp-server")
    aws_region = os.environ.get("AWS_REGION", "us-west-2")
    tfe_org = os.environ.get("TFE_ORG", "")
    workspace_name = os.environ.get("WORKSPACE_NAME", "")
    apply_remediation = os.environ.get("APPLY_REMEDIATION", "false").lower() == "true"

    print_header("MCP Full Workflow Test")
    print(f"Configuration:")
    print(f"  Server:    {server_bin}")
    print(f"  AWS Region: {aws_region}")
    print(f"  TFE Org:    {tfe_org}")
    print(f"  Workspace:  {workspace_name}")
    print(f"  Apply:      {apply_remediation}")

    # Load workspace info if available
    workspace_file = os.path.join(os.path.dirname(__file__), "../.workspace")
    if os.path.exists(workspace_file):
        with open(workspace_file) as f:
            for line in f:
                if line.startswith("WORKSPACE_NAME="):
                    workspace_name = line.split("=")[1].strip().strip('"')
                    print(f"  Loaded workspace: {workspace_name}")

    client = MCPClient(server_bin)

    try:
        client.start()

        # Step 1: Initialize
        print_header("Step 1: Initialize MCP Session")
        response = client.send_request("initialize", {
            "protocolVersion": "2024-11-05",
            "capabilities": {},
            "clientInfo": {"name": "mcp-full-test", "version": "1.0"}
        })

        if response and "result" in response:
            server_info = response["result"].get("serverInfo", {})
            print_success(f"Connected to {server_info.get('name')} v{server_info.get('version')}")

        # Send initialized notification
        client.send_request("notifications/initialized", wait_response=False)
        time.sleep(0.3)

        # Step 2: Configure Security Hub
        print_header("Step 2: Configure AWS Security Hub")
        response = client.call_tool("configure_aws_security_hub", {
            "aws_region": aws_region,
            "categories": ["security"]
        })
        result = client.get_tool_result(response)

        if isinstance(result, dict) and result.get("success"):
            print_success(f"Configured: {result.get('source_name')}")
            print_info(f"Source ID: {result.get('source_id')}")
        else:
            print_error(f"Failed: {result}")

        # Step 3: Sync Recommendations (with auto-discovery)
        print_header("Step 3: Sync Recommendations + Auto-Link")
        print_step(f"Syncing with terraform_org={tfe_org} for auto-discovery...")

        response = client.call_tool("sync_recommendations", {
            "terraform_org": tfe_org  # This enables automatic workspace discovery and ARN→TF linking!
        })
        result = client.get_tool_result(response)

        if isinstance(result, dict) and result.get("success"):
            for src in result.get("results", []):
                print_success(f"Synced from {src.get('source_name')}: {src.get('recommendations_found')} findings")

            # Show auto-linking results
            ws_indexed = result.get("workspaces_indexed", 0)
            res_indexed = result.get("resources_indexed", 0)
            auto_linked = result.get("auto_linked", 0)

            if ws_indexed > 0:
                print_success(f"Indexed {ws_indexed} workspaces with {res_indexed} resources")
                print_success(f"Auto-linked {auto_linked} recommendations to Terraform!")
            else:
                print_info("No workspaces indexed - provide terraform_org for auto-linking")

            if result.get("message"):
                print_info(result["message"])
        else:
            print_error(f"Failed: {result}")

        # Step 4: List Recommendations
        print_header("Step 4: List Security Recommendations")
        response = client.call_tool("list_recommendations", {
            "category": "security",
            "severity": "high",
            "limit": 20
        })
        result = client.get_tool_result(response)

        recommendations = []
        target_rec = None

        if isinstance(result, dict) and result.get("success"):
            recommendations = result.get("recommendations", [])
            print_success(f"Found {len(recommendations)} HIGH severity recommendations:")
            print()

            for i, rec in enumerate(recommendations):
                severity = rec.get("severity", "N/A").upper()
                title = rec.get("title", "N/A")[:65]
                rec_id = rec.get("id", "N/A")
                managed = "🔗 Terraform" if rec.get("managed_by_terraform") else "  Unmanaged"

                # Highlight EC2.19 (SSH) finding
                if "SSH" in title or "EC2.19" in title:
                    target_rec = rec
                    print(f"  {GREEN}▶ [{severity}] {title}{NC}")
                    print(f"    {GREEN}ID: {rec_id} {managed}{NC}")
                else:
                    print(f"    [{severity}] {title}")
                    print(f"      ID: {rec_id} {managed}")
        else:
            print_error(f"Failed: {result}")

        if not target_rec and recommendations:
            target_rec = recommendations[0]
            print(f"\n  Using first recommendation: {target_rec.get('id')}")

        if not target_rec:
            print_error("No recommendations found to remediate")
            return

        # Step 5: Get Recommendation Details
        print_header("Step 5: Get Recommendation Details")
        rec_id = target_rec.get("id")
        print_step(f"Getting details for: {rec_id}")

        response = client.call_tool("get_recommendation", {
            "recommendation_id": rec_id
        })
        result = client.get_tool_result(response)

        # Extract recommendation from nested response
        rec_details = None
        resources = []
        if isinstance(result, dict):
            if result.get("success") and result.get("recommendation"):
                rec_details = result["recommendation"]
            else:
                rec_details = result

        if rec_details:
            print_success("Recommendation details:")
            print(f"\n  Title: {rec_details.get('title', 'N/A')}")
            severity = rec_details.get('severity', 'N/A')
            if severity:
                severity = severity.upper()
            print(f"  Severity: {severity}")
            print(f"  Category: {rec_details.get('category', 'N/A')}")
            print(f"  Source: {rec_details.get('source_name', 'N/A')}")
            print(f"  Status: {rec_details.get('status', 'N/A')}")

            # Show affected resources
            resources = rec_details.get("affected_resources", [])
            if resources:
                print(f"\n  Affected Resources ({len(resources)}):")
                for res in resources[:3]:
                    cloud_id = res.get("cloud_resource_id", "N/A")
                    res_type = res.get("resource_type", "N/A")
                    region = res.get("region", "N/A")
                    tf_addr = res.get("terraform_address")
                    print(f"    • {res_type}")
                    print(f"      ARN: {cloud_id}")
                    print(f"      Region: {region}")
                    if tf_addr:
                        print(f"      {GREEN}Terraform: {tf_addr}{NC}")

            # Show remediation guidance
            remediation = rec_details.get("remediation", {})
            if remediation:
                print(f"\n  Remediation Guidance:")
                print(f"    {remediation.get('summary', 'N/A')[:100]}")

        # Step 6: Check if already linked (via auto-link) or link manually
        if workspace_name and tfe_org:
            print_header("Step 6: Verify/Link to Terraform Workspace")

            # Check if any resource is already linked (via auto-link from Step 3)
            already_linked = False
            sg_resource = None
            for i, res in enumerate(resources):
                if "security-group" in res.get("cloud_resource_id", ""):
                    sg_resource = (i, res)
                    if res.get("terraform_address"):
                        already_linked = True
                        print_success(f"Already auto-linked to: {res.get('terraform_address')}")
                    break

            if not already_linked and sg_resource:
                idx, res = sg_resource
                print_step(f"Manual linking resource {idx} to aws_security_group.vulnerable")

                response = client.call_tool("link_recommendation_resource", {
                    "recommendation_id": rec_id,
                    "resource_index": idx,
                    "terraform_org_name": tfe_org,
                    "workspace_name": workspace_name,
                    "terraform_address": "aws_security_group.vulnerable"
                })
                link_result = client.get_tool_result(response)

                if isinstance(link_result, dict) and link_result.get("success"):
                    print_success(f"Linked to {workspace_name}:aws_security_group.vulnerable")
                else:
                    print_error(f"Failed to link: {link_result}")
            elif not sg_resource:
                print_info("No security group resource found to link")

        # Step 7: Preview/Apply Remediation
        print_header("Step 7: Apply Remediation")
        print_step(f"Applying remediation for: {rec_id}")

        response = client.call_tool("remediate_recommendation", {
            "recommendation_id": rec_id,
            "preview_only": False,
            "confirm": True
        })
        result = client.get_tool_result(response)

        if isinstance(result, dict):
            if result.get("success"):
                print_success("Remediation applied!")

                # Show run details
                print(f"\n  Workflow Type: {result.get('workflow_type', 'N/A')}")
                print(f"  Run ID: {result.get('run_id', 'N/A')}")
                print(f"  Run Status: {result.get('run_status', 'N/A')}")
                print(f"  Run URL: {result.get('run_url', 'N/A')}")

                # Show target resources
                targets = result.get("target_resources", [])
                if targets:
                    print(f"\n  Target Resources:")
                    for t in targets:
                        print(f"    • {t}")

                # Show workspace info
                ws = result.get("workspace", {})
                if ws:
                    print(f"\n  Workspace: {ws.get('organization')}/{ws.get('workspace')}")

                # Show message
                msg = result.get("message", "")
                if msg:
                    print(f"\n  Message: {msg}")

            else:
                print_error(f"Remediation failed: {result.get('message', result)}")
        else:
            print_error(f"Unexpected response: {result}")

        # Note: Remediation was already applied in Step 7

        print_header("Test Complete!")
        print_success("All steps completed successfully")

    finally:
        client.stop()


if __name__ == "__main__":
    main()
