package model

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/agent_setting"
	"github.com/glebarez/sqlite"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupAgentTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })

	oldDB := DB
	oldRedis := common.RedisEnabled
	DB = db
	common.SetMainDatabaseType(common.DatabaseTypeSQLite)
	common.RedisEnabled = false
	t.Cleanup(func() {
		DB = oldDB
		common.RedisEnabled = oldRedis
	})

	require.NoError(t, db.AutoMigrate(&User{}, &UserSession{}, &SystemTask{}))
	require.NoError(t, migrateAgentTables())
	return db
}

func TestAgentMigrationIdempotency(t *testing.T) {
	db := setupAgentTestDB(t)
	// Running migration a second time must succeed cleanly and preserve tables.
	require.NoError(t, migrateAgentTables())

	tables := []string{
		"agents",
		"agent_sub_users",
		"agent_pricing_templates",
		"agent_price_rules",
		"agent_ledger",
		"agent_profit_records",
		"agent_audit_logs",
		"agent_applications",
	}
	for _, tbl := range tables {
		assert.True(t, db.Migrator().HasTable(tbl), "table %s must exist", tbl)
	}
}

func TestAgentReservedPrefixesAndValidation(t *testing.T) {
	prev := agent_setting.GetConfig()
	t.Cleanup(func() { agent_setting.SetConfig(prev) })

	agent_setting.SetConfig(agent_setting.Config{
		Enabled:             true,
		RootDomain:          "28.al",
		PrimaryDomain:       "new.28.al",
		EnvReservedPrefixes: []string{"site1", "Site2", "legacy-portal"},
	})

	cases := []struct {
		prefix  string
		wantErr error
	}{
		{"alice", nil},
		{"Alice-AI01", nil},
		{"ab", agent_setting.ErrInvalidSubdomainPrefix},
		{"123456", agent_setting.ErrInvalidSubdomainPrefix},
		{"bad--name", agent_setting.ErrInvalidSubdomainPrefix},
		{"-badstart", agent_setting.ErrInvalidSubdomainPrefix},
		{"new", agent_setting.ErrReservedSubdomainPrefix},
		{"api", agent_setting.ErrReservedSubdomainPrefix},
		{"admin", agent_setting.ErrReservedSubdomainPrefix},
		{"site1", agent_setting.ErrReservedSubdomainPrefix},
		{"site2", agent_setting.ErrReservedSubdomainPrefix},
		{"legacy-portal", agent_setting.ErrReservedSubdomainPrefix},
	}
	for _, tc := range cases {
		_, err := agent_setting.ValidateSubdomainPrefix(tc.prefix)
		if tc.wantErr == nil {
			assert.NoError(t, err, tc.prefix)
		} else {
			assert.ErrorIs(t, err, tc.wantErr, tc.prefix)
		}
	}
}

