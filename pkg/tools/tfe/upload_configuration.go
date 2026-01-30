// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package tools

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-mcp-server/pkg/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	log "github.com/sirupsen/logrus"
)

// UploadWorkspaceConfiguration creates a tool to upload Terraform configuration to a workspace
func UploadWorkspaceConfiguration(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("upload_workspace_configuration",
			mcp.WithDescription(`Upload Terraform configuration to a CLI-driven workspace.

This tool allows you to upload Terraform code directly to a workspace and optionally
trigger a run. Use this for CLI-driven workspaces when you need to update the
Terraform configuration programmatically.

The configuration should be provided as a map of filename to content.
Common files: main.tf, variables.tf, outputs.tf, providers.tf, terraform.tfvars

Example files parameter:
{
  "main.tf": "resource \"aws_instance\" \"example\" { ... }",
  "variables.tf": "variable \"region\" { default = \"us-west-2\" }"
}

IMPORTANT: This tool uploads configuration and can trigger infrastructure changes.
Requires ENABLE_TF_OPERATIONS=true environment variable.`),
			mcp.WithTitleAnnotation("Upload workspace configuration"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(true),
			mcp.WithString("terraform_org_name",
				mcp.Required(),
				mcp.Description("The Terraform organization name"),
			),
			mcp.WithString("workspace_name",
				mcp.Required(),
				mcp.Description("The workspace name"),
			),
			mcp.WithString("files",
				mcp.Required(),
				mcp.Description("JSON object mapping filenames to content, e.g. {\"main.tf\": \"...\", \"variables.tf\": \"...\"}"),
			),
			mcp.WithBoolean("auto_queue_run",
				mcp.Description("Automatically queue a run after upload (default: true)"),
			),
			mcp.WithBoolean("speculative",
				mcp.Description("Create a speculative plan only (default: false)"),
			),
			mcp.WithString("run_message",
				mcp.Description("Message for the run (if auto_queue_run is true)"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return uploadWorkspaceConfigurationHandler(ctx, req, logger)
		},
	}
}

// UploadConfigurationResponse is the response from upload_workspace_configuration
type UploadConfigurationResponse struct {
	Success               bool     `json:"success"`
	Organization          string   `json:"organization"`
	Workspace             string   `json:"workspace"`
	ConfigurationVersion  string   `json:"configuration_version_id"`
	Status                string   `json:"status"`
	FilesUploaded         []string `json:"files_uploaded"`
	RunQueued             bool     `json:"run_queued"`
	RunID                 string   `json:"run_id,omitempty"`
	RunURL                string   `json:"run_url,omitempty"`
	Message               string   `json:"message"`
}

func uploadWorkspaceConfigurationHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	// Parse parameters
	org, err := request.RequireString("terraform_org_name")
	if err != nil {
		return toolError(logger, "missing required input: terraform_org_name", err)
	}

	workspaceName, err := request.RequireString("workspace_name")
	if err != nil {
		return toolError(logger, "missing required input: workspace_name", err)
	}

	filesJSON, err := request.RequireString("files")
	if err != nil {
		return toolError(logger, "missing required input: files", err)
	}

	autoQueueRun := request.GetBool("auto_queue_run", true)
	speculative := request.GetBool("speculative", false)
	_ = request.GetString("run_message", "Configuration uploaded via MCP") // Reserved for future use

	// Parse files JSON
	var files map[string]string
	if err := json.Unmarshal([]byte(filesJSON), &files); err != nil {
		return toolErrorf(logger, "invalid files JSON: %v", err)
	}

	if len(files) == 0 {
		return toolErrorf(logger, "no files provided")
	}

	// Get TFE client
	tfeClient, err := client.GetTfeClientFromContext(ctx, logger)
	if err != nil {
		return toolError(logger, "failed to get Terraform client", err)
	}

	// Verify workspace exists
	ws, err := tfeClient.Workspaces.Read(ctx, org, workspaceName)
	if err != nil {
		return toolErrorf(logger, "workspace '%s/%s' not found: %v", org, workspaceName, err)
	}

	// Check if workspace is VCS-driven
	if ws.VCSRepo != nil && ws.VCSRepo.Identifier != "" {
		return toolErrorf(logger, "workspace '%s/%s' is VCS-driven. Cannot upload configuration directly. Use VCS to push changes.", org, workspaceName)
	}

	logger.WithFields(log.Fields{
		"org":       org,
		"workspace": workspaceName,
		"files":     len(files),
	}).Info("Uploading configuration to workspace")

	// Create configuration version
	cv, err := tfeClient.ConfigurationVersions.Create(ctx, ws.ID, tfe.ConfigurationVersionCreateOptions{
		AutoQueueRuns: tfe.Bool(autoQueueRun),
		Speculative:   tfe.Bool(speculative),
	})
	if err != nil {
		return toolErrorf(logger, "failed to create configuration version: %v", err)
	}

	logger.WithFields(log.Fields{
		"cv_id":      cv.ID,
		"upload_url": cv.UploadURL,
	}).Info("Created configuration version")

	// Convert string content to bytes
	fileBytes := make(map[string][]byte)
	var fileNames []string
	for name, content := range files {
		fileBytes[name] = []byte(content)
		fileNames = append(fileNames, name)
	}

	// Create tarball
	tarball, err := createConfigTarball(fileBytes)
	if err != nil {
		return toolErrorf(logger, "failed to create configuration tarball: %v", err)
	}

	// Upload configuration
	err = uploadConfigurationToTFC(cv.UploadURL, tarball, logger)
	if err != nil {
		return toolErrorf(logger, "failed to upload configuration: %v", err)
	}

	logger.Info("Configuration uploaded successfully")

	// Wait for configuration to be processed
	var finalCV *tfe.ConfigurationVersion
	for i := 0; i < 30; i++ {
		finalCV, err = tfeClient.ConfigurationVersions.Read(ctx, cv.ID)
		if err != nil {
			return toolErrorf(logger, "failed to check configuration version status: %v", err)
		}

		if finalCV.Status == tfe.ConfigurationUploaded {
			logger.Info("Configuration version processed successfully")
			break
		}

		if finalCV.Status == tfe.ConfigurationErrored {
			return toolErrorf(logger, "configuration version errored: %s", finalCV.ErrorMessage)
		}

		time.Sleep(1 * time.Second)
	}

	response := UploadConfigurationResponse{
		Success:              true,
		Organization:         org,
		Workspace:            workspaceName,
		ConfigurationVersion: cv.ID,
		Status:               string(finalCV.Status),
		FilesUploaded:        fileNames,
		RunQueued:            autoQueueRun,
		Message:              fmt.Sprintf("Configuration uploaded successfully with %d files", len(files)),
	}

	// If auto-queue is enabled, find the run that was created
	if autoQueueRun && !speculative {
		// Wait a moment for the run to be created
		time.Sleep(2 * time.Second)

		// Get the latest run
		runs, err := tfeClient.Runs.List(ctx, ws.ID, &tfe.RunListOptions{
			ListOptions: tfe.ListOptions{PageSize: 1},
		})
		if err == nil && len(runs.Items) > 0 {
			latestRun := runs.Items[0]
			if latestRun.ConfigurationVersion != nil && latestRun.ConfigurationVersion.ID == cv.ID {
				response.RunID = latestRun.ID
				response.RunURL = fmt.Sprintf("https://app.terraform.io/app/%s/workspaces/%s/runs/%s", org, workspaceName, latestRun.ID)
				response.Message = fmt.Sprintf("Configuration uploaded and run %s created", latestRun.ID)
			}
		}
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return toolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}

// createConfigTarball creates a tar.gz archive from a map of files
func createConfigTarball(files map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)

	for name, content := range files {
		header := &tar.Header{
			Name:    name,
			Mode:    0644,
			Size:    int64(len(content)),
			ModTime: time.Now(),
		}

		if err := tw.WriteHeader(header); err != nil {
			return nil, fmt.Errorf("failed to write tar header for %s: %w", name, err)
		}

		if _, err := tw.Write(content); err != nil {
			return nil, fmt.Errorf("failed to write tar content for %s: %w", name, err)
		}
	}

	if err := tw.Close(); err != nil {
		return nil, fmt.Errorf("failed to close tar writer: %w", err)
	}

	if err := gzw.Close(); err != nil {
		return nil, fmt.Errorf("failed to close gzip writer: %w", err)
	}

	return buf.Bytes(), nil
}

// uploadConfigurationToTFC uploads a configuration tarball to HCP Terraform
func uploadConfigurationToTFC(uploadURL string, data []byte, logger *log.Logger) error {
	req, err := http.NewRequest("PUT", uploadURL, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("failed to create upload request: %w", err)
	}

	req.Header.Set("Content-Type", "application/octet-stream")
	req.ContentLength = int64(len(data))

	httpClient := &http.Client{Timeout: 60 * time.Second}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to upload configuration: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("upload failed with status %d: %s", resp.StatusCode, string(body))
	}

	logger.WithField("size", len(data)).Info("Configuration uploaded successfully")
	return nil
}

// Helper functions for error handling
func toolError(logger *log.Logger, msg string, err error) (*mcp.CallToolResult, error) {
	if err != nil {
		logger.WithError(err).Error(msg)
		return mcp.NewToolResultError(fmt.Sprintf("%s: %v", msg, err)), nil
	}
	logger.Error(msg)
	return mcp.NewToolResultError(msg), nil
}

func toolErrorf(logger *log.Logger, format string, args ...interface{}) (*mcp.CallToolResult, error) {
	msg := fmt.Sprintf(format, args...)
	logger.Error(msg)
	return mcp.NewToolResultError(msg), nil
}
