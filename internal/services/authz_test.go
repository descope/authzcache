package services

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/descope/authzcache/internal/services/caches"
	"github.com/descope/authzcache/internal/services/metrics"
	cctx "github.com/descope/backend/common/pkg/common/context"
	"github.com/descope/go-sdk/descope"
	"github.com/descope/go-sdk/descope/logger"
	"github.com/descope/go-sdk/descope/sdk"
	mocksmgmt "github.com/descope/go-sdk/descope/tests/mocks/mgmt"
	"github.com/stretchr/testify/require"
)

type mockCache struct {
	caches.ProjectAuthzCacheMock
	pollingStarted bool
}

func TestNewAuthzCache(t *testing.T) {
	mockCacheCreator := func(_ context.Context, _ caches.RemoteChangesChecker) (caches.ProjectAuthzCache, error) {
		return nil, nil
	}
	mockRemoteClientCreator := func(_ string, _ logger.LoggerInterface) (sdk.Management, error) {
		return nil, nil
	}
	ac, err := New(context.TODO(), mockCacheCreator, mockRemoteClientCreator, nil)
	require.NoError(t, err)
	require.NotNil(t, ac)
	require.NotNil(t, ac.(*authzCache).projectCacheCreator)
	require.NotNil(t, ac.(*authzCache).remoteClientCreator)
}

func injectAuthzMocks(t *testing.T) (AuthzCache, *mocksmgmt.MockManagement, *mockCache) {
	mockSDK := &mocksmgmt.MockManagement{
		MockFGA:   &mocksmgmt.MockFGA{},
		MockAuthz: &mocksmgmt.MockAuthz{},
	}
	mockRemoteClientCreator := func(_ string, _ logger.LoggerInterface) (sdk.Management, error) {
		return mockSDK, nil
	}
	mockCache := &mockCache{}
	// default: schema already loaded (no conditions) so ensureSchemaLoaded is a no-op; lazy-load/ABAC tests override GetSchemaFunc
	mockCache.GetSchemaFunc = func() *descope.FGASchema {
		return &descope.FGASchema{}
	}
	mockCache.StartRemoteChangesPollingFunc = func(_ context.Context) {
		mockCache.pollingStarted = true
	}
	mockCacheCreator := func(_ context.Context, _ caches.RemoteChangesChecker) (caches.ProjectAuthzCache, error) {
		return mockCache, nil
	}
	// create AuthzCache with mocks
	ac, err := New(context.TODO(), mockCacheCreator, mockRemoteClientCreator, nil)
	require.NoError(t, err)
	return ac, mockSDK, mockCache
}

func TestCreateFGASchema(t *testing.T) {
	// setup mocks
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	cacheUpdateCallCount := 0
	sdkUpdateCallCount := 0
	dsl := "schema definition"
	mockSDK.MockFGA.SaveSchemaAssert = func(schema *descope.FGASchema) {
		require.Equal(t, dsl, schema.Schema)
		sdkUpdateCallCount++
	}
	mockCache.UpdateCacheWithSchemaFunc = func(_ context.Context, schema *descope.FGASchema) {
		require.Equal(t, dsl, schema.Schema)
		cacheUpdateCallCount++
	}
	// run test
	err := ac.CreateFGASchema(context.TODO(), dsl)
	require.NoError(t, err)
	// check call counts
	require.Equal(t, 1, cacheUpdateCallCount)
	require.Equal(t, 1, sdkUpdateCallCount)
	require.True(t, mockCache.pollingStarted)
}

func TestCreateFGARelations(t *testing.T) {
	// setup mocks
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	cacheUpdateCallCount := 0
	sdkUpdateCallCount := 0
	relations := []*descope.FGARelation{{Resource: "mario", Target: "luigi", Relation: "littleBro"}, {Resource: "luigi", Target: "mario", Relation: "bigBro"}}
	mockSDK.MockFGA.CreateRelationsAssert = func(rels []*descope.FGARelation) {
		require.Equal(t, relations, rels)
		sdkUpdateCallCount++
	}
	mockCache.UpdateCacheWithAddedRelationsFunc = func(_ context.Context, relations []*descope.FGARelation) {
		require.Equal(t, relations, relations)
		cacheUpdateCallCount++
	}
	// run test
	err := ac.CreateFGARelations(context.TODO(), relations)
	require.NoError(t, err)
	// check call counts
	require.Equal(t, 1, cacheUpdateCallCount)
	require.Equal(t, 1, sdkUpdateCallCount)
	require.True(t, mockCache.pollingStarted)
}

func TestCreateFGAEmptyRelations(t *testing.T) {
	// setup mocks
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	mockSDK.MockFGA.CreateRelationsAssert = func(_ []*descope.FGARelation) {
		require.Fail(t, "should not be called")
	}
	mockCache.UpdateCacheWithAddedRelationsFunc = func(_ context.Context, _ []*descope.FGARelation) {
		require.Fail(t, "should not be called")
	}
	// run test
	err := ac.CreateFGARelations(context.TODO(), nil)
	require.NoError(t, err)
	err = ac.CreateFGARelations(context.TODO(), []*descope.FGARelation{})
	require.NoError(t, err)
	require.False(t, mockCache.pollingStarted)
}

