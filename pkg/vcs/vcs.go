// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package vcs

import (
	"context"
)

// Provider represents a VCS provider type
type Provider string

const (
	ProviderGitHub    Provider = "github"
	ProviderGitLab    Provider = "gitlab"
	ProviderBitbucket Provider = "bitbucket"
)

// Client is the interface for VCS operations
type Client interface {
	// Provider returns the VCS provider type
	Provider() Provider

	// GetFileContent retrieves file content from a repository
	GetFileContent(ctx context.Context, repo, branch, path string) ([]byte, error)

	// CreateBranch creates a new branch from a base branch
	CreateBranch(ctx context.Context, repo, baseBranch, newBranch string) error

	// CommitFile commits a file change to a branch
	CommitFile(ctx context.Context, repo, branch, path string, content []byte, message string) error

	// CreatePullRequest creates a pull request
	CreatePullRequest(ctx context.Context, opts PullRequestOptions) (*PullRequest, error)

	// GetPullRequest retrieves a pull request by number
	GetPullRequest(ctx context.Context, repo string, number int) (*PullRequest, error)

	// ValidateAccess checks if the token has access to the repository
	ValidateAccess(ctx context.Context, repo string) error
}

// PullRequestOptions contains options for creating a PR
type PullRequestOptions struct {
	Repo        string   // Repository in "owner/repo" format
	Title       string   // PR title
	Body        string   // PR description (markdown)
	Head        string   // Source branch
	Base        string   // Target branch (e.g., "main")
	Labels      []string // Labels to add
	Reviewers   []string // Reviewers to request
	Draft       bool     // Create as draft PR
}

// PullRequest represents a created pull request
type PullRequest struct {
	Number    int      `json:"number"`
	URL       string   `json:"url"`
	Title     string   `json:"title"`
	State     string   `json:"state"`
	Branch    string   `json:"branch"`
	BaseBranch string  `json:"base_branch"`
}

// FileChange represents a file change for a commit
type FileChange struct {
	Path       string `json:"path"`
	Content    []byte `json:"content"`
	OldContent []byte `json:"old_content,omitempty"`
}

// RepoInfo contains information about a VCS repository
type RepoInfo struct {
	Provider     Provider `json:"provider"`
	Owner        string   `json:"owner"`
	Name         string   `json:"name"`
	FullName     string   `json:"full_name"` // "owner/name"
	DefaultBranch string  `json:"default_branch"`
	HTTPSURL     string   `json:"https_url"`
	SSHURL       string   `json:"ssh_url"`
}
