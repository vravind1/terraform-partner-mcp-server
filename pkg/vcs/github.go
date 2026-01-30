// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package vcs

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// GitHubClient implements the Client interface for GitHub
type GitHubClient struct {
	token      string
	baseURL    string
	httpClient *http.Client
}

// GitHubConfig holds configuration for GitHub client
type GitHubConfig struct {
	Token   string
	BaseURL string // Optional, defaults to https://api.github.com
}

// NewGitHubClient creates a new GitHub client
func NewGitHubClient(cfg GitHubConfig) (*GitHubClient, error) {
	if cfg.Token == "" {
		return nil, fmt.Errorf("GitHub token is required")
	}

	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = "https://api.github.com"
	}

	return &GitHubClient{
		token:   cfg.Token,
		baseURL: strings.TrimSuffix(baseURL, "/"),
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}, nil
}

// Provider returns the VCS provider type
func (c *GitHubClient) Provider() Provider {
	return ProviderGitHub
}

// doRequest performs an HTTP request to the GitHub API
func (c *GitHubClient) doRequest(ctx context.Context, method, path string, body io.Reader) (*http.Response, error) {
	url := c.baseURL + path
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}

	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	return c.httpClient.Do(req)
}

// ValidateAccess checks if the token has access to the repository
func (c *GitHubClient) ValidateAccess(ctx context.Context, repo string) error {
	resp, err := c.doRequest(ctx, "GET", "/repos/"+repo, nil)
	if err != nil {
		return fmt.Errorf("failed to access repository: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return fmt.Errorf("repository not found or no access: %s", repo)
	}
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("GitHub API error: %s - %s", resp.Status, string(body))
	}

	return nil
}

// GetFileContent retrieves file content from a repository
func (c *GitHubClient) GetFileContent(ctx context.Context, repo, branch, path string) ([]byte, error) {
	endpoint := fmt.Sprintf("/repos/%s/contents/%s?ref=%s", repo, path, branch)
	resp, err := c.doRequest(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to get file content: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return nil, fmt.Errorf("file not found: %s", path)
	}
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("GitHub API error: %s - %s", resp.Status, string(body))
	}

	var result struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
		SHA      string `json:"sha"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	if result.Encoding != "base64" {
		return nil, fmt.Errorf("unexpected encoding: %s", result.Encoding)
	}

	content, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(result.Content, "\n", ""))
	if err != nil {
		return nil, fmt.Errorf("failed to decode content: %w", err)
	}

	return content, nil
}

// getFileSHA retrieves the SHA of a file (needed for updates)
func (c *GitHubClient) getFileSHA(ctx context.Context, repo, branch, path string) (string, error) {
	endpoint := fmt.Sprintf("/repos/%s/contents/%s?ref=%s", repo, path, branch)
	resp, err := c.doRequest(ctx, "GET", endpoint, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return "", nil // File doesn't exist yet
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("failed to get file SHA: %s", resp.Status)
	}

	var result struct {
		SHA string `json:"sha"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}

	return result.SHA, nil
}

// getRef gets the SHA of a branch reference
func (c *GitHubClient) getRef(ctx context.Context, repo, branch string) (string, error) {
	endpoint := fmt.Sprintf("/repos/%s/git/ref/heads/%s", repo, branch)
	resp, err := c.doRequest(ctx, "GET", endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("failed to get ref: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("failed to get branch ref: %s - %s", resp.Status, string(body))
	}

	var result struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}

	return result.Object.SHA, nil
}