func TestPlatformFundAgentIdempotencyAndConcurrency(t *testing.T) {
	setupAgentTestDB(t)
	prev := agent_setting.GetConfig()
	t.Cleanup(func() { agent_setting.SetConfig(prev) })
	agent_setting.SetConfig(agent_setting.Config{
		Enabled:       true,
		RootDomain:    "28.al",
		PrimaryDomain: "new.28.al",
	})

	agent, agentUser, err := CreateAgentTx(CreateAgentParams{
		Username:              "agent_fund_test",
		Password:              "StrongPass123!",
		Name:                  "Alice Agent",
		SubdomainPrefix:       "alice",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
		OperatorUserID:        1,
		OperatorRole:          "root",
	})
	require.NoError(t, err)
	require.Equal(t, int64(0), int64(agentUser.Quota))

	// First fund succeeds.
	l1, replayed, err := PlatformFundAgentTx(agent.ID, "fund", 100000, "idem-fund-0001", 1, "root", "initial")
	require.NoError(t, err)
	assert.False(t, replayed)
	assert.Equal(t, int64(0), l1.AgentQuotaBefore)
	assert.Equal(t, int64(100000), l1.AgentQuotaAfter)

	// Replaying the same idempotency_key returns the same ledger without double crediting.
	l2, replayed, err := PlatformFundAgentTx(agent.ID, "fund", 100000, "idem-fund-0001", 1, "root", "initial")
	require.NoError(t, err)
	assert.True(t, replayed)
	assert.Equal(t, l1.ID, l2.ID)

	// Reusing the same idempotency_key with a different amount fails with conflict.
	_, _, err = PlatformFundAgentTx(agent.ID, "fund", 200000, "idem-fund-0001", 1, "root", "tampered")
	assert.ErrorIs(t, err, ErrAgentIdempotencyConflict)

	// Deducting more than available fails cleanly.
	_, _, err = PlatformFundAgentTx(agent.ID, "deduct", 150000, "idem-deduct-over", 1, "root", "too much")
	assert.ErrorIs(t, err, ErrAgentInsufficientBalance)

	// Concurrent distinct funds and deducts stay completely consistent.
	const workers = 20
	var wg sync.WaitGroup
	var fundCount atomic.Int64
	var deductCount atomic.Int64
	for i := range workers {
		wg.Go(func() {
			if i%2 == 0 {
				if _, rep, err := PlatformFundAgentTx(agent.ID, "fund", 10000, fmt.Sprintf("conc-fund-%04d", i), 1, "root", ""); err == nil && !rep {
					fundCount.Add(1)
				}
			} else {
				if _, rep, err := PlatformFundAgentTx(agent.ID, "deduct", 5000, fmt.Sprintf("conc-deduct-%04d", i), 1, "root", ""); err == nil && !rep {
					deductCount.Add(1)
				}
			}
		})
	}
	wg.Wait()

	var refreshed User
	require.NoError(t, DB.Where("id = ?", agent.UserID).First(&refreshed).Error)
	expected := int64(100000) + fundCount.Load()*10000 - deductCount.Load()*5000
	assert.Equal(t, expected, int64(refreshed.Quota))
	assert.Equal(t, int64(10), fundCount.Load())
	assert.Equal(t, int64(10), deductCount.Load())
}

