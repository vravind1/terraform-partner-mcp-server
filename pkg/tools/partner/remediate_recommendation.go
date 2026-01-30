// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/hashicorp/go-tfe"
	"github.com/hashicorp/terraform-mcp-server/pkg/client"
	"github.com/hashicorp/terraform-mcp-server/pkg/partner"
	"github.com/hashicorp/terraform-mcp-server/pkg/vcs"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	log "github.com/sirupsen/logrus"
)

// RemediateRecommendation creates a tool to preview or apply remediation for a recommendation
func RemediateRecommendation(logger *log.Logger) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool("remediate_recommendation",
			mcp.WithDescription(`Preview or apply remediation for a recommendation.

This tool creates a Terraform run to fix the issues identified in a recommendation.
The affected resources must be linked to Terraform resources first using
link_recommendation_resource.

IMPORTANT: This tool can modify infrastructure. Use preview_only=true first
to see what changes will be made.

Requires ENABLE_TF_OPERATIONS=true environment variable for apply operations.`),
			mcp.WithTitleAnnotation("Remediate recommendation"),
			mcp.WithReadOnlyHintAnnotation(false),
			mcp.WithDestructiveHintAnnotation(true),
			mcp.WithString("recommendation_id",
				mcp.Required(),
				mcp.Description("ID of the recommendation to remediate"),
			),
			mcp.WithBoolean("preview_only",
				mcp.Description("Only preview changes, don't apply (default: true)"),
			),
			mcp.WithBoolean("confirm",
				mcp.Description("Must be true to apply changes (required if preview_only=false)"),
			),
			mcp.WithBoolean("auto_apply",
				mcp.Description("Auto-apply after successful plan (default: false)"),
			),
		),
		Handler: func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return remediateRecommendationHandler(ctx, req, logger)
		},
	}
}

// RemediateRecommendationResponse is the response from remediate_recommendation
type RemediateRecommendationResponse struct {
	Success          bool                         `json:"success"`
	RecommendationID string                       `json:"recommendation_id"`
	PreviewOnly      bool                         `json:"preview_only"`
	WorkflowType     string                       `json:"workflow_type"` // "cli" or "vcs"
	RunID            string                       `json:"run_id,omitempty"`
	RunURL           string                       `json:"run_url,omitempty"`
	RunStatus        string                       `json:"run_status,omitempty"`
	PRURL            string                       `json:"pr_url,omitempty"`
	PRNumber         int                          `json:"pr_number,omitempty"`
	BranchName       string                       `json:"branch_name,omitempty"`
	TargetResources  []string                     `json:"target_resources"`
	Workspace        *partner.WorkspaceRef        `json:"workspace,omitempty"`
	Message          string                       `json:"message"`
	Remediation      *partner.RemediationGuidance `json:"remediation,omitempty"`
	CodeChanges      []partner.CodeChange         `json:"code_changes,omitempty"`
}

func remediateRecommendationHandler(ctx context.Context, request mcp.CallToolRequest, logger *log.Logger) (*mcp.CallToolResult, error) {
	session := server.ClientSessionFromContext(ctx)
	if session == nil {
		return ToolError(logger, "no active session", nil)
	}

	// Parse parameters
	recommendationID, err := request.RequireString("recommendation_id")
	if err != nil {
		return ToolError(logger, "missing required input: recommendation_id", err)
	}

	previewOnly := request.GetBool("preview_only", true)
	confirm := request.GetBool("confirm", false)
	autoApply := request.GetBool("auto_apply", false)

	// If not preview only, require confirmation
	if !previewOnly && !confirm {
		return ToolErrorf(logger, "Confirmation required. Set 'confirm' to true to apply remediation changes.")
	}

	// Get recommendation registry
	recRegistry := client.GetOrCreateRecommendationRegistry(session.SessionID())

	// Get the recommendation
	recommendation := recRegistry.Get(recommendationID)
	if recommendation == nil {
		return ToolErrorf(logger, "recommendation not found: %s", recommendationID)
	}

	// Find resources linked to Terraform
	var linkedResources []partner.AffectedResource
	var targetAddresses []string
	var workspace *partner.WorkspaceRef

	for _, res := range recommendation.AffectedResources {
		if res.TerraformAddress != "" && res.Workspace != nil {
			linkedResources = append(linkedResources, res)
			targetAddresses = append(targetAddresses, string(res.TerraformAddress))
			if workspace == nil {
				workspace = res.Workspace
			} else if workspace.Organization != res.Workspace.Organization || workspace.Workspace != res.Workspace.Workspace {
				return ToolErrorf(logger, "all linked resources must be in the same workspace")
			}
		}
	}

	if len(linkedResources) == 0 {
		return ToolErrorf(logger, "no resources linked to Terraform. Use link_recommendation_resource first.")
	}

	// Get TFE client
	tfeClient, err := client.GetTfeClientFromContext(ctx, logger)
	if err != nil {
		return ToolError(logger, "failed to get Terraform client", err)
	}

	// Get workspace to check if VCS-driven
	ws, err := tfeClient.Workspaces.Read(ctx, workspace.Organization, workspace.Workspace)
	if err != nil {
		return ToolErrorf(logger, "workspace '%s/%s' not found: %v", workspace.Organization, workspace.Workspace, err)
	}

	// Determine workflow type
	isVCSDriven := ws.VCSRepo != nil && ws.VCSRepo.Identifier != ""

	if isVCSDriven {
		return handleVCSRemediation(ctx, session.SessionID(), tfeClient, ws, recommendation, linkedResources, targetAddresses, workspace, previewOnly, logger)
	}

	return handleCLIRemediation(ctx, tfeClient, ws, recommendation, recRegistry, recommendationID, targetAddresses, workspace, autoApply, logger)
}

