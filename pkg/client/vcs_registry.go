// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"sync"

	"github.com/hashicorp/terraform-mcp-server/pkg/vcs"
)

// vcsClients stores VCS clients per session
var vcsClients = make(map[string]vcs.Client)
var vcsClientsMu sync.RWMutex

// SetVCSClient sets the VCS client for a session
func SetVCSClient(sessionID string, client vcs.Client) {
	vcsClientsMu.Lock()
	defer vcsClientsMu.Unlock()
	vcsClients[sessionID] = client
}

// GetVCSClient gets the VCS client for a session
func GetVCSClient(sessionID string) vcs.Client {
	vcsClientsMu.RLock()
	defer vcsClientsMu.RUnlock()
	return vcsClients[sessionID]
}

// DeleteVCSClient removes the VCS client for a session
func DeleteVCSClient(sessionID string) {
	vcsClientsMu.Lock()
	defer vcsClientsMu.Unlock()
	delete(vcsClients, sessionID)
}

// HasVCSClient checks if a session has a VCS client configured
func HasVCSClient(sessionID string) bool {
	vcsClientsMu.RLock()
	defer vcsClientsMu.RUnlock()
	_, exists := vcsClients[sessionID]
	return exists
}