// Regression test for P0-1 & P1-7: concurrent same idempotency_key credits exactly once,
// and cross-agent duplicate idempotency_key rolls back wallet mutation cleanly with 409 conflict.
func TestPlatformFundAndTransferIdempotencyRaceRollback(t *testing.T) {
	setupAgentTestDB(t)
	prev := agent_setting.GetConfig()
	t.Cleanup(func() { agent_setting.SetConfig(prev) })
	agent_setting.SetConfig(agent_setting.Config{Enabled: true, RootDomain: "28.al", PrimaryDomain: "new.28.al"})

	agentA, _, err := CreateAgentTx(CreateAgentParams{
		Username: "race_agent_a", Password: "StrongPass123!", Name: "Agent A", SubdomainPrefix: "racea",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)
	agentB, _, err := CreateAgentTx(CreateAgentParams{
		Username: "race_agent_b", Password: "StrongPass123!", Name: "Agent B", SubdomainPrefix: "raceb",
		DefaultWholesaleRatio: decimal.RequireFromString("0.8"),
	})
	require.NoError(t, err)

	// 1. 10 concurrent retries of the exact same idempotency_key on agentA -> credited ONCE.
	var wg sync.WaitGroup
	var freshHits atomic.Int64
	for range 10 {
		wg.Go(func() {
			_, rep, err := PlatformFundAgentTx(agentA.ID, "fund", 50000, "same-key-race-01", 1, "root", "")
			if err == nil && !rep {
				freshHits.Add(1)
			}
		})
	}
	wg.Wait()
	assert.Equal(t, int64(1), freshHits.Load())
	qA, err := GetUserQuota(agentA.UserID, true)
	require.NoError(t, err)
	assert.Equal(t, 50000, qA, "must credit exactly once, never double")

	// 2. Reusing same key on agentB must return ErrAgentIdempotencyConflict AND leave agentB quota untouched (0).
	_, _, err = PlatformFundAgentTx(agentB.ID, "fund", 50000, "same-key-race-01", 1, "root", "")
	assert.ErrorIs(t, err, ErrAgentIdempotencyConflict)
	qB, err := GetUserQuota(agentB.UserID, true)
	require.NoError(t, err)
	assert.Equal(t, 0, qB, "failed conflict must roll back agentB wallet update completely")

	// 3. TransferAgentSubUserQuotaTx conflict with existing idempotency key returns ErrAgentIdempotencyConflict (not 500) and rolls back.
	subA, _, _, err := CreateAgentSubUserTx(CreateAgentSubUserParams{
		AgentID: agentA.ID, Username: "race_sub_a", Password: "StrongPass123!",
	})
	require.NoError(t, err)
	_, _, err = TransferAgentSubUserQuotaTx(agentA.ID, subA.Id, "transfer", 10000, "same-key-race-01", agentA.UserID, "")
	assert.ErrorIs(t, err, ErrAgentIdempotencyConflict)
	qSubA, _ := GetUserQuota(subA.Id, true)
	assert.Equal(t, 0, qSubA)

	// 4. CreateAgentSubUserTx with colliding IdempotencyKey rolls back cleanly and returns ErrAgentIdempotencyConflict.
	_, _, _, err = CreateAgentSubUserTx(CreateAgentSubUserParams{
		AgentID: agentA.ID, Username: "race_sub_b", Password: "StrongPass123!",
		InitialTransferQuota: 10000, IdempotencyKey: "same-key-race-01",
	})
	assert.ErrorIs(t, err, ErrAgentIdempotencyConflict)
	var cnt int64
	require.NoError(t, DB.Model(&User{}).Where("username = ?", "race_sub_b").Count(&cnt).Error)
	assert.Equal(t, int64(0), cnt, "sub-user creation must roll back on idempotency conflict")
}

// Regression test for P0-2 (subset enforcement), P0-5/P1-8 (CreateAgentTx guards), and P2-5 (disable revokes sessions).
func TestAgentCreationGuardsSubsetWhitelistAndDisableRevokesSessions(t *testing.T) {
	db := setupAgentTestDB(t)
	require.NoError(t, db.AutoMigrate(&UserSubscription{}, &TopUp{}, &SubscriptionOrder{}))
	prev := agent_setting.GetConfig()
	t.Cleanup(func() { agent_setting.SetConfig(prev) })
	agent_setting.SetConfig(agent_setting.Config{Enabled: true, RootDomain: "28.al", PrimaryDomain: "new.28.al"})

	// P1-8: reject negative-quota user.
	negUser := &User{Username: "neg_user", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: -100, AffCode: "NEG1", AuthVersion: 1}
	require.NoError(t, db.Create(negUser).Error)
	_, _, err := CreateAgentTx(CreateAgentParams{UserID: negUser.Id, Name: "Neg", SubdomainPrefix: "negag"})
	assert.ErrorIs(t, err, ErrAgentUserNegativeQuota)

	// P0-5: reject user with active subscription.
	subUser := &User{Username: "active_sub_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, AffCode: "SUB1", AuthVersion: 1}
	require.NoError(t, db.Create(subUser).Error)
	require.NoError(t, db.Create(&UserSubscription{UserId: subUser.Id, PlanId: 1, Status: "active", EndTime: common.GetTimestamp() + 3600}).Error)
	_, _, err = CreateAgentTx(CreateAgentParams{UserID: subUser.Id, Name: "Sub", SubdomainPrefix: "subag"})
	assert.ErrorIs(t, err, ErrAgentUserHasActiveSubscription)

	// P0-5: reject user with pending top-up order.
	topUser := &User{Username: "pending_top_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, AffCode: "TOP1", AuthVersion: 1}
	require.NoError(t, db.Create(topUser).Error)
	require.NoError(t, db.Create(&TopUp{UserId: topUser.Id, TradeNo: "PEND-001", Status: common.TopUpStatusPending}).Error)
	_, _, err = CreateAgentTx(CreateAgentParams{UserID: topUser.Id, Name: "Top", SubdomainPrefix: "topag"})
	assert.ErrorIs(t, err, ErrAgentUserHasPendingTopUp)

	// P0-5: reject user with pending subscription order.
	subOrderUser := &User{Username: "pending_sub_order_u", Password: "h", Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Quota: 100, AffCode: "SO1", AuthVersion: 1}
	require.NoError(t, db.Create(subOrderUser).Error)
	require.NoError(t, db.Create(&SubscriptionOrder{UserId: subOrderUser.Id, PlanId: 1, TradeNo: "SUB-PEND-001", Status: common.TopUpStatusPending}).Error)
	_, _, err = CreateAgentTx(CreateAgentParams{UserID: subOrderUser.Id, Name: "SubOrd", SubdomainPrefix: "subordag"})
	assert.ErrorIs(t, err, ErrAgentUserHasPendingSubscriptionOrder)

	// P0-2: sub-user allowed models/groups must be subset of agent whitelist.
	agent, agentUser, err := CreateAgentTx(CreateAgentParams{
		Username: "subset_agent", Password: "StrongPass123!", Name: "Subset", SubdomainPrefix: "subset",
		AllowedModels: []string{"gpt-4o-mini"}, AllowedGroups: []string{"cheap"},
	})
	require.NoError(t, err)
	_, _, _, err = CreateAgentSubUserTx(CreateAgentSubUserParams{
		AgentID: agent.ID, Username: "bad_sub_model", Password: "StrongPass123!",
		AllowedModels: []string{"o3-pro"},
	})
	assert.ErrorIs(t, err, ErrAgentSubUserWhitelistExceedsAgent)

	goodSub, _, _, err := CreateAgentSubUserTx(CreateAgentSubUserParams{
		AgentID: agent.ID, Username: "good_sub", Password: "StrongPass123!",
		AllowedModels: []string{"gpt-4o-mini"}, AllowedGroups: []string{"cheap"},
	})
	require.NoError(t, err)
	badGroups := []string{"vip"}
	_, _, err = UpdateAgentSubUserTx(agent.ID, goodSub.Id, UpdateAgentSubUserParams{AllowedGroups: &badGroups})
	assert.ErrorIs(t, err, ErrAgentSubUserWhitelistExceedsAgent)

	// P2-5: disabling agent revokes active sessions of BOTH agent and sub-user.
	now := common.GetTimestamp()
	require.NoError(t, db.Create(&UserSession{SID: "sid-agent", UserID: agentUser.Id, UserAuthVersion: 1, Version: 1, RefreshHash: "h1", Status: UserSessionStatusActive, ExpiresAt: now + 3600, CreatedAt: now}).Error)
	require.NoError(t, db.Create(&UserSession{SID: "sid-sub", UserID: goodSub.Id, UserAuthVersion: 1, Version: 1, RefreshHash: "h2", Status: UserSessionStatusActive, ExpiresAt: now + 3600, CreatedAt: now}).Error)

	disabled := AgentStatusDisabled
	_, _, err = UpdateAgentTx(agent.ID, UpdateAgentParams{Status: &disabled})
	require.NoError(t, err)

	var activeSessions int64
	require.NoError(t, db.Model(&UserSession{}).Where("user_id IN ? AND status = ?", []int{agentUser.Id, goodSub.Id}, UserSessionStatusActive).Count(&activeSessions).Error)
	assert.Equal(t, int64(0), activeSessions, "disabling agent must revoke both agent and sub-user active sessions")
}
