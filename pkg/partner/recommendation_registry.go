// Copyright IBM Corp. 2025
// SPDX-License-Identifier: MPL-2.0

package partner

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// RecommendationRegistry stores recommendations and sources for a session.
// It provides indexed access for fast lookups by various criteria.
type RecommendationRegistry struct {
	mu sync.RWMutex

	// Source storage
	sources map[string]RecommendationSource

	// Recommendation storage
	recommendations map[string]*Recommendation

	// Indexes for fast lookup
	bySource    map[string][]string                    // sourceID -> []recommendationID
	byCategory  map[RecommendationCategory][]string    // category -> []recommendationID
	bySeverity  map[RecommendationSeverity][]string    // severity -> []recommendationID
	byStatus    map[RecommendationStatus][]string      // status -> []recommendationID
	byResource  map[string][]string                    // cloudResourceID -> []recommendationID
	byTFAddress map[string][]string                    // "org/ws/addr" -> []recommendationID

	// Terraform resource index for auto-matching
	tfResourceIndex *TerraformResourceIndex
}

// NewRecommendationRegistry creates a new recommendation registry
func NewRecommendationRegistry() *RecommendationRegistry {
	return &RecommendationRegistry{
		sources:         make(map[string]RecommendationSource),
		recommendations: make(map[string]*Recommendation),
		bySource:        make(map[string][]string),
		byCategory:      make(map[RecommendationCategory][]string),
		bySeverity:      make(map[RecommendationSeverity][]string),
		byStatus:        make(map[RecommendationStatus][]string),
		byResource:      make(map[string][]string),
		byTFAddress:     make(map[string][]string),
		tfResourceIndex: NewTerraformResourceIndex(),
	}
}

// GetTerraformResourceIndex returns the Terraform resource index
func (r *RecommendationRegistry) GetTerraformResourceIndex() *TerraformResourceIndex {
	return r.tfResourceIndex
}

// IndexWorkspaceState indexes resources from a Terraform workspace state
func (r *RecommendationRegistry) IndexWorkspaceState(org, workspace string, stateJSON []byte) error {
	return r.tfResourceIndex.IndexWorkspaceState(org, workspace, stateJSON)
}

// AutoLinkRecommendation tries to automatically link a recommendation's resources to Terraform
func (r *RecommendationRegistry) AutoLinkRecommendation(rec *Recommendation) int {
	if rec == nil || r.tfResourceIndex == nil {
		return 0
	}

	linked := 0
	for i := range rec.AffectedResources {
		res := &rec.AffectedResources[i]

		// Skip if already linked
		if res.TerraformAddress != "" {
			linked++
			continue
		}

		// Try to find in index
		var tfInfo *TerraformResourceInfo

		// Try by cloud resource ID (usually ARN)
		if res.CloudResourceID != "" {
			tfInfo = r.tfResourceIndex.LookupByARN(res.CloudResourceID)
		}

		if tfInfo != nil {
			res.TerraformAddress = tfInfo.TerraformAddress
			res.Workspace = &tfInfo.Workspace
			linked++
		}
	}

	return linked
}

// RegisterSource adds a recommendation source to the registry
func (r *RecommendationRegistry) RegisterSource(source RecommendationSource) error {
	if source == nil {
		return fmt.Errorf("source cannot be nil")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	sourceID := source.ID()
	if sourceID == "" {
		return fmt.Errorf("source ID cannot be empty")
	}

	r.sources[sourceID] = source
	return nil
}

// GetSource returns a source by ID
func (r *RecommendationRegistry) GetSource(sourceID string) RecommendationSource {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.sources[sourceID]
}

// ListSources returns all registered sources
func (r *RecommendationRegistry) ListSources() []RecommendationSource {
	r.mu.RLock()
	defer r.mu.RUnlock()

	sources := make([]RecommendationSource, 0, len(r.sources))
	for _, source := range r.sources {
		sources = append(sources, source)
	}
	return sources
}

// RemoveSource removes a source and all its recommendations
func (r *RecommendationRegistry) RemoveSource(sourceID string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.sources, sourceID)

	// Remove all recommendations from this source
	if recIDs, ok := r.bySource[sourceID]; ok {
		for _, recID := range recIDs {
			r.removeRecommendationUnlocked(recID)
		}
		delete(r.bySource, sourceID)
	}
}