func TestDeleteFGARelations(t *testing.T) {
	// setup mocks
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	cacheUpdateCallCount := 0
	sdkUpdateCallCount := 0
	relations := []*descope.FGARelation{{Resource: "mario", Target: "luigi", Relation: "littleBro"}, {Resource: "luigi", Target: "mario", Relation: "bigBro"}}
	mockSDK.MockFGA.DeleteRelationsAssert = func(rels []*descope.FGARelation) {
		require.Equal(t, relations, rels)
		sdkUpdateCallCount++
	}
	mockCache.UpdateCacheWithDeletedRelationsFunc = func(_ context.Context, relations []*descope.FGARelation) {
		require.Equal(t, relations, relations)
		cacheUpdateCallCount++
	}
	// run test
	err := ac.DeleteFGARelations(context.TODO(), relations)
	require.NoError(t, err)
	// check call counts
	require.Equal(t, 1, cacheUpdateCallCount)
	require.Equal(t, 1, sdkUpdateCallCount)
	require.True(t, mockCache.pollingStarted)
}

func TestDeleteFGAEmptyRelations(t *testing.T) {
	// setup mocks
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	mockSDK.MockFGA.DeleteRelationsAssert = func(_ []*descope.FGARelation) {
		require.Fail(t, "should not be called")
	}
	mockCache.UpdateCacheWithDeletedRelationsFunc = func(_ context.Context, _ []*descope.FGARelation) {
		require.Fail(t, "should not be called")
	}
	// run test
	err := ac.DeleteFGARelations(context.TODO(), nil)
	require.NoError(t, err)
	err = ac.DeleteFGARelations(context.TODO(), []*descope.FGARelation{})
	require.NoError(t, err)
	require.False(t, mockCache.pollingStarted)
}

func TestCheckEmptyRelations(t *testing.T) {
	// setup mocks
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	// setup test data
	mockSDK.MockFGA.CheckWithContextAssert = func(_ []*descope.FGARelation, _ map[string]any) {
		require.Fail(t, "should not be called")
	}
	mockCache.CheckRelationFunc = func(_ context.Context, _ *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		require.Fail(t, "should not be called")
		return false, false, false
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {
		require.Fail(t, "should not be called")
	}
	// run test with nil relations
	result, err := ac.Check(context.TODO(), nil, nil)
	require.NoError(t, err)
	require.Empty(t, result)
	// run test with empty relations
	result, err = ac.Check(context.TODO(), []*descope.FGARelation{}, nil)
	require.NoError(t, err)
	require.Empty(t, result)
	require.False(t, mockCache.pollingStarted, "an empty check must not create a project cache")
}

func TestCheckAllInCache(t *testing.T) {
	// setup mocks
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	// setup test data
	relations := []*descope.FGARelation{{Resource: "mario", Target: "luigi", Relation: "bigBro"}, {Resource: "luigi", Target: "mario", Relation: "bigBro"}}
	expected := []*descope.FGACheck{
		{
			Allowed:  true,
			Relation: relations[0],
			Info:     &descope.FGACheckInfo{Direct: true},
		},
		{
			Allowed:  false,
			Relation: relations[1],
			Info:     &descope.FGACheckInfo{Direct: true},
		},
	}
	mockSDK.MockFGA.CheckWithContextAssert = func(_ []*descope.FGARelation, _ map[string]any) {
		require.Fail(t, "should not be called")
	}
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		if r.Resource == "mario" {
			return true, true, true
		}
		return false, true, true
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {
		require.Fail(t, "should not be called")
	}
	// run test
	result, err := ac.Check(context.TODO(), relations, nil)
	require.NoError(t, err)
	require.Equal(t, expected, result)
	require.True(t, mockCache.pollingStarted)
}

func TestCheckAllInSDK(t *testing.T) {
	// setup mocks
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	// setup test data
	relations := []*descope.FGARelation{{Resource: "mario", Target: "luigi", Relation: "bigBro"}, {Resource: "luigi", Target: "mario", Relation: "bigBro"}}
	expected := []*descope.FGACheck{
		{
			Allowed:  true,
			Relation: relations[0],
			Info:     &descope.FGACheckInfo{Direct: true},
		},
		{
			Allowed:  false,
			Relation: relations[1],
			Info:     &descope.FGACheckInfo{Direct: true},
		},
	}
	mockSDK.MockFGA.CheckWithContextAssert = func(rels []*descope.FGARelation, _ map[string]any) {
		require.Equal(t, relations, rels)
	}
	mockCache.CheckRelationFunc = func(_ context.Context, _ *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		return false, false, false
	}
	mockSDK.MockFGA.CheckWithContextResponse = expected
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, checks []*descope.FGACheck) {
		require.Equal(t, expected, checks)
	}
	// run test
	result, err := ac.Check(context.TODO(), relations, nil)
	require.NoError(t, err)
	require.Equal(t, expected, result)
	require.True(t, mockCache.pollingStarted)
}

