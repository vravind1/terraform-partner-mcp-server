// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"sync"

	"github.com/hashicorp/terraform-mcp-server/pkg/partner"
)

// activePartnerRegistries stores partner registries keyed by session ID
var activePartnerRegistries sync.Map

// NewPartnerRegistry creates a new registry for a session
func NewPartnerRegistry(sessionID string) *partner.ResourceRegistry {
	registry := partner.NewResourceRegistry()
	activePartnerRegistries.Store(sessionID, registry)
	return registry
}

// GetPartnerRegistry retrieves the registry for a session
func GetPartnerRegistry(sessionID string) *partner.ResourceRegistry {
	if value, ok := activePartnerRegistries.Load(sessionID); ok {
		return value.(*partner.ResourceRegistry)
	}
	return nil
}

// GetOrCreatePartnerRegistry gets existing or creates new registry
func GetOrCreatePartnerRegistry(sessionID string) *partner.ResourceRegistry {
	if registry := GetPartnerRegistry(sessionID); registry != nil {
		return registry
	}
	return NewPartnerRegistry(sessionID)
}

// DeletePartnerRegistry removes the registry for a session
func DeletePartnerRegistry(sessionID string) {
	activePartnerRegistries.Delete(sessionID)
}

// activeRecommendationRegistries stores recommendation registries keyed by session ID
var activeRecommendationRegistries sync.Map

// NewRecommendationRegistry creates a new recommendation registry for a session
func NewRecommendationRegistry(sessionID string) *partner.RecommendationRegistry {
	registry := partner.NewRecommendationRegistry()
	activeRecommendationRegistries.Store(sessionID, registry)
	return registry
}

// GetRecommendationRegistry retrieves the recommendation registry for a session
func GetRecommendationRegistry(sessionID string) *partner.RecommendationRegistry {
	if value, ok := activeRecommendationRegistries.Load(sessionID); ok {
		return value.(*partner.RecommendationRegistry)
	}
	return nil
}

// GetOrCreateRecommendationRegistry gets existing or creates new recommendation registry
func GetOrCreateRecommendationRegistry(sessionID string) *partner.RecommendationRegistry {
	if registry := GetRecommendationRegistry(sessionID); registry != nil {
		return registry
	}
	return NewRecommendationRegistry(sessionID)
}

// DeleteRecommendationRegistry removes the recommendation registry for a session
func DeleteRecommendationRegistry(sessionID string) {
	activeRecommendationRegistries.Delete(sessionID)
}