// SyncSource syncs recommendations from a specific source
func (r *RecommendationRegistry) SyncSource(ctx context.Context, sourceID string) (*SyncResult, error) {
	source := r.GetSource(sourceID)
	if source == nil {
		return nil, fmt.Errorf("source not found: %s", sourceID)
	}

	startTime := time.Now()
	result := &SyncResult{
		SourceID:   sourceID,
		SourceName: source.Name(),
		SyncedAt:   startTime,
	}

	// Fetch recommendations from source
	recommendations, err := source.Sync(ctx)
	if err != nil {
		result.Success = false
		result.Error = err.Error()
		result.DurationMs = time.Since(startTime).Milliseconds()
		return result, err
	}

	// Track existing recommendations for this source
	r.mu.RLock()
	existingIDs := make(map[string]bool)
	if recIDs, ok := r.bySource[sourceID]; ok {
		for _, id := range recIDs {
			existingIDs[id] = true
		}
	}
	r.mu.RUnlock()

	// Store new recommendations
	newIDs := make(map[string]bool)
	for i := range recommendations {
		rec := &recommendations[i]
		rec.SyncedAt = startTime
		rec.LastUpdated = startTime

		if existingIDs[rec.ID] {
			result.UpdatedRecommendations++
		} else {
			result.NewRecommendations++
		}

		r.StoreRecommendation(rec)
		newIDs[rec.ID] = true
	}

	// Mark recommendations no longer present as resolved
	r.mu.Lock()
	for id := range existingIDs {
		if !newIDs[id] {
			if rec, ok := r.recommendations[id]; ok {
				if rec.Status == StatusOpen || rec.Status == StatusInProgress {
					rec.Status = StatusResolved
					now := time.Now()
					rec.ResolvedAt = &now
					result.ResolvedRecommendations++
				}
			}
		}
	}
	r.mu.Unlock()

	result.Success = true
	result.RecommendationsFound = len(recommendations)
	result.DurationMs = time.Since(startTime).Milliseconds()

	return result, nil
}

// SyncAll syncs recommendations from all registered sources
func (r *RecommendationRegistry) SyncAll(ctx context.Context) ([]*SyncResult, error) {
	sources := r.ListSources()
	results := make([]*SyncResult, 0, len(sources))

	for _, source := range sources {
		result, _ := r.SyncSource(ctx, source.ID())
		results = append(results, result)
	}

	return results, nil
}