func TestCheckWithContextPassthrough(t *testing.T) {
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	relations := []*descope.FGARelation{{Resource: "r", Target: "t", Relation: "viewer", ResourceType: "doc"}}
	wantCtx := map[string]any{"env": "prod"}
	var gotCtx map[string]any
	mockSDK.MockFGA.CheckWithContextAssert = func(_ []*descope.FGARelation, extraContext map[string]any) {
		gotCtx = extraContext
	}
	mockCache.CheckRelationFunc = func(_ context.Context, _ *descope.FGARelation) (bool, bool, bool) {
		return false, false, false
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	mockSDK.MockFGA.CheckWithContextResponse = []*descope.FGACheck{
		{Allowed: true, Relation: relations[0], Info: &descope.FGACheckInfo{Direct: true}},
	}
	result, err := ac.Check(context.TODO(), relations, wantCtx)
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.Equal(t, wantCtx, gotCtx)
}

func TestCheckMixed(t *testing.T) {
	// setup mocks
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	// setup test data
	relations := []*descope.FGARelation{
		{Resource: "mario", Target: "luigi", Relation: "bigBro"},
		{Resource: "luigi", Target: "mario", Relation: "bigBro"},
		{Resource: "mario", Target: "bowser", Relation: "enemy"},
	}
	expectedSdkRelations := []*descope.FGARelation{relations[0], relations[2]} // only the 1st and 3rd relations should be checked via sdk
	expected := []*descope.FGACheck{
		{
			Allowed:  true,
			Relation: relations[0],
			Info:     &descope.FGACheckInfo{Direct: true},
		},
		{
			Allowed:  false,
			Relation: relations[1],
			Info:     &descope.FGACheckInfo{Direct: true},
		},
		{
			Allowed:  true,
			Relation: relations[2],
			Info:     &descope.FGACheckInfo{Direct: true},
		},
	}
	mockSDK.MockFGA.CheckWithContextAssert = func(rels []*descope.FGARelation, _ map[string]any) {
		require.Equal(t, expectedSdkRelations, rels)
	}
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		if r.Resource == "luigi" && r.Target == "mario" { // only the second relation is in cache
			return false, true, true
		}
		return false, false, false
	}
	sdkChecks := []*descope.FGACheck{expected[0], expected[2]}
	mockSDK.MockFGA.CheckWithContextResponse = sdkChecks
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, checks []*descope.FGACheck) {
		require.Equal(t, sdkChecks, checks) // only the checks returning from sdk should be updated in cache
	}
	// run test
	result, err := ac.Check(context.TODO(), relations, nil)
	require.NoError(t, err)
	require.Equal(t, expected, result)
	require.True(t, mockCache.pollingStarted)
}

func TestWhoCanAccess_CacheMiss(t *testing.T) {
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	expectedTargets := []string{"user1", "user2", "user3"}
	setCacheCalled := false
	mockCache.GetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string) ([]string, bool) {
		return nil, false
	}
	mockCache.SetWhoCanAccessCachedFunc = func(_ context.Context, resource, rd, ns string, targets []string) {
		require.Equal(t, "doc1", resource)
		require.Equal(t, "viewer", rd)
		require.Equal(t, "docs", ns)
		require.Equal(t, expectedTargets, targets)
		setCacheCalled = true
	}
	mockSDK.MockAuthz.WhoCanAccessResponse = expectedTargets
	result, err := ac.WhoCanAccess(context.TODO(), "doc1", "viewer", "docs", nil)
	require.NoError(t, err)
	require.Equal(t, expectedTargets, result)
	require.True(t, setCacheCalled)
}

func TestWhoCanAccess_CacheHitWithCandidateFiltering(t *testing.T) {
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	cachedCandidates := []string{"user1", "user2", "user3"}
	mockCache.GetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string) ([]string, bool) {
		return cachedCandidates, true
	}
	mockCache.SetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string, _ []string) {
		require.Fail(t, "should not update cache on hit")
	}
	checkCallCount := 0
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		checkCallCount++
		require.Equal(t, "*", r.TargetType)
		if r.Target == "user2" {
			return false, true, true
		}
		return true, true, true
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	mockSDK.MockAuthz.WhoCanAccessAssert = func(_, _, _ string) {
		require.Fail(t, "should not call SDK on cache hit")
	}
	result, err := ac.WhoCanAccess(context.TODO(), "doc1", "viewer", "docs", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"user1", "user3"}, result)
	require.Equal(t, 3, checkCallCount)
}

func TestWhoCanAccess_CacheHitFiltersStaleResults(t *testing.T) {
	ac, _, mockCache := injectAuthzMocks(t)
	cachedCandidates := []string{"user1", "user2", "user3", "user4"}
	mockCache.GetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string) ([]string, bool) {
		return cachedCandidates, true
	}
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		return r.Target == "user1" || r.Target == "user4", true, true
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	result, err := ac.WhoCanAccess(context.TODO(), "doc1", "viewer", "docs", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"user1", "user4"}, result)
}

func TestWhatCanTargetAccess_CacheMiss(t *testing.T) {
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	expectedRelations := []*descope.AuthzRelation{
		{Resource: "doc1", RelationDefinition: "viewer", Namespace: "docs", Target: "user1"},
		{Resource: "doc2", RelationDefinition: "editor", Namespace: "docs", Target: "user1"},
	}
	setCacheCalled := false
	mockCache.GetWhatCanTargetAccessCachedFunc = func(_ context.Context, _ string) ([]*descope.AuthzRelation, bool) {
		return nil, false
	}
	mockCache.SetWhatCanTargetAccessCachedFunc = func(_ context.Context, target string, relations []*descope.AuthzRelation) {
		require.Equal(t, "user1", target)
		require.Equal(t, expectedRelations, relations)
		setCacheCalled = true
	}
	mockSDK.MockAuthz.WhatCanTargetAccessResponse = expectedRelations
	result, err := ac.WhatCanTargetAccess(context.TODO(), "user1", nil)
	require.NoError(t, err)
	require.Equal(t, expectedRelations, result)
	require.True(t, setCacheCalled)
}

