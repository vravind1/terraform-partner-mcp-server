// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

// Note: ToolError/ToolErrorf are duplicated in tfe/errors.go and registry/errors.go
// due to Go package isolation. Each sub-package requires its own copy.

package partner

import (
	"fmt"

	"github.com/mark3labs/mcp-go/mcp"
	log "github.com/sirupsen/logrus"
)

// ToolError creates a tool error result with logging
func ToolError(logger *log.Logger, message string, err error) (*mcp.CallToolResult, error) {
	fullMessage := message
	if err != nil {
		fullMessage = fmt.Sprintf("%s: %v", message, err)
	}
	if logger != nil {
		logger.WithError(err).Error(message)
	}
	return mcp.NewToolResultError(fullMessage), nil
}

// ToolErrorf creates a formatted tool error result with logging
func ToolErrorf(logger *log.Logger, format string, args ...interface{}) (*mcp.CallToolResult, error) {
	message := fmt.Sprintf(format, args...)
	if logger != nil {
		logger.Error(message)
	}
	return mcp.NewToolResultError(message), nil
}
