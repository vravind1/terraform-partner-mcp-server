#!/bin/bash
################################################################################
# MCP STDIO Test Script
#
# Tests the Partner-Managed Resources MCP server via STDIO mode
# This is how Claude Desktop communicates with MCP servers
################################################################################

set -e

# Load environment
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
source "$SCRIPT_DIR/env.sh"

PROJECT_ROOT="$SCRIPT_DIR/../.."

# Server binary path
SERVER_BIN="${SERVER_BIN:-$PROJECT_ROOT/terraform-mcp-server}"

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

print_header() {
    echo "" >&2
    echo -e "${BLUE}═══════════════════════════════════════════════════════════════${NC}" >&2
    echo -e "${BLUE}  $1${NC}" >&2
    echo -e "${BLUE}═══════════════════════════════════════════════════════════════${NC}" >&2
    echo "" >&2
}

print_step() {
    echo -e "${YELLOW}► $1${NC}" >&2
}

print_success() {
    echo -e "${GREEN}✓ $1${NC}" >&2
}

print_error() {
    echo -e "${RED}✗ $1${NC}" >&2
}

# Build server if needed
build_server() {
    if [ ! -f "$SERVER_BIN" ]; then
        print_step "Building server..."
        (cd "$PROJECT_ROOT" && go build -o terraform-mcp-server ./cmd/terraform-mcp-server)
    fi
}

# Create a named pipe for communication
setup_pipes() {
    PIPE_DIR=$(mktemp -d)
    INPUT_PIPE="$PIPE_DIR/input"
    OUTPUT_FILE="$PIPE_DIR/output"
    mkfifo "$INPUT_PIPE"
    touch "$OUTPUT_FILE"

    echo "$PIPE_DIR"
}

cleanup_pipes() {
    if [ -n "$PIPE_DIR" ] && [ -d "$PIPE_DIR" ]; then
        rm -rf "$PIPE_DIR"
    fi
}

# Send JSON-RPC message and get response
send_message() {
    local msg="$1"
    local pipe_dir="$2"

    # Send message
    echo "$msg" > "$pipe_dir/input" &

    # Small delay for processing
    sleep 0.5

    # Read response (last JSON object from output)
    if [ -f "$pipe_dir/output" ]; then
        tail -1 "$pipe_dir/output" 2>/dev/null
    fi
}

################################################################################
# Main Test
################################################################################

print_header "MCP STDIO Test - Partner Managed Resources"

echo "Configuration:" >&2
echo "  TFE Org:    $TFE_ORG" >&2
echo "  AWS Region: $AWS_REGION" >&2
echo "" >&2

# Build server
build_server

# Export environment for server
export ENABLE_TF_OPERATIONS="true"

print_header "Testing via STDIO"

# Create a test script that sends JSON-RPC messages
TEST_SCRIPT=$(mktemp)
cat > "$TEST_SCRIPT" << 'TESTEOF'
#!/usr/bin/env python3
import json
import subprocess
import sys
import os
import time

def send_request(proc, method, params=None, id=None):
    """Send JSON-RPC request and get response."""
    request = {
        "jsonrpc": "2.0",
        "method": method
    }
    if params:
        request["params"] = params
    if id is not None:
        request["id"] = id

    msg = json.dumps(request) + "\n"
    proc.stdin.write(msg)
    proc.stdin.flush()

    if id is not None:
        # Wait for response
        time.sleep(1)
        line = proc.stdout.readline()
        if line:
            try:
                return json.loads(line)
            except json.JSONDecodeError:
                return {"raw": line}
    return None