func TestWhatCanTargetAccess_CacheHitWithCandidateFiltering(t *testing.T) {
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	cachedCandidates := []*descope.AuthzRelation{
		{Resource: "doc1", RelationDefinition: "viewer", Namespace: "docs", Target: "user1"},
		{Resource: "doc2", RelationDefinition: "editor", Namespace: "docs", Target: "user1"},
		{Resource: "doc3", RelationDefinition: "viewer", Namespace: "docs", Target: "user1"},
	}
	mockCache.GetWhatCanTargetAccessCachedFunc = func(_ context.Context, _ string) ([]*descope.AuthzRelation, bool) {
		return cachedCandidates, true
	}
	mockCache.SetWhatCanTargetAccessCachedFunc = func(_ context.Context, _ string, _ []*descope.AuthzRelation) {
		require.Fail(t, "should not update cache on hit")
	}
	checkCallCount := 0
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		checkCallCount++
		require.Equal(t, "*", r.TargetType)
		if r.Resource == "doc2" {
			return false, true, true
		}
		return true, true, true
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	mockSDK.MockAuthz.WhatCanTargetAccessAssert = func(_ string) {
		require.Fail(t, "should not call SDK on cache hit")
	}
	result, err := ac.WhatCanTargetAccess(context.TODO(), "user1", nil)
	require.NoError(t, err)
	require.Len(t, result, 2)
	require.Equal(t, "doc1", result[0].Resource)
	require.Equal(t, "doc3", result[1].Resource)
	require.Equal(t, 3, checkCallCount)
}

func TestWhoCanAccess_EmptyCacheHitFallsBackToSDK(t *testing.T) {
	ac, mockSDK, mockCache := injectAuthzMocks(t)
	mockCache.GetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string) ([]string, bool) {
		return []string{}, true
	}
	mockCache.SetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string, _ []string) {}
	mockCache.CheckRelationFunc = func(_ context.Context, _ *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		require.Fail(t, "should not check empty candidates")
		return false, false, false
	}
	mockSDK.MockAuthz.WhoCanAccessResponse = []string{"user1"}
	result, err := ac.WhoCanAccess(context.TODO(), "doc1", "viewer", "docs", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"user1"}, result)
}

func TestWhoCanAccess_DirectRelationRemoved_FilteredImmediately(t *testing.T) {
	ac, _, mockCache := injectAuthzMocks(t)
	mockCache.GetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string) ([]string, bool) {
		return []string{"user1", "user2", "user3"}, true
	}
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		if r.Target == "user2" {
			return false, true, true
		}
		return true, true, true
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	result, err := ac.WhoCanAccess(context.TODO(), "doc1", "viewer", "docs", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"user1", "user3"}, result)
}

func TestWhoCanAccess_IndirectRelationRemoved_FilteredImmediately(t *testing.T) {
	ac, _, mockCache := injectAuthzMocks(t)
	mockCache.GetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string) ([]string, bool) {
		return []string{"user1", "user2", "user3"}, true
	}
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		if r.Target == "user2" {
			return false, false, true
		}
		return true, false, true
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	result, err := ac.WhoCanAccess(context.TODO(), "doc1", "viewer", "docs", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"user1", "user3"}, result)
}

func TestWhoCanAccess_NewCandidateAddedViaLocalMutation_VisibleImmediately(t *testing.T) {
	ac, _, mockCache := injectAuthzMocks(t)
	callCount := 0
	mockCache.GetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string) ([]string, bool) {
		callCount++
		if callCount == 1 {
			return []string{"user1", "user2"}, true
		}
		return []string{"user1", "user2", "user3"}, true
	}
	mockCache.CheckRelationFunc = func(_ context.Context, _ *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		return true, true, true
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	result1, err := ac.WhoCanAccess(context.TODO(), "doc1", "viewer", "docs", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"user1", "user2"}, result1)
	result2, err := ac.WhoCanAccess(context.TODO(), "doc1", "viewer", "docs", nil)
	require.NoError(t, err)
	require.Equal(t, []string{"user1", "user2", "user3"}, result2)
}

func TestWhatCanTargetAccess_DirectRelationRemoved_FilteredImmediately(t *testing.T) {
	ac, _, mockCache := injectAuthzMocks(t)
	mockCache.GetWhatCanTargetAccessCachedFunc = func(_ context.Context, _ string) ([]*descope.AuthzRelation, bool) {
		return []*descope.AuthzRelation{
			{Resource: "doc1", RelationDefinition: "viewer", Namespace: "docs", Target: "user1"},
			{Resource: "doc2", RelationDefinition: "editor", Namespace: "docs", Target: "user1"},
			{Resource: "doc3", RelationDefinition: "viewer", Namespace: "docs", Target: "user1"},
		}, true
	}
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		if r.Resource == "doc2" {
			return false, true, true
		}
		return true, true, true
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	result, err := ac.WhatCanTargetAccess(context.TODO(), "user1", nil)
	require.NoError(t, err)
	require.Len(t, result, 2)
	require.Equal(t, "doc1", result[0].Resource)
	require.Equal(t, "doc3", result[1].Resource)
}

