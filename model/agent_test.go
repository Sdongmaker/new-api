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
