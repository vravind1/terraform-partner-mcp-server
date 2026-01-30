#!/bin/bash
################################################################################
# MCP CLI Test Script
#
# Tests the Partner-Managed Resources MCP server via HTTP mode
# This allows testing MCP tools without Claude Desktop
################################################################################

set -e

# Load environment
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
source "$SCRIPT_DIR/env.sh"

# MCP Server settings
MCP_PORT="${MCP_PORT:-8088}"
MCP_HOST="${MCP_HOST:-127.0.0.1}"
MCP_ENDPOINT="${MCP_ENDPOINT:-/mcp}"
MCP_URL="http://${MCP_HOST}:${MCP_PORT}${MCP_ENDPOINT}"

# Server binary path (will be set in start_server if not provided)
SERVER_BIN="${SERVER_BIN:-}"
SERVER_PID=""

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m' # No Color

print_header() {
    echo ""
    echo -e "${BLUE}═══════════════════════════════════════════════════════════════${NC}"
    echo -e "${BLUE}  $1${NC}"
    echo -e "${BLUE}═══════════════════════════════════════════════════════════════${NC}"
    echo ""
}

print_step() {
    echo -e "${YELLOW}► $1${NC}"
}

print_success() {
    echo -e "${GREEN}✓ $1${NC}"
}

print_error() {
    echo -e "${RED}✗ $1${NC}"
}

print_json() {
    echo "$1" | jq '.' 2>/dev/null || echo "$1"
}

# Start the MCP server in HTTP mode
start_server() {
    print_header "Starting MCP Server"

    PROJECT_ROOT="$SCRIPT_DIR/../.."

    # Set default SERVER_BIN if not provided
    if [ -z "$SERVER_BIN" ]; then
        SERVER_BIN="$PROJECT_ROOT/terraform-mcp-server"
    fi

    if [ ! -f "$SERVER_BIN" ]; then
        print_step "Building server..."
        (cd "$PROJECT_ROOT" && go build -o terraform-mcp-server ./cmd/terraform-mcp-server)
    fi

    print_step "Starting server on $MCP_URL..."

    # Export environment for server
    export TRANSPORT_MODE="http"
    export TRANSPORT_PORT="$MCP_PORT"
    export TRANSPORT_HOST="$MCP_HOST"
    export MCP_ENDPOINT="$MCP_ENDPOINT"
    export ENABLE_TF_OPERATIONS="true"

    # Start server in background with partner toolset
    "$SERVER_BIN" --toolsets=partner,terraform > /tmp/mcp-server.log 2>&1 &
    SERVER_PID=$!

    # Wait for server to start
    sleep 2

    if kill -0 $SERVER_PID 2>/dev/null; then
        print_success "Server started (PID: $SERVER_PID)"
    else
        print_error "Failed to start server. Check /tmp/mcp-server.log"
        cat /tmp/mcp-server.log
        exit 1
    fi
}

# Stop the MCP server
stop_server() {
    if [ -n "$SERVER_PID" ] && kill -0 $SERVER_PID 2>/dev/null; then
        print_step "Stopping MCP server (PID: $SERVER_PID)..."
        kill $SERVER_PID 2>/dev/null || true
        wait $SERVER_PID 2>/dev/null || true
        print_success "Server stopped"
    fi
}

# Cleanup on exit
cleanup() {
    stop_server
}
trap cleanup EXIT

# Initialize MCP session
SESSION_ID=""
init_session() {
    print_step "Initializing MCP session..."

    RESPONSE=$(curl -s -X POST "$MCP_URL" \
        -H "Content-Type: application/json" \
        -d '{
            "jsonrpc": "2.0",
            "id": 1,
            "method": "initialize",
            "params": {
                "protocolVersion": "2024-11-05",
                "capabilities": {},
                "clientInfo": {
                    "name": "mcp-cli-test",
                    "version": "1.0.0"
                }
            }
        }')

    # Extract session ID from response header or generate one
    SESSION_ID=$(echo "$RESPONSE" | jq -r '.result.sessionId // empty')
    if [ -z "$SESSION_ID" ]; then
        SESSION_ID="test-session-$(date +%s)"
    fi

    print_success "Session initialized"
    echo "Server info:"
    echo "$RESPONSE" | jq '.result.serverInfo // .result' 2>/dev/null || echo "$RESPONSE"
}