func TestWhatCanTargetAccess_IndirectRelationRemoved_FilteredImmediately(t *testing.T) {
	ac, _, mockCache := injectAuthzMocks(t)
	mockCache.GetWhatCanTargetAccessCachedFunc = func(_ context.Context, _ string) ([]*descope.AuthzRelation, bool) {
		return []*descope.AuthzRelation{
			{Resource: "doc1", RelationDefinition: "viewer", Namespace: "docs", Target: "user1"},
			{Resource: "doc2", RelationDefinition: "editor", Namespace: "docs", Target: "user1"},
		}, true
	}
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (allowed bool, direct bool, ok bool) {
		if r.Resource == "doc2" {
			return false, false, true
		}
		return true, false, true
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	result, err := ac.WhatCanTargetAccess(context.TODO(), "user1", nil)
	require.NoError(t, err)
	require.Len(t, result, 1)
	require.Equal(t, "doc1", result[0].Resource)
}

func injectAuthzMocksWithCollector(t *testing.T) (AuthzCache, *mocksmgmt.MockManagement, *mockCache, *metrics.Collector) {
	mockSDK := &mocksmgmt.MockManagement{
		MockFGA:   &mocksmgmt.MockFGA{},
		MockAuthz: &mocksmgmt.MockAuthz{},
	}
	mockRemoteClientCreator := func(_ string, _ logger.LoggerInterface) (sdk.Management, error) {
		return mockSDK, nil
	}
	mc := &mockCache{}
	mc.StartRemoteChangesPollingFunc = func(_ context.Context) {
		mc.pollingStarted = true
	}
	mockCacheCreator := func(_ context.Context, _ caches.RemoteChangesChecker) (caches.ProjectAuthzCache, error) {
		return mc, nil
	}
	collector := metrics.NewCollector()
	ac, err := New(context.TODO(), mockCacheCreator, mockRemoteClientCreator, collector)
	require.NoError(t, err)
	return ac, mockSDK, mc, collector
}

func TestWhoCanAccess_MetricsRecorded_CacheMiss(t *testing.T) {
	ac, mockSDK, mockCache, collector := injectAuthzMocksWithCollector(t)
	ctx := cctx.AddProjectID(context.TODO(), "proj1")
	mockCache.GetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string) ([]string, bool) {
		return nil, false
	}
	mockCache.SetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string, _ []string) {}
	mockSDK.MockAuthz.WhoCanAccessResponse = []string{"u1", "u2"}
	_, err := ac.WhoCanAccess(ctx, "doc1", "viewer", "docs", nil)
	require.NoError(t, err)
	snapshot := collector.SnapshotAndReset()
	require.Contains(t, snapshot, "proj1")
	agg := snapshot["proj1"][metrics.APIWhoCanAccess]
	require.NotNil(t, agg)
	require.Equal(t, int64(1), agg.TotalCalls)
	require.Equal(t, int64(0), agg.HitCount)
	require.Equal(t, int64(1), agg.MissCount)
	require.Equal(t, int64(2), agg.SumResultSize)
}

func TestWhoCanAccess_MetricsRecorded_CacheHit(t *testing.T) {
	ac, _, mockCache, collector := injectAuthzMocksWithCollector(t)
	ctx := cctx.AddProjectID(context.TODO(), "proj1")
	candidates := []string{"u1", "u2", "u3"}
	mockCache.GetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string) ([]string, bool) {
		return candidates, true
	}
	mockCache.SetWhoCanAccessCachedFunc = func(_ context.Context, _, _, _ string, _ []string) {
		require.Fail(t, "should not update cache on hit")
	}
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (bool, bool, bool) {
		return r.Target != "u2", true, true
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	_, err := ac.WhoCanAccess(ctx, "doc1", "viewer", "docs", nil)
	require.NoError(t, err)
	snapshot := collector.SnapshotAndReset()
	require.Contains(t, snapshot, "proj1")
	require.NotContains(t, snapshot["proj1"], metrics.APICheck, "the lookup's candidate filtering isn't a separate Check call")
	agg := snapshot["proj1"][metrics.APIWhoCanAccess]
	require.NotNil(t, agg)
	require.Equal(t, int64(1), agg.TotalCalls)
	require.Equal(t, int64(1), agg.HitCount)
	require.Equal(t, int64(0), agg.MissCount)
	require.Equal(t, int64(3), agg.SumCandidates)
	require.Equal(t, int64(1), agg.SumFiltered) // u2 filtered out
	require.Equal(t, int64(2), agg.SumResultSize)
}

func TestWhatCanTargetAccess_MetricsRecorded_CacheMiss(t *testing.T) {
	ac, mockSDK, mockCache, collector := injectAuthzMocksWithCollector(t)
	ctx := cctx.AddProjectID(context.TODO(), "proj1")
	expected := []*descope.AuthzRelation{
		{Resource: "doc1", RelationDefinition: "viewer", Namespace: "docs", Target: "u1"},
	}
	mockCache.GetWhatCanTargetAccessCachedFunc = func(_ context.Context, _ string) ([]*descope.AuthzRelation, bool) {
		return nil, false
	}
	mockCache.SetWhatCanTargetAccessCachedFunc = func(_ context.Context, _ string, _ []*descope.AuthzRelation) {}
	mockSDK.MockAuthz.WhatCanTargetAccessResponse = expected
	_, err := ac.WhatCanTargetAccess(ctx, "u1", nil)
	require.NoError(t, err)
	snapshot := collector.SnapshotAndReset()
	require.Contains(t, snapshot, "proj1")
	agg := snapshot["proj1"][metrics.APIWhatCanTargetAccess]
	require.NotNil(t, agg)
	require.Equal(t, int64(1), agg.TotalCalls)
	require.Equal(t, int64(0), agg.HitCount)
	require.Equal(t, int64(1), agg.MissCount)
	require.Equal(t, int64(1), agg.SumResultSize)
}