// StoreRecommendation adds or updates a recommendation in the registry
func (r *RecommendationRegistry) StoreRecommendation(rec *Recommendation) {
	if rec == nil || rec.ID == "" {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	// Remove old indexes if updating
	if _, exists := r.recommendations[rec.ID]; exists {
		r.removeFromIndexesUnlocked(rec.ID)
	}

	// Store recommendation
	r.recommendations[rec.ID] = rec

	// Update indexes
	r.bySource[rec.SourceID] = append(r.bySource[rec.SourceID], rec.ID)
	r.byCategory[rec.Category] = append(r.byCategory[rec.Category], rec.ID)
	r.bySeverity[rec.Severity] = append(r.bySeverity[rec.Severity], rec.ID)
	r.byStatus[rec.Status] = append(r.byStatus[rec.Status], rec.ID)

	// Index affected resources
	for _, res := range rec.AffectedResources {
		if res.CloudResourceID != "" {
			r.byResource[res.CloudResourceID] = append(r.byResource[res.CloudResourceID], rec.ID)
		}
		if res.TerraformAddress != "" && res.Workspace != nil {
			key := fmt.Sprintf("%s/%s/%s", res.Workspace.Organization, res.Workspace.Workspace, res.TerraformAddress)
			r.byTFAddress[key] = append(r.byTFAddress[key], rec.ID)
		}
	}
}

// Get returns a recommendation by ID
func (r *RecommendationRegistry) Get(recommendationID string) *Recommendation {
	r.mu.RLock()
	defer r.mu.RUnlock()

	return r.recommendations[recommendationID]
}

// List returns recommendations matching the given filters
func (r *RecommendationRegistry) List(filters RecommendationFilters) []*Recommendation {
	r.mu.RLock()
	defer r.mu.RUnlock()

	// Start with all recommendations or filtered set
	var candidateIDs []string

	if filters.SourceID != "" {
		candidateIDs = r.bySource[filters.SourceID]
	} else if filters.Category != "" {
		candidateIDs = r.byCategory[filters.Category]
	} else if filters.Severity != "" {
		candidateIDs = r.bySeverity[filters.Severity]
	} else if filters.Status != "" {
		candidateIDs = r.byStatus[filters.Status]
	} else {
		// No filter, get all
		candidateIDs = make([]string, 0, len(r.recommendations))
		for id := range r.recommendations {
			candidateIDs = append(candidateIDs, id)
		}
	}

	// Apply additional filters
	results := make([]*Recommendation, 0)
	for _, id := range candidateIDs {
		rec := r.recommendations[id]
		if rec == nil {
			continue
		}

		// Apply filters
		if filters.SourceID != "" && rec.SourceID != filters.SourceID {
			continue
		}
		if filters.SourceType != "" && rec.SourceType != filters.SourceType {
			continue
		}
		if filters.Category != "" && rec.Category != filters.Category {
			continue
		}
		if filters.Severity != "" && !severityAtLeast(rec.Severity, filters.Severity) {
			continue
		}
		if filters.Status != "" && rec.Status != filters.Status {
			continue
		}
		if filters.ResourceType != "" && !r.hasResourceType(rec, filters.ResourceType) {
			continue
		}
		if filters.HasTerraformLink != nil {
			hasLink := r.hasTerraformLink(rec)
			if *filters.HasTerraformLink != hasLink {
				continue
			}
		}

		results = append(results, rec)

		// Apply limit
		if filters.Limit > 0 && len(results) >= filters.Limit {
			break
		}
	}

	return results
}

// GetByResource returns recommendations affecting a specific cloud resource
func (r *RecommendationRegistry) GetByResource(cloudResourceID string) []*Recommendation {
	r.mu.RLock()
	defer r.mu.RUnlock()

	recIDs := r.byResource[cloudResourceID]
	results := make([]*Recommendation, 0, len(recIDs))
	for _, id := range recIDs {
		if rec := r.recommendations[id]; rec != nil {
			results = append(results, rec)
		}
	}
	return results
}

// GetByTerraformAddress returns recommendations linked to a Terraform resource
func (r *RecommendationRegistry) GetByTerraformAddress(ws WorkspaceRef, addr TerraformAddress) []*Recommendation {
	r.mu.RLock()
	defer r.mu.RUnlock()

	key := fmt.Sprintf("%s/%s/%s", ws.Organization, ws.Workspace, addr)
	recIDs := r.byTFAddress[key]
	results := make([]*Recommendation, 0, len(recIDs))
	for _, id := range recIDs {
		if rec := r.recommendations[id]; rec != nil {
			results = append(results, rec)
		}
	}
	return results
}

// LinkToTerraform links a recommendation's affected resource to a Terraform address
func (r *RecommendationRegistry) LinkToTerraform(recommendationID string, resourceIndex int, ws WorkspaceRef, addr TerraformAddress) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec := r.recommendations[recommendationID]
	if rec == nil {
		return fmt.Errorf("recommendation not found: %s", recommendationID)
	}

	if resourceIndex < 0 || resourceIndex >= len(rec.AffectedResources) {
		return fmt.Errorf("invalid resource index: %d (recommendation has %d resources)", resourceIndex, len(rec.AffectedResources))
	}

	// Update the affected resource
	rec.AffectedResources[resourceIndex].TerraformAddress = addr
	rec.AffectedResources[resourceIndex].Workspace = &ws
	rec.LastUpdated = time.Now()

	// Update index
	key := fmt.Sprintf("%s/%s/%s", ws.Organization, ws.Workspace, addr)
	r.byTFAddress[key] = append(r.byTFAddress[key], recommendationID)

	return nil
}