// CreateBranch creates a new branch from a base branch
func (c *GitHubClient) CreateBranch(ctx context.Context, repo, baseBranch, newBranch string) error {
	// Get the SHA of the base branch
	baseSHA, err := c.getRef(ctx, repo, baseBranch)
	if err != nil {
		return fmt.Errorf("failed to get base branch SHA: %w", err)
	}

	// Create the new branch
	payload := map[string]string{
		"ref": "refs/heads/" + newBranch,
		"sha": baseSHA,
	}
	body, _ := json.Marshal(payload)

	resp, err := c.doRequest(ctx, "POST", "/repos/"+repo+"/git/refs", strings.NewReader(string(body)))
	if err != nil {
		return fmt.Errorf("failed to create branch: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 201 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("failed to create branch: %s - %s", resp.Status, string(respBody))
	}

	return nil
}

// CommitFile commits a file change to a branch
func (c *GitHubClient) CommitFile(ctx context.Context, repo, branch, path string, content []byte, message string) error {
	// Get the current file SHA if it exists
	sha, err := c.getFileSHA(ctx, repo, branch, path)
	if err != nil {
		return fmt.Errorf("failed to get file SHA: %w", err)
	}

	// Prepare the payload
	payload := map[string]interface{}{
		"message": message,
		"content": base64.StdEncoding.EncodeToString(content),
		"branch":  branch,
	}
	if sha != "" {
		payload["sha"] = sha
	}

	body, _ := json.Marshal(payload)

	endpoint := fmt.Sprintf("/repos/%s/contents/%s", repo, path)
	resp, err := c.doRequest(ctx, "PUT", endpoint, strings.NewReader(string(body)))
	if err != nil {
		return fmt.Errorf("failed to commit file: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 && resp.StatusCode != 201 {
		respBody, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("failed to commit file: %s - %s", resp.Status, string(respBody))
	}

	return nil
}

// CreatePullRequest creates a pull request
func (c *GitHubClient) CreatePullRequest(ctx context.Context, opts PullRequestOptions) (*PullRequest, error) {
	payload := map[string]interface{}{
		"title": opts.Title,
		"body":  opts.Body,
		"head":  opts.Head,
		"base":  opts.Base,
		"draft": opts.Draft,
	}

	body, _ := json.Marshal(payload)

	endpoint := fmt.Sprintf("/repos/%s/pulls", opts.Repo)
	resp, err := c.doRequest(ctx, "POST", endpoint, strings.NewReader(string(body)))
	if err != nil {
		return nil, fmt.Errorf("failed to create pull request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 201 {
		respBody, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("failed to create pull request: %s - %s", resp.Status, string(respBody))
	}

	var result struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
		Title   string `json:"title"`
		State   string `json:"state"`
		Head    struct {
			Ref string `json:"ref"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	pr := &PullRequest{
		Number:     result.Number,
		URL:        result.HTMLURL,
		Title:      result.Title,
		State:      result.State,
		Branch:     result.Head.Ref,
		BaseBranch: result.Base.Ref,
	}

	// Add reviewers if specified
	if len(opts.Reviewers) > 0 {
		_ = c.addReviewers(ctx, opts.Repo, result.Number, opts.Reviewers)
	}

	// Add labels if specified
	if len(opts.Labels) > 0 {
		_ = c.addLabels(ctx, opts.Repo, result.Number, opts.Labels)
	}

	return pr, nil
}

// addReviewers adds reviewers to a PR
func (c *GitHubClient) addReviewers(ctx context.Context, repo string, prNumber int, reviewers []string) error {
	payload := map[string]interface{}{
		"reviewers": reviewers,
	}
	body, _ := json.Marshal(payload)

	endpoint := fmt.Sprintf("/repos/%s/pulls/%d/requested_reviewers", repo, prNumber)
	resp, err := c.doRequest(ctx, "POST", endpoint, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return nil
}

// addLabels adds labels to a PR
func (c *GitHubClient) addLabels(ctx context.Context, repo string, prNumber int, labels []string) error {
	payload := map[string]interface{}{
		"labels": labels,
	}
	body, _ := json.Marshal(payload)

	endpoint := fmt.Sprintf("/repos/%s/issues/%d/labels", repo, prNumber)
	resp, err := c.doRequest(ctx, "POST", endpoint, strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return nil
}

// GetPullRequest retrieves a pull request by number
func (c *GitHubClient) GetPullRequest(ctx context.Context, repo string, number int) (*PullRequest, error) {
	endpoint := fmt.Sprintf("/repos/%s/pulls/%d", repo, number)
	resp, err := c.doRequest(ctx, "GET", endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to get pull request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("failed to get pull request: %s", resp.Status)
	}

	var result struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
		Title   string `json:"title"`
		State   string `json:"state"`
		Head    struct {
			Ref string `json:"ref"`
		} `json:"head"`
		Base struct {
			Ref string `json:"ref"`
		} `json:"base"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to decode response: %w", err)
	}

	return &PullRequest{
		Number:     result.Number,
		URL:        result.HTMLURL,
		Title:      result.Title,
		State:      result.State,
		Branch:     result.Head.Ref,
		BaseBranch: result.Base.Ref,
	}, nil
}

// GetDefaultBranch gets the default branch of a repository
func (c *GitHubClient) GetDefaultBranch(ctx context.Context, repo string) (string, error) {
	resp, err := c.doRequest(ctx, "GET", "/repos/"+repo, nil)
	if err != nil {
		return "", fmt.Errorf("failed to get repository info: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return "", fmt.Errorf("failed to get repository: %s", resp.Status)
	}

	var result struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", err
	}

	return result.DefaultBranch, nil
}