func TestWhatCanTargetAccess_MetricsRecorded_CacheHit(t *testing.T) {
	ac, _, mockCache, collector := injectAuthzMocksWithCollector(t)
	ctx := cctx.AddProjectID(context.TODO(), "proj1")
	candidates := []*descope.AuthzRelation{
		{Resource: "doc1", RelationDefinition: "viewer", Namespace: "docs", Target: "u1"},
		{Resource: "doc2", RelationDefinition: "editor", Namespace: "docs", Target: "u1"},
		{Resource: "doc3", RelationDefinition: "viewer", Namespace: "docs", Target: "u1"},
	}
	mockCache.GetWhatCanTargetAccessCachedFunc = func(_ context.Context, _ string) ([]*descope.AuthzRelation, bool) {
		return candidates, true
	}
	mockCache.SetWhatCanTargetAccessCachedFunc = func(_ context.Context, _ string, _ []*descope.AuthzRelation) {
		require.Fail(t, "should not update cache on hit")
	}
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (bool, bool, bool) {
		return r.Resource != "doc2", true, true // doc2 filtered out
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	_, err := ac.WhatCanTargetAccess(ctx, "u1", nil)
	require.NoError(t, err)
	snapshot := collector.SnapshotAndReset()
	require.Contains(t, snapshot, "proj1")
	require.NotContains(t, snapshot["proj1"], metrics.APICheck, "the lookup's candidate filtering isn't a separate Check call")
	agg := snapshot["proj1"][metrics.APIWhatCanTargetAccess]
	require.NotNil(t, agg)
	require.Equal(t, int64(1), agg.TotalCalls)
	require.Equal(t, int64(1), agg.HitCount)
	require.Equal(t, int64(0), agg.MissCount)
	require.Equal(t, int64(3), agg.SumCandidates)
	require.Equal(t, int64(1), agg.SumFiltered) // doc2 filtered out
	require.Equal(t, int64(2), agg.SumResultSize)
}

func TestCheck_MetricsRecorded_FullCacheHit(t *testing.T) {
	ac, mockSDK, mockCache, collector := injectAuthzMocksWithCollector(t)
	ctx := cctx.AddProjectID(context.TODO(), "proj1")
	relations := []*descope.FGARelation{
		{Resource: "mario", Target: "luigi", Relation: "bigBro"},
		{Resource: "luigi", Target: "mario", Relation: "bigBro"},
	}
	mockSDK.MockFGA.CheckWithContextAssert = func(_ []*descope.FGARelation, _ map[string]any) {
		require.Fail(t, "should not be called on full cache hit")
	}
	mockCache.CheckRelationFunc = func(_ context.Context, _ *descope.FGARelation) (bool, bool, bool) {
		return true, true, true
	}
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {
		require.Fail(t, "should not be called on full cache hit")
	}
	_, err := ac.Check(ctx, relations, nil)
	require.NoError(t, err)
	snapshot := collector.SnapshotAndReset()
	require.Contains(t, snapshot, "proj1")
	agg := snapshot["proj1"][metrics.APICheck]
	require.NotNil(t, agg)
	require.Equal(t, int64(1), agg.TotalCalls)
	require.Equal(t, int64(1), agg.HitCount)
	require.Equal(t, int64(0), agg.MissCount)
	require.Equal(t, int64(0), agg.SumCandidates) // full hit: nothing sent to SDK
	require.Equal(t, int64(2), agg.SumResultSize)
}

func TestCheck_MetricsRecorded_FullCacheMiss(t *testing.T) {
	ac, mockSDK, mockCache, collector := injectAuthzMocksWithCollector(t)
	ctx := cctx.AddProjectID(context.TODO(), "proj1")
	relations := []*descope.FGARelation{
		{Resource: "mario", Target: "luigi", Relation: "bigBro"},
		{Resource: "luigi", Target: "mario", Relation: "bigBro"},
	}
	sdkResponse := []*descope.FGACheck{
		{Allowed: true, Relation: relations[0], Info: &descope.FGACheckInfo{Direct: true}},
		{Allowed: false, Relation: relations[1], Info: &descope.FGACheckInfo{Direct: true}},
	}
	mockCache.CheckRelationFunc = func(_ context.Context, _ *descope.FGARelation) (bool, bool, bool) {
		return false, false, false
	}
	mockSDK.MockFGA.CheckWithContextResponse = sdkResponse
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	_, err := ac.Check(ctx, relations, nil)
	require.NoError(t, err)
	snapshot := collector.SnapshotAndReset()
	require.Contains(t, snapshot, "proj1")
	agg := snapshot["proj1"][metrics.APICheck]
	require.NotNil(t, agg)
	require.Equal(t, int64(1), agg.TotalCalls)
	require.Equal(t, int64(0), agg.HitCount)
	require.Equal(t, int64(1), agg.MissCount)
	require.Equal(t, int64(2), agg.SumCandidates) // full miss: all 2 relations sent to SDK
	require.Equal(t, int64(2), agg.SumResultSize)
}

func TestCheck_MetricsRecorded_PartialHit(t *testing.T) {
	ac, mockSDK, mockCache, collector := injectAuthzMocksWithCollector(t)
	ctx := cctx.AddProjectID(context.TODO(), "proj1")
	relations := []*descope.FGARelation{
		{Resource: "mario", Target: "luigi", Relation: "bigBro"},
		{Resource: "luigi", Target: "mario", Relation: "bigBro"}, // only this one in cache
		{Resource: "mario", Target: "bowser", Relation: "enemy"},
	}
	sdkResponse := []*descope.FGACheck{
		{Allowed: true, Relation: relations[0], Info: &descope.FGACheckInfo{Direct: true}},
		{Allowed: true, Relation: relations[2], Info: &descope.FGACheckInfo{Direct: true}},
	}
	mockCache.CheckRelationFunc = func(_ context.Context, r *descope.FGARelation) (bool, bool, bool) {
		if r.Resource == "luigi" && r.Target == "mario" {
			return false, true, true // cached
		}
		return false, false, false // not cached
	}
	mockSDK.MockFGA.CheckWithContextResponse = sdkResponse
	mockCache.UpdateCacheWithChecksFunc = func(_ context.Context, _ []*descope.FGACheck) {}
	_, err := ac.Check(ctx, relations, nil)
	require.NoError(t, err)
	snapshot := collector.SnapshotAndReset()
	require.Contains(t, snapshot, "proj1")
	agg := snapshot["proj1"][metrics.APICheck]
	require.NotNil(t, agg)
	require.Equal(t, int64(1), agg.TotalCalls)
	require.Equal(t, int64(0), agg.HitCount)
	require.Equal(t, int64(1), agg.MissCount)
	require.Equal(t, int64(2), agg.SumCandidates) // 2 relations sent to SDK (1 was cached)
	require.Equal(t, int64(0), agg.SumFiltered)
	require.Equal(t, int64(3), agg.SumResultSize)
}

func BenchmarkCheck(b *testing.B) {
	for _, numRelations := range []int{500, 1000, 5000} {
		name := fmt.Sprintf("relations=%d", numRelations)
		b.Run(name, func(b *testing.B) {
			ctx := context.TODO()
			projectCache, err := caches.NewProjectAuthzCache(ctx, nil)
			if err != nil {
				b.Fatal(err)
			}
			halfIdx := numRelations / 2
			// pre-populate cache with first half — these are always cache hits
			fixedRelations := make([]*descope.FGARelation, halfIdx)
			cachedChecks := make([]*descope.FGACheck, halfIdx)
			for i := range halfIdx {
				fixedRelations[i] = &descope.FGARelation{
					Resource:     fmt.Sprintf("cached-r-%d", i),
					Target:       fmt.Sprintf("cached-t-%d", i),
					Relation:     "viewer",
					ResourceType: "doc",
				}
				cachedChecks[i] = &descope.FGACheck{
					Allowed:  i%2 == 0,
					Relation: fixedRelations[i],
					Info:     &descope.FGACheckInfo{Direct: true},
				}
			}
			projectCache.UpdateCacheWithChecks(ctx, cachedChecks)
			// SDK response for the miss half (fixed length, reused across goroutines)
			missCount := numRelations - halfIdx
			sdkResponse := make([]*descope.FGACheck, missCount)
			for i := range sdkResponse {
				sdkResponse[i] = &descope.FGACheck{
					Allowed:  i%2 == 0,
					Relation: &descope.FGARelation{Resource: fmt.Sprintf("sdk-r-%d", i), Target: fmt.Sprintf("sdk-t-%d", i), Relation: "viewer", ResourceType: "doc"},
					Info:     &descope.FGACheckInfo{Direct: true},
				}
			}
			mockFGA := &mocksmgmt.MockFGA{
				CheckWithContextResponse: sdkResponse,
				CheckWithContextAssert: func(_ []*descope.FGARelation, _ map[string]any) {
					time.Sleep(time.Millisecond) // simulate SDK latency
				},
			}
			mockSDK := &mocksmgmt.MockManagement{
				MockFGA:   mockFGA,
				MockAuthz: &mocksmgmt.MockAuthz{},
			}
			mockRemoteClientCreator := func(_ string, _ logger.LoggerInterface) (sdk.Management, error) {
				return mockSDK, nil
			}
			mockCacheCreator := func(_ context.Context, _ caches.RemoteChangesChecker) (caches.ProjectAuthzCache, error) {
				return projectCache, nil
			}
			ac, err := New(ctx, mockCacheCreator, mockRemoteClientCreator, nil)
			if err != nil {
				b.Fatal(err)
			}
			// warm up: trigger project cache creation
			warmupResp := mockFGA.CheckWithContextResponse
			mockFGA.CheckWithContextResponse = []*descope.FGACheck{{Allowed: true, Relation: fixedRelations[0], Info: &descope.FGACheckInfo{Direct: true}}}
			mockFGA.CheckWithContextAssert = nil
			_, _ = ac.Check(ctx, fixedRelations[:1], nil)
			mockFGA.CheckWithContextResponse = warmupResp
			mockFGA.CheckWithContextAssert = func(_ []*descope.FGARelation, _ map[string]any) {
				time.Sleep(time.Millisecond)
			}

			var counter atomic.Int64
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					id := counter.Add(1)
					// first half: fixed relations (cache hits), second half: unique (always misses)
					rels := make([]*descope.FGARelation, numRelations)
					copy(rels[:halfIdx], fixedRelations)
					for j := halfIdx; j < numRelations; j++ {
						rels[j] = &descope.FGARelation{
							Resource:     fmt.Sprintf("r-%d-%d", id, j),
							Target:       fmt.Sprintf("t-%d-%d", id, j),
							Relation:     "viewer",
							ResourceType: "doc",
						}
					}
					_, _ = ac.Check(ctx, rels, nil)
				}
			})
		})
	}
}