// handleVCSRemediation handles remediation for VCS-driven workspaces
func handleVCSRemediation(
	ctx context.Context,
	sessionID string,
	tfeClient *tfe.Client,
	ws *tfe.Workspace,
	recommendation *partner.Recommendation,
	linkedResources []partner.AffectedResource,
	targetAddresses []string,
	workspace *partner.WorkspaceRef,
	previewOnly bool,
	logger *log.Logger,
) (*mcp.CallToolResult, error) {
	// Generate code fix
	codeGen := partner.NewCodeGenerator()
	fix, err := codeGen.GenerateFix(recommendation, nil, nil)
	if err != nil {
		return ToolErrorf(logger, "failed to generate code fix: %v", err)
	}

	// Check if VCS client is configured
	vcsClient := client.GetVCSClient(sessionID)

	if vcsClient == nil {
		// No VCS client - show manual instructions
		response := RemediateRecommendationResponse{
			Success:          true,
			RecommendationID: recommendation.ID,
			PreviewOnly:      true,
			WorkflowType:     "vcs",
			TargetResources:  targetAddresses,
			Workspace:        workspace,
			Remediation:      recommendation.Remediation,
			CodeChanges:      fix.Changes,
			Message: fmt.Sprintf(`This workspace is VCS-driven (repo: %s). To remediate:

1. Configure VCS integration using configure_vcs tool with your GitHub token
2. Or manually apply these changes to your Terraform code:

Branch: %s
Commit message: %s

Changes:
%s

After pushing changes, a new run will be triggered automatically.`,
				ws.VCSRepo.Identifier,
				fix.BranchName,
				fix.CommitMessage,
				codeGen.GetChangeDescription(fix.Changes)),
		}

		responseJSON, err := json.Marshal(response)
		if err != nil {
			return ToolError(logger, "failed to marshal response", err)
		}

		return mcp.NewToolResultText(string(responseJSON)), nil
	}

	// VCS client configured - we can create a PR
	if previewOnly {
		response := RemediateRecommendationResponse{
			Success:          true,
			RecommendationID: recommendation.ID,
			PreviewOnly:      true,
			WorkflowType:     "vcs",
			BranchName:       fix.BranchName,
			TargetResources:  targetAddresses,
			Workspace:        workspace,
			Remediation:      recommendation.Remediation,
			CodeChanges:      fix.Changes,
			Message: fmt.Sprintf(`Preview: Will create a PR in %s with branch '%s'.

Proposed changes:
%s

Set preview_only=false and confirm=true to create the PR.`,
				ws.VCSRepo.Identifier,
				fix.BranchName,
				codeGen.GetChangeDescription(fix.Changes)),
		}

		responseJSON, err := json.Marshal(response)
		if err != nil {
			return ToolError(logger, "failed to marshal response", err)
		}

		return mcp.NewToolResultText(string(responseJSON)), nil
	}

	// Create the PR
	repo := ws.VCSRepo.Identifier
	baseBranch := ws.VCSRepo.Branch
	if baseBranch == "" {
		// Get default branch from VCS
		defaultBranch, err := getDefaultBranch(ctx, vcsClient, repo)
		if err != nil {
			baseBranch = "main" // fallback
		} else {
			baseBranch = defaultBranch
		}
	}

	// Get the working directory if set
	workingDir := ws.WorkingDirectory
	if workingDir == "" {
		workingDir = "."
	}

	// Fetch the Terraform files that need to be modified
	// For now, we try to find main.tf or similar in the working directory
	filesToModify := []string{"main.tf"}
	if workingDir != "." && workingDir != "" {
		for i, f := range filesToModify {
			filesToModify[i] = strings.TrimPrefix(workingDir+"/"+f, "./")
		}
	}

	// Create a unique branch name with timestamp
	branchName := fmt.Sprintf("%s-%d", fix.BranchName, time.Now().Unix())

	// Create branch
	err = vcsClient.CreateBranch(ctx, repo, baseBranch, branchName)
	if err != nil {
		return ToolErrorf(logger, "failed to create branch: %v", err)
	}

	logger.WithFields(log.Fields{
		"repo":       repo,
		"branch":     branchName,
		"base":       baseBranch,
	}).Info("Created remediation branch")

	// Get file content, apply changes, and commit
	var modifiedFiles []string
	for _, filePath := range filesToModify {
		content, err := vcsClient.GetFileContent(ctx, repo, baseBranch, filePath)
		if err != nil {
			logger.WithError(err).Warnf("Could not read file %s, skipping", filePath)
			continue
		}

		// Apply the fix
		fixWithContent, err := codeGen.GenerateFix(recommendation, content, nil)
		if err != nil {
			logger.WithError(err).Warnf("Could not generate fix for %s, skipping", filePath)
			continue
		}

		if fixWithContent.ModifiedContent != "" && fixWithContent.ModifiedContent != string(content) {
			// Commit the modified file
			err = vcsClient.CommitFile(ctx, repo, branchName, filePath, []byte(fixWithContent.ModifiedContent), fix.CommitMessage)
			if err != nil {
				return ToolErrorf(logger, "failed to commit changes to %s: %v", filePath, err)
			}
			modifiedFiles = append(modifiedFiles, filePath)
		}
	}

	if len(modifiedFiles) == 0 {
		return ToolErrorf(logger, "no files were modified. The automatic fix may not apply to the current code structure. Manual changes may be required.")
	}

	// Create PR
	prOpts := vcs.PullRequestOptions{
		Repo:   repo,
		Title:  fix.PRTitle,
		Body:   fix.PRBody,
		Head:   branchName,
		Base:   baseBranch,
		Labels: []string{"remediation", "terraform", string(recommendation.Category)},
	}

	pr, err := vcsClient.CreatePullRequest(ctx, prOpts)
	if err != nil {
		return ToolErrorf(logger, "failed to create pull request: %v", err)
	}

	logger.WithFields(log.Fields{
		"pr_number": pr.Number,
		"pr_url":    pr.URL,
		"repo":      repo,
	}).Info("Created remediation PR")

	// Update recommendation status
	recRegistry := client.GetOrCreateRecommendationRegistry(sessionID)
	recRegistry.UpdateStatus(recommendation.ID, partner.StatusInProgress)

	response := RemediateRecommendationResponse{
		Success:          true,
		RecommendationID: recommendation.ID,
		PreviewOnly:      false,
		WorkflowType:     "vcs",
		PRURL:            pr.URL,
		PRNumber:         pr.Number,
		BranchName:       branchName,
		TargetResources:  targetAddresses,
		Workspace:        workspace,
		CodeChanges:      fix.Changes,
		Message: fmt.Sprintf(`Created PR #%d for remediation.

PR URL: %s
Branch: %s → %s

Modified files: %v

Once merged, a Terraform run will be triggered automatically.`,
			pr.Number,
			pr.URL,
			branchName,
			baseBranch,
			modifiedFiles),
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}

// handleCLIRemediation handles remediation for CLI-driven workspaces
// It downloads the current config, applies fixes, uploads new config, and triggers a run
func handleCLIRemediation(
	ctx context.Context,
	tfeClient *tfe.Client,
	ws *tfe.Workspace,
	recommendation *partner.Recommendation,
	recRegistry *partner.RecommendationRegistry,
	recommendationID string,
	targetAddresses []string,
	workspace *partner.WorkspaceRef,
	autoApply bool,
	logger *log.Logger,
) (*mcp.CallToolResult, error) {
	// Generate code fix
	codeGen := partner.NewCodeGenerator()
	fix, err := codeGen.GenerateFix(recommendation, nil, nil)
	if err != nil {
		return ToolErrorf(logger, "failed to generate code fix: %v", err)
	}

	// Get the current configuration version
	cvList, err := tfeClient.ConfigurationVersions.List(ctx, ws.ID, &tfe.ConfigurationVersionListOptions{
		ListOptions: tfe.ListOptions{PageSize: 1},
	})
	if err != nil {
		return ToolErrorf(logger, "failed to list configuration versions: %v", err)
	}

	if len(cvList.Items) == 0 {
		return ToolErrorf(logger, "no configuration version found for workspace. Please upload Terraform configuration first using 'terraform init' and 'terraform plan'.")
	}

	currentCV := cvList.Items[0]
	logger.WithFields(log.Fields{
		"cv_id":  currentCV.ID,
		"status": currentCV.Status,
	}).Info("Found current configuration version")

	// Download the current configuration
	configFiles, err := downloadConfigurationVersion(ctx, tfeClient, currentCV.ID, logger)
	if err != nil {
		return ToolErrorf(logger, "failed to download configuration: %v", err)
	}

	if len(configFiles) == 0 {
		return ToolErrorf(logger, "no Terraform files found in current configuration")
	}

	logger.WithField("file_count", len(configFiles)).Info("Downloaded configuration files")

	// Apply the fix to the configuration files
	modifiedFiles := make(map[string][]byte)
	var changesApplied []string

	for filePath, content := range configFiles {
		// Only process .tf files
		if !strings.HasSuffix(filePath, ".tf") {
			modifiedFiles[filePath] = content
			continue
		}

		// Generate fix with the actual file content
		fixResult, err := codeGen.GenerateFix(recommendation, content, nil)
		if err != nil {
			modifiedFiles[filePath] = content
			continue
		}

		if fixResult.ModifiedContent != "" && fixResult.ModifiedContent != string(content) {
			modifiedFiles[filePath] = []byte(fixResult.ModifiedContent)
			changesApplied = append(changesApplied, filePath)
			logger.WithField("file", filePath).Info("Applied fix to file")
		} else {
			modifiedFiles[filePath] = content
		}
	}

	if len(changesApplied) == 0 {
		return ToolErrorf(logger, "no changes could be applied to the Terraform configuration. The automatic fix may not match the current code structure. Manual changes may be required.\n\nSuggested changes:\n%s", codeGen.GetChangeDescription(fix.Changes))
	}

	// Create a new configuration version
	newCV, err := tfeClient.ConfigurationVersions.Create(ctx, ws.ID, tfe.ConfigurationVersionCreateOptions{
		AutoQueueRuns: tfe.Bool(false), // We'll create the run manually
		Speculative:   tfe.Bool(false),
	})
	if err != nil {
		return ToolErrorf(logger, "failed to create configuration version: %v", err)
	}

	logger.WithFields(log.Fields{
		"cv_id":      newCV.ID,
		"upload_url": newCV.UploadURL,
	}).Info("Created new configuration version")

	// Create tar.gz of modified files
	configTarball, err := createConfigTarball(modifiedFiles)
	if err != nil {
		return ToolErrorf(logger, "failed to create configuration tarball: %v", err)
	}

	// Upload the configuration
	err = uploadConfiguration(newCV.UploadURL, configTarball, logger)
	if err != nil {
		return ToolErrorf(logger, "failed to upload configuration: %v", err)
	}

	logger.Info("Uploaded modified configuration")

	// Wait for the configuration version to be ready
	for i := 0; i < 30; i++ {
		cv, err := tfeClient.ConfigurationVersions.Read(ctx, newCV.ID)
		if err != nil {
			return ToolErrorf(logger, "failed to check configuration version status: %v", err)
		}

		if cv.Status == tfe.ConfigurationUploaded {
			logger.Info("Configuration version is ready")
			break
		}

		if cv.Status == tfe.ConfigurationErrored {
			return ToolErrorf(logger, "configuration version errored: %s", cv.ErrorMessage)
		}

		time.Sleep(1 * time.Second)
	}

	// Create run message
	message := fmt.Sprintf("Remediation for: %s", recommendation.Title)
	if len(message) > 100 {
		message = message[:97] + "..."
	}

	// Create run options
	runOptions := tfe.RunCreateOptions{
		Workspace:            ws,
		ConfigurationVersion: newCV,
		Message:              &message,
		AutoApply:            tfe.Bool(autoApply),
	}

	// Create the run
	run, err := tfeClient.Runs.Create(ctx, runOptions)
	if err != nil {
		return ToolError(logger, "failed to create remediation run", err)
	}

	// Build run URL
	runURL := fmt.Sprintf("https://app.terraform.io/app/%s/workspaces/%s/runs/%s",
		workspace.Organization, workspace.Workspace, run.ID)

	// Update recommendation status
	recRegistry.UpdateStatus(recommendationID, partner.StatusInProgress)

	statusMsg := fmt.Sprintf("Remediation run created with modified configuration. Modified files: %v", changesApplied)
	if autoApply {
		statusMsg += " Changes will be applied after successful plan."
	} else {
		statusMsg += " Use apply_remediation or the HCP Terraform UI to apply after plan completes."
	}

	response := RemediateRecommendationResponse{
		Success:          true,
		RecommendationID: recommendationID,
		PreviewOnly:      false,
		WorkflowType:     "cli",
		RunID:            run.ID,
		RunURL:           runURL,
		RunStatus:        string(run.Status),
		TargetResources:  targetAddresses,
		Workspace:        workspace,
		CodeChanges:      fix.Changes,
		Message:          statusMsg,
	}

	responseJSON, err := json.Marshal(response)
	if err != nil {
		return ToolError(logger, "failed to marshal response", err)
	}

	return mcp.NewToolResultText(string(responseJSON)), nil
}

// downloadConfigurationVersion downloads and extracts a configuration version
func downloadConfigurationVersion(ctx context.Context, tfeClient *tfe.Client, cvID string, logger *log.Logger) (map[string][]byte, error) {
	// Get the configuration version to verify it exists
	cv, err := tfeClient.ConfigurationVersions.Read(ctx, cvID)
	if err != nil {
		return nil, fmt.Errorf("failed to read configuration version: %w", err)
	}

	// Download the configuration - go-tfe returns []byte directly
	data, err := tfeClient.ConfigurationVersions.Download(ctx, cvID)
	if err != nil {
		return nil, fmt.Errorf("failed to download configuration: %w", err)
	}

	logger.WithFields(log.Fields{
		"cv_id":  cvID,
		"size":   len(data),
		"status": cv.Status,
	}).Debug("Downloaded configuration tarball")

	// Extract the tar.gz
	files, err := extractTarGz(data)
	if err != nil {
		return nil, fmt.Errorf("failed to extract configuration: %w", err)
	}

	return files, nil
}

// extractTarGz extracts a tar.gz archive and returns a map of filename to content
func extractTarGz(data []byte) (map[string][]byte, error) {
	files := make(map[string][]byte)

	gzr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to create gzip reader: %w", err)
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("failed to read tar entry: %w", err)
		}

		// Skip directories
		if header.Typeflag == tar.TypeDir {
			continue
		}

		// Read file content
		content, err := io.ReadAll(tr)
		if err != nil {
			return nil, fmt.Errorf("failed to read file %s: %w", header.Name, err)
		}

		// Normalize the path (remove leading ./ if present)
		name := strings.TrimPrefix(header.Name, "./")
		files[name] = content
	}

	return files, nil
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

// uploadConfiguration uploads a configuration tarball to HCP Terraform
func uploadConfiguration(uploadURL string, data []byte, logger *log.Logger) error {
	req, err := http.NewRequest("PUT", uploadURL, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("failed to create upload request: %w", err)
	}

	req.Header.Set("Content-Type", "application/octet-stream")
	req.ContentLength = int64(len(data))

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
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

// getDefaultBranch gets the default branch from VCS
func getDefaultBranch(ctx context.Context, vcsClient vcs.Client, repo string) (string, error) {
	// Type assert to check if it's a GitHub client with GetDefaultBranch
	type defaultBranchGetter interface {
		GetDefaultBranch(ctx context.Context, repo string) (string, error)
	}

	if getter, ok := vcsClient.(defaultBranchGetter); ok {
		return getter.GetDefaultBranch(ctx, repo)
	}

	return "main", nil
}