def main():
    server_bin = os.environ.get("SERVER_BIN", "./terraform-mcp-server")

    # Start server
    print("Starting MCP server...", file=sys.stderr)
    proc = subprocess.Popen(
        [server_bin, "--toolsets=partner,terraform"],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        bufsize=1
    )

    try:
        # 1. Initialize
        print("\n► Step 1: Initialize", file=sys.stderr)
        response = send_request(proc, "initialize", {
            "protocolVersion": "2024-11-05",
            "capabilities": {},
            "clientInfo": {"name": "mcp-test", "version": "1.0"}
        }, id=1)

        if response:
            server_info = response.get("result", {}).get("serverInfo", {})
            print(f"  Server: {server_info.get('name')} v{server_info.get('version')}", file=sys.stderr)
            print("✓ Initialized", file=sys.stderr)

        # Send initialized notification
        send_request(proc, "notifications/initialized")
        time.sleep(0.5)

        # 2. List tools
        print("\n► Step 2: List Tools", file=sys.stderr)
        response = send_request(proc, "tools/list", {}, id=2)

        if response and "result" in response:
            tools = response["result"].get("tools", [])
            partner_tools = [t["name"] for t in tools if "recommendation" in t["name"].lower() or "security_hub" in t["name"].lower()]
            print(f"  Found {len(tools)} total tools", file=sys.stderr)
            print(f"  Partner tools: {partner_tools}", file=sys.stderr)
            print("✓ Tools listed", file=sys.stderr)

        # 3. Configure Security Hub
        print("\n► Step 3: Configure Security Hub", file=sys.stderr)
        response = send_request(proc, "tools/call", {
            "name": "configure_aws_security_hub",
            "arguments": {
                "aws_region": os.environ.get("AWS_REGION", "us-west-2"),
                "categories": ["security"]
            }
        }, id=3)

        if response:
            if "result" in response:
                content = response["result"].get("content", [{}])[0]
                text = content.get("text", "")
                print(f"  Response: {text[:200]}..." if len(text) > 200 else f"  Response: {text}", file=sys.stderr)
                print("✓ Security Hub configured", file=sys.stderr)
            elif "error" in response:
                print(f"  Error: {response['error']}", file=sys.stderr)

        # 4. Sync recommendations
        print("\n► Step 4: Sync Recommendations", file=sys.stderr)
        response = send_request(proc, "tools/call", {
            "name": "sync_recommendations",
            "arguments": {}
        }, id=4)

        if response:
            if "result" in response:
                content = response["result"].get("content", [{}])[0]
                text = content.get("text", "")
                print(f"  Response: {text[:200]}..." if len(text) > 200 else f"  Response: {text}", file=sys.stderr)
                print("✓ Recommendations synced", file=sys.stderr)
            elif "error" in response:
                print(f"  Error: {response['error']}", file=sys.stderr)

        # 5. List recommendations
        print("\n► Step 5: List Recommendations", file=sys.stderr)
        response = send_request(proc, "tools/call", {
            "name": "list_recommendations",
            "arguments": {
                "category": "security",
                "limit": 10
            }
        }, id=5)

        if response:
            if "result" in response:
                content = response["result"].get("content", [{}])[0]
                text = content.get("text", "")
                # Parse and display recommendations
                try:
                    recs = json.loads(text)
                    print(f"  Found {len(recs)} recommendations:", file=sys.stderr)
                    for rec in recs[:5]:
                        print(f"    - [{rec.get('severity', 'N/A')}] {rec.get('title', 'N/A')[:60]}", file=sys.stderr)
                except:
                    print(f"  Response: {text[:300]}...", file=sys.stderr)
                print("✓ Recommendations listed", file=sys.stderr)
            elif "error" in response:
                print(f"  Error: {response['error']}", file=sys.stderr)

        print("\n" + "="*60, file=sys.stderr)
        print("Test Complete!", file=sys.stderr)
        print("="*60, file=sys.stderr)

    finally:
        proc.terminate()
        proc.wait()

if __name__ == "__main__":
    main()
TESTEOF

chmod +x "$TEST_SCRIPT"

# Run the test
export SERVER_BIN
python3 "$TEST_SCRIPT"

# Cleanup
rm -f "$TEST_SCRIPT"

print_header "Test Complete"