// regionSDK mimics Descope for one condition-gated grant: alice always has access, bob only when context has region=eu.
type regionSDK struct {
	*mocksmgmt.MockManagement
	authz *regionAuthz
}

func (s *regionSDK) Authz() sdk.Authz { return s.authz }

type regionAuthz struct {
	*mocksmgmt.MockAuthz
	contexts []map[string]any // context of every lookup that reached Descope, in order
}

func (a *regionAuthz) WhoCanAccess(ctx context.Context, resource, relationDefinition, namespace string) ([]string, error) {
	return a.WhoCanAccessWithContext(ctx, resource, relationDefinition, namespace, nil)
}

func (a *regionAuthz) WhoCanAccessWithContext(_ context.Context, _, _, _ string, extraContext map[string]any) ([]string, error) {
	a.contexts = append(a.contexts, extraContext)
	if extraContext["region"] == "eu" {
		return []string{"alice", "bob"}, nil
	}
	return []string{"alice"}, nil
}

func (a *regionAuthz) WhatCanTargetAccess(ctx context.Context, target string) ([]*descope.AuthzRelation, error) {
	return a.WhatCanTargetAccessWithContext(ctx, target, nil)
}

func (a *regionAuthz) WhatCanTargetAccessWithContext(_ context.Context, target string, extraContext map[string]any) ([]*descope.AuthzRelation, error) {
	a.contexts = append(a.contexts, extraContext)
	relations := []*descope.AuthzRelation{{Resource: "public", RelationDefinition: "viewer", Namespace: "docs", Target: target}}
	if extraContext["region"] == "eu" {
		relations = append(relations, &descope.AuthzRelation{Resource: "eu-only", RelationDefinition: "viewer", Namespace: "docs", Target: target})
	}
	return relations, nil
}