# Call an MCP tool
call_tool() {
    local tool_name="$1"
    local params="$2"
    local request_id="${3:-$(date +%s)}"

    print_step "Calling tool: $tool_name"

    RESPONSE=$(curl -s -X POST "$MCP_URL" \
        -H "Content-Type: application/json" \
        -H "Mcp-Session-Id: $SESSION_ID" \
        -d "{
            \"jsonrpc\": \"2.0\",
            \"id\": $request_id,
            \"method\": \"tools/call\",
            \"params\": {
                \"name\": \"$tool_name\",
                \"arguments\": $params
            }
        }")

    # Check for error
    ERROR=$(echo "$RESPONSE" | jq -r '.error // empty')
    if [ -n "$ERROR" ] && [ "$ERROR" != "null" ]; then
        print_error "Tool call failed:"
        echo "$RESPONSE" | jq '.error'
        return 1
    fi

    # Return the content
    echo "$RESPONSE" | jq '.result.content[0].text // .result' 2>/dev/null || echo "$RESPONSE"
}

# List available tools
list_tools() {
    print_step "Listing available tools..."

    RESPONSE=$(curl -s -X POST "$MCP_URL" \
        -H "Content-Type: application/json" \
        -H "Mcp-Session-Id: $SESSION_ID" \
        -d '{
            "jsonrpc": "2.0",
            "id": 2,
            "method": "tools/list",
            "params": {}
        }')

    echo "$RESPONSE" | jq -r '.result.tools[].name' 2>/dev/null | sort || echo "$RESPONSE"
}

################################################################################
# Test Functions
################################################################################

test_configure_security_hub() {
    print_header "Test: Configure AWS Security Hub"

    RESULT=$(call_tool "configure_aws_security_hub" "{
        \"aws_region\": \"$AWS_REGION\",
        \"categories\": [\"security\"]
    }")

    print_json "$RESULT"
}

test_sync_recommendations() {
    print_header "Test: Sync Recommendations"

    RESULT=$(call_tool "sync_recommendations" "{}")

    print_json "$RESULT"
}

test_list_recommendations() {
    print_header "Test: List Recommendations"

    RESULT=$(call_tool "list_recommendations" "{
        \"category\": \"security\",
        \"limit\": 10
    }")

    print_json "$RESULT"

    # Save for later use
    echo "$RESULT" > /tmp/recommendations.json
}

test_get_recommendation() {
    print_header "Test: Get Recommendation Details"

    # Get first recommendation ID from previous list
    REC_ID=$(cat /tmp/recommendations.json 2>/dev/null | jq -r '.[0].id // empty')

    if [ -z "$REC_ID" ] || [ "$REC_ID" = "null" ]; then
        print_error "No recommendations found to get details for"
        return 1
    fi

    print_step "Getting details for recommendation: $REC_ID"

    RESULT=$(call_tool "get_recommendation" "{
        \"recommendation_id\": \"$REC_ID\"
    }")

    print_json "$RESULT"
}

test_link_recommendation() {
    print_header "Test: Link Recommendation to Terraform"

    # Load workspace info
    if [ -f "$SCRIPT_DIR/../.workspace" ]; then
        source "$SCRIPT_DIR/../.workspace"
    else
        print_error "No workspace file found. Run 01-setup-workspace.sh first"
        return 1
    fi

    # Get first recommendation ID
    REC_ID=$(cat /tmp/recommendations.json 2>/dev/null | jq -r '.[0].id // empty')

    if [ -z "$REC_ID" ] || [ "$REC_ID" = "null" ]; then
        print_error "No recommendations found to link"
        return 1
    fi

    print_step "Linking recommendation $REC_ID to workspace $WORKSPACE_NAME"

    RESULT=$(call_tool "link_recommendation_resource" "{
        \"recommendation_id\": \"$REC_ID\",
        \"resource_index\": 0,
        \"terraform_org_name\": \"$TFE_ORG\",
        \"workspace_name\": \"$WORKSPACE_NAME\",
        \"terraform_address\": \"aws_security_group.vulnerable\"
    }")

    print_json "$RESULT"
}