// GetSummary returns aggregate statistics for recommendations
func (r *RecommendationRegistry) GetSummary() *RecommendationSummary {
	r.mu.RLock()
	defer r.mu.RUnlock()

	summary := &RecommendationSummary{
		Total:           len(r.recommendations),
		BySeverity:      make(map[RecommendationSeverity]int),
		ByCategory:      make(map[RecommendationCategory]int),
		ByStatus:        make(map[RecommendationStatus]int),
		BySource:        make(map[string]int),
		SavingsCurrency: "USD",
	}

	for _, rec := range r.recommendations {
		summary.BySeverity[rec.Severity]++
		summary.ByCategory[rec.Category]++
		summary.ByStatus[rec.Status]++
		summary.BySource[rec.SourceID]++

		if rec.EstimatedSavings != nil {
			summary.TotalEstimatedSavings += rec.EstimatedSavings.EstimatedMonthlySavings
			if rec.EstimatedSavings.Currency != "" {
				summary.SavingsCurrency = rec.EstimatedSavings.Currency
			}
		}

		if r.hasTerraformLink(rec) {
			summary.LinkedToTerraform++
		}
	}

	return summary
}

// UpdateStatus updates the status of a recommendation
func (r *RecommendationRegistry) UpdateStatus(recommendationID string, status RecommendationStatus) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rec := r.recommendations[recommendationID]
	if rec == nil {
		return fmt.Errorf("recommendation not found: %s", recommendationID)
	}

	oldStatus := rec.Status
	rec.Status = status
	rec.LastUpdated = time.Now()

	if status == StatusResolved {
		now := time.Now()
		rec.ResolvedAt = &now
	}

	// Update status index
	r.byStatus[oldStatus] = removeFromSlice(r.byStatus[oldStatus], recommendationID)
	r.byStatus[status] = append(r.byStatus[status], recommendationID)

	return nil
}

// Count returns the total number of recommendations
func (r *RecommendationRegistry) Count() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.recommendations)
}

// Clear removes all recommendations (but keeps sources)
func (r *RecommendationRegistry) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.recommendations = make(map[string]*Recommendation)
	r.bySource = make(map[string][]string)
	r.byCategory = make(map[RecommendationCategory][]string)
	r.bySeverity = make(map[RecommendationSeverity][]string)
	r.byStatus = make(map[RecommendationStatus][]string)
	r.byResource = make(map[string][]string)
	r.byTFAddress = make(map[string][]string)
}

// Helper methods

func (r *RecommendationRegistry) removeRecommendationUnlocked(recID string) {
	r.removeFromIndexesUnlocked(recID)
	delete(r.recommendations, recID)
}

func (r *RecommendationRegistry) removeFromIndexesUnlocked(recID string) {
	rec := r.recommendations[recID]
	if rec == nil {
		return
	}

	r.bySource[rec.SourceID] = removeFromSlice(r.bySource[rec.SourceID], recID)
	r.byCategory[rec.Category] = removeFromSlice(r.byCategory[rec.Category], recID)
	r.bySeverity[rec.Severity] = removeFromSlice(r.bySeverity[rec.Severity], recID)
	r.byStatus[rec.Status] = removeFromSlice(r.byStatus[rec.Status], recID)

	for _, res := range rec.AffectedResources {
		if res.CloudResourceID != "" {
			r.byResource[res.CloudResourceID] = removeFromSlice(r.byResource[res.CloudResourceID], recID)
		}
		if res.TerraformAddress != "" && res.Workspace != nil {
			key := fmt.Sprintf("%s/%s/%s", res.Workspace.Organization, res.Workspace.Workspace, res.TerraformAddress)
			r.byTFAddress[key] = removeFromSlice(r.byTFAddress[key], recID)
		}
	}
}

func removeFromSlice(slice []string, value string) []string {
	for i, v := range slice {
		if v == value {
			return append(slice[:i], slice[i+1:]...)
		}
	}
	return slice
}

func (r *RecommendationRegistry) hasResourceType(rec *Recommendation, resourceType string) bool {
	for _, res := range rec.AffectedResources {
		if res.ResourceType == resourceType {
			return true
		}
	}
	return false
}

func (r *RecommendationRegistry) hasTerraformLink(rec *Recommendation) bool {
	for _, res := range rec.AffectedResources {
		if res.TerraformAddress != "" {
			return true
		}
	}
	return false
}

// severityAtLeast returns true if the actual severity is at least as severe as the minimum
func severityAtLeast(actual, minimum RecommendationSeverity) bool {
	severityOrder := map[RecommendationSeverity]int{
		SeverityCritical: 5,
		SeverityHigh:     4,
		SeverityMedium:   3,
		SeverityLow:      2,
		SeverityInfo:     1,
	}

	return severityOrder[actual] >= severityOrder[minimum]
}