// noPollingCache is the real cache without its background polling goroutine.
type noPollingCache struct {
	caches.ProjectAuthzCache
}

func (noPollingCache) StartRemoteChangesPolling(_ context.Context) {}

// newRegionAuthzCache uses the real cache, so the tests see what one caller leaves behind for the next.
func newRegionAuthzCache(t *testing.T) (AuthzCache, *regionAuthz) {
	fga := &mocksmgmt.MockFGA{}
	// cached candidates are re-checked before they are returned: allow all of them, so an entry cached for the wrong caller shows up in the result
	fga.CheckWithContextAssert = func(relations []*descope.FGARelation, _ map[string]any) {
		fga.CheckWithContextResponse = nil
		for _, r := range relations {
			fga.CheckWithContextResponse = append(fga.CheckWithContextResponse, &descope.FGACheck{Allowed: true, Relation: r, Info: &descope.FGACheckInfo{Direct: true}})
		}
	}
	authz := &regionAuthz{MockAuthz: &mocksmgmt.MockAuthz{}}
	remote := &regionSDK{MockManagement: &mocksmgmt.MockManagement{MockFGA: fga}, authz: authz}
	ac, err := New(context.TODO(),
		func(ctx context.Context, checker caches.RemoteChangesChecker) (caches.ProjectAuthzCache, error) {
			cache, err := caches.NewProjectAuthzCache(ctx, checker)
			return noPollingCache{cache}, err
		},
		func(_ string, _ logger.LoggerInterface) (sdk.Management, error) { return remote, nil },
		nil)
	require.NoError(t, err)
	return ac, authz
}

func TestLookups_ContextDependentAnswersAreNotShared(t *testing.T) {
	lookups := map[string]struct {
		lookup      func(ac AuthzCache, extraContext map[string]any) ([]string, error)
		always      string
		conditional string // returned only for region=eu
	}{
		"WhoCanAccess": {
			lookup: func(ac AuthzCache, extraContext map[string]any) ([]string, error) {
				return ac.WhoCanAccess(context.TODO(), "doc1", "viewer", "docs", extraContext)
			},
			always:      "alice",
			conditional: "bob",
		},
		"WhatCanTargetAccess": {
			lookup: func(ac AuthzCache, extraContext map[string]any) ([]string, error) {
				relations, err := ac.WhatCanTargetAccess(context.TODO(), "bob", extraContext)
				var resources []string
				for _, r := range relations {
					resources = append(resources, r.Resource)
				}
				return resources, err
			},
			always:      "public",
			conditional: "eu-only",
		},
	}
	eu, us := map[string]any{"region": "eu"}, map[string]any{"region": "us"}
	for name, tc := range lookups {
		t.Run(name, func(t *testing.T) {
			ac, authz := newRegionAuthzCache(t)
			steps := []struct {
				name         string
				extraContext map[string]any
				expected     []string
			}{
				{"eu caller on an empty cache", eu, []string{tc.always, tc.conditional}},
				{"us caller after the eu answer", us, []string{tc.always}},
				{"no context after both", nil, []string{tc.always}},
				{"eu caller after the no-context answer was cached", eu, []string{tc.always, tc.conditional}},
				{"no context is served from the cache", nil, []string{tc.always}},
				{"empty context is the same as no context", map[string]any{}, []string{tc.always}},
			}
			for _, step := range steps {
				result, err := tc.lookup(ac, step.extraContext)
				require.NoError(t, err, step.name)
				require.Equal(t, step.expected, result, step.name)
			}
			// the last two steps never reach Descope: lookups without context are still cached
			require.Equal(t, []map[string]any{eu, us, nil, eu}, authz.contexts)
		})
	}
}