test_preview_remediation() {
    print_header "Test: Preview Remediation"

    # Get first recommendation ID
    REC_ID=$(cat /tmp/recommendations.json 2>/dev/null | jq -r '.[0].id // empty')

    if [ -z "$REC_ID" ] || [ "$REC_ID" = "null" ]; then
        print_error "No recommendations found to preview"
        return 1
    fi

    print_step "Previewing remediation for: $REC_ID"

    RESULT=$(call_tool "remediate_recommendation" "{
        \"recommendation_id\": \"$REC_ID\",
        \"preview_only\": true
    }")

    print_json "$RESULT"
}

test_apply_remediation() {
    print_header "Test: Apply Remediation"

    # Get first recommendation ID
    REC_ID=$(cat /tmp/recommendations.json 2>/dev/null | jq -r '.[0].id // empty')

    if [ -z "$REC_ID" ] || [ "$REC_ID" = "null" ]; then
        print_error "No recommendations found to remediate"
        return 1
    fi

    print_step "Applying remediation for: $REC_ID"

    RESULT=$(call_tool "remediate_recommendation" "{
        \"recommendation_id\": \"$REC_ID\",
        \"preview_only\": false,
        \"confirm\": true
    }")

    print_json "$RESULT"
}

################################################################################
# Main
################################################################################

print_header "MCP CLI Test - Partner Managed Resources"

echo "Configuration:"
echo "  MCP Server: $MCP_URL"
echo "  TFE Org:    $TFE_ORG"
echo "  AWS Region: $AWS_REGION"
echo ""

# Check for required tools
if ! command -v curl &> /dev/null; then
    print_error "curl is required but not installed"
    exit 1
fi

if ! command -v jq &> /dev/null; then
    print_error "jq is required but not installed"
    exit 1
fi

# Parse arguments
ACTION="${1:-full}"

case "$ACTION" in
    start)
        start_server
        echo ""
        echo "Server running. Press Ctrl+C to stop."
        wait $SERVER_PID
        ;;

    list-tools)
        start_server
        init_session
        list_tools
        ;;

    configure)
        start_server
        init_session
        test_configure_security_hub
        ;;

    sync)
        start_server
        init_session
        test_configure_security_hub
        test_sync_recommendations
        ;;

    list)
        start_server
        init_session
        test_configure_security_hub
        test_sync_recommendations
        test_list_recommendations
        ;;

    preview)
        start_server
        init_session
        test_configure_security_hub
        test_sync_recommendations
        test_list_recommendations
        test_link_recommendation
        test_preview_remediation
        ;;

    remediate)
        start_server
        init_session
        test_configure_security_hub
        test_sync_recommendations
        test_list_recommendations
        test_link_recommendation
        test_apply_remediation
        ;;

    full)
        start_server
        init_session

        echo ""
        print_header "Available Tools"
        list_tools

        test_configure_security_hub
        test_sync_recommendations
        test_list_recommendations
        test_get_recommendation
        test_link_recommendation
        test_preview_remediation

        echo ""
        print_header "Ready for Remediation"
        echo "To apply the remediation, run:"
        echo "  $0 remediate"
        ;;

    *)
        echo "Usage: $0 [command]"
        echo ""
        echo "Commands:"
        echo "  start       - Start MCP server only"
        echo "  list-tools  - List available MCP tools"
        echo "  configure   - Configure AWS Security Hub source"
        echo "  sync        - Configure and sync recommendations"
        echo "  list        - Configure, sync, and list recommendations"
        echo "  preview     - Full workflow up to preview"
        echo "  remediate   - Full workflow including apply"
        echo "  full        - Full workflow except apply (default)"
        echo ""
        ;;
esac

print_header "Test Complete"
